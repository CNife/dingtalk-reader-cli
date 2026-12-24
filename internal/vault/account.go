package vault

import (
	"crypto/aes"
	"crypto/md5"
	"crypto/pbkdf2"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/CNife/dingtalk-reader-cli/internal/snapshot"
)

var (
	errNoAccount    = errors.New("未找到钉钉账号目录，请先登录钉钉桌面客户端，或用 --dingtalk-dir 指定")
	errNoPermission = errors.New("没有权限读取钉钉数据，请在系统设置中授予本程序访问钉钉数据的权限")
	errNoUID        = errors.New("无法确定钉钉账号 UID，请用 --uid 指定")
	errBadUID       = errors.New("指定的 UID 无法解密该账号数据库")
	errBadDir       = errors.New("指定的钉钉账号目录无效（缺少 DBFiles/dingtalk.db）")
	errNoSource     = errors.New("钉钉消息数据库不存在")
	errDecryptIO    = errors.New("读取加密数据库失败")
	errWALIO        = errors.New("读取 WAL 文件失败")
)

type account struct {
	dir     string
	version string
	mod     time.Time
}

func searchBases() []string {
	var bases []string
	add := func(parts ...string) {
		if parts[0] != "" {
			bases = append(bases, filepath.Join(parts...))
		}
	}
	add(os.Getenv("APPDATA"), "DingTalk")
	add(os.Getenv("LOCALAPPDATA"), "DingTalk")
	if home, err := os.UserHomeDir(); err == nil {
		add(home, "AppData", "Roaming", "DingTalk")
		add(home, "Library", "Application Support", "DingTalk")
		add(home, "Library", "Application Support", "DingTalkMac")
		containers, _ := filepath.Glob(filepath.Join(home, "Library", "Containers", "*com.dingtalk.mac"))
		for _, c := range containers {
			add(c, "Data", "Library", "Application Support", "DingTalkMac")
		}
		add(home, ".config", "DingTalk")
	}
	seen := map[string]bool{}
	var out []string
	for _, b := range bases {
		k := strings.ToLower(filepath.Clean(b))
		if !seen[k] {
			seen[k] = true
			out = append(out, b)
		}
	}
	return out
}

func accountVersion(name string) string {
	n := strings.ToLower(filepath.Base(filepath.Clean(name)))
	switch {
	case strings.HasSuffix(n, "_v3"):
		return "v3"
	case strings.HasSuffix(n, "_v2"):
		return "v2"
	}
	return ""
}

func discoverAccounts() []account {
	var out []account
	for _, base := range searchBases() {
		entries, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		for _, e := range entries {
			ver := accountVersion(e.Name())
			if !e.IsDir() || ver == "" {
				continue
			}
			dir := filepath.Join(base, e.Name())
			st, err := os.Stat(filepath.Join(dir, "DBFiles", "dingtalk.db"))
			if err != nil {
				continue
			}
			mod := st.ModTime()
			if w, err := os.Stat(filepath.Join(dir, "DBFiles", "dingtalk.db-wal")); err == nil && w.ModTime().After(mod) {
				mod = w.ModTime()
			}
			out = append(out, account{dir: dir, version: ver, mod: mod})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].mod.After(out[j].mod) })
	return out
}

func searchDenied() bool {
	for _, base := range searchBases() {
		if _, err := os.ReadDir(base); errors.Is(err, fs.ErrPermission) {
			return true
		}
	}
	return false
}

func isV2(accountDir string) bool {
	return strings.HasSuffix(strings.ToLower(filepath.Base(filepath.Clean(accountDir))), "_v2")
}

var pbkdf2Salt = []byte("666DingTalk888")[:8]

var sqliteMagic = []byte("SQLite format 3\x00")

func loadSalt(accountDir string) (string, error) {
	b, err := os.ReadFile(filepath.Join(accountDir, "user_config"))
	if err != nil {
		return "", err
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
	if err != nil {
		return "", err
	}
	var v struct {
		Salt any `json:"salt"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", err
	}
	salt := strings.TrimSpace(fmt.Sprint(v.Salt))
	if v.Salt == nil || salt == "" {
		return "", errors.New("user_config 中没有盐值")
	}
	return salt, nil
}

func deriveKey(uid, salt string) ([]byte, error) {
	dk, err := pbkdf2.Key(sha1.New, uid+salt, pbkdf2Salt, 1000, 32)
	if err != nil {
		return nil, err
	}
	sum := md5.Sum(dk)
	return []byte(hex.EncodeToString(sum[:])[:16]), nil
}

func deriveKeyV2(uid string) []byte {
	sum := md5.Sum([]byte(uid))
	return []byte(hex.EncodeToString(sum[:])[:16])
}

func keyFor(accountDir, uid string) ([]byte, error) {
	if isV2(accountDir) {
		return deriveKeyV2(uid), nil
	}
	salt, err := loadSalt(accountDir)
	if err != nil {
		return nil, err
	}
	return deriveKey(uid, salt)
}

func checkKey(accountDir, uid string) bool {
	key, err := keyFor(accountDir, uid)
	if err != nil {
		return false
	}
	f, err := os.Open(filepath.Join(accountDir, "DBFiles", "dingtalk.db"))
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 16)
	if _, err := io.ReadFull(f, buf); err != nil {
		return false
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return false
	}
	block.Decrypt(buf, buf)
	return string(buf) == string(sqliteMagic)
}

func checkReadable(dir string) error {
	f, err := os.Open(filepath.Join(dir, "DBFiles", "dingtalk.db"))
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return errNoPermission
		}
		return errBadDir
	}
	return f.Close()
}

func dirUID(dir string) string {
	n := filepath.Base(filepath.Clean(dir))
	if accountVersion(n) != "v2" {
		return ""
	}
	id := n[:len(n)-3]
	for _, r := range id {
		if r < '0' || r > '9' {
			return ""
		}
	}
	return id
}

var uidPatterns = []struct {
	re     *regexp.Regexp
	weight int
}{
	{regexp.MustCompile(`real_uid=(\d{6,14})`), 10000},
	{regexp.MustCompile(`myOpenId=(\d{6,14})`), 10000},
	{regexp.MustCompile(`[?&]uid=(\d{6,14})`), 10},
	{regexp.MustCompile(`&cid=(\d{6,14}):`), 1},
}

func readTail(path string, max int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return ""
	}
	off := st.Size() - max
	if off < 0 {
		off = 0
	}
	buf := make([]byte, st.Size()-off)
	if _, err := f.ReadAt(buf, off); err != nil && !errors.Is(err, io.EOF) {
		return ""
	}
	return string(buf)
}

func uidCandidates(base string) []string {
	logDir := filepath.Join(base, "log")
	entries, err := os.ReadDir(logDir)
	if err != nil {
		return nil
	}
	var cef, gaea []string
	for _, e := range entries {
		n := e.Name()
		switch {
		case strings.HasPrefix(n, "cef_debug.log"):
			cef = append(cef, n)
		case strings.HasPrefix(n, "gaea.log"):
			gaea = append(gaea, n)
		}
	}
	sort.Strings(cef)
	sort.Strings(gaea)
	if len(cef) > 12 {
		cef = cef[len(cef)-12:]
	}
	if len(gaea) > 3 {
		gaea = gaea[len(gaea)-3:]
	}
	scores := map[string]int{}
	for _, n := range append(cef, gaea...) {
		s := readTail(filepath.Join(logDir, n), 1<<20)
		for _, p := range uidPatterns {
			for _, m := range p.re.FindAllStringSubmatch(s, -1) {
				scores[m[1]] += p.weight
			}
		}
	}
	type kv struct {
		k string
		v int
	}
	var list []kv
	for k, v := range scores {
		list = append(list, kv{k, v})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].v != list[j].v {
			return list[i].v > list[j].v
		}
		return list[i].k < list[j].k
	})
	var out []string
	for i, x := range list {
		if i >= 30 {
			break
		}
		out = append(out, x.k)
	}
	return out
}

func findUID(dir, preferred string) string {
	if preferred != "" && checkKey(dir, preferred) {
		return preferred
	}
	cands := uidCandidates(filepath.Dir(dir))
	if id := dirUID(dir); id != "" {
		cands = append([]string{id}, cands...)
	}
	for _, cand := range cands {
		if checkKey(dir, cand) {
			return cand
		}
	}
	return ""
}

func (v *Vault) resolve() (string, string, error) {
	dir := v.dingtalkDir
	if dir == "" {
		if recorded := v.recordedSourceDir(); recorded != "" {
			if _, err := os.Stat(filepath.Join(recorded, "DBFiles", "dingtalk.db")); err == nil && (v.uid == "" || checkKey(recorded, v.uid)) {
				dir = recorded
			}
		}
	}
	if dir == "" {
		accts := discoverAccounts()
		if len(accts) == 0 {
			if searchDenied() {
				return "", "", errNoPermission
			}
			return "", "", errNoAccount
		}
		preferred := v.uid
		if preferred == "" {
			preferred = v.snapshotUID()
		}
		dir = accts[0].dir
		if preferred != "" && !checkKey(dir, preferred) {
			for _, a := range accts {
				if checkKey(a.dir, preferred) {
					dir = a.dir
					break
				}
			}
		}
	}
	dir = filepath.Clean(dir)
	if err := checkReadable(dir); err != nil {
		return "", "", err
	}
	uid := v.uid
	if uid == "" {
		uid = v.snapshotUID()
	}
	if uid != "" && checkKey(dir, uid) {
		return dir, uid, nil
	}
	if v.uid != "" {
		return "", "", errBadUID
	}
	if cand := findUID(dir, ""); cand != "" {
		return dir, cand, nil
	}
	return "", "", errNoUID
}

func (v *Vault) recordedSourceDir() string {
	s, err := v.CurrentSnapshot()
	if err != nil {
		return ""
	}
	return s.meta[snapshot.MetaSourceDir]
}
