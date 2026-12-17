package vault

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/CNife/dingtalk-reader-cli/internal/snapshot"
	"github.com/CNife/dingtalk-reader-cli/internal/sqlitex"
)

type Options struct {
	DataDir     string
	DingTalkDir string
	UID         string
}

type SyncResult struct {
	Skipped           bool   `json:"skipped"`
	DurationMS        int64  `json:"duration_ms"`
	WALFrames         int    `json:"wal_frames"`
	LatestMessageTime int64  `json:"latest_message_time"`
	LatestMessageAt   string `json:"latest_message_at,omitempty"`
	Conversations     int    `json:"conversations"`
	Users             int    `json:"users"`
}

type Vault struct {
	dataDir     string
	dingtalkDir string
	uid         string
	state       state
}

type state struct {
	Fingerprint   string `json:"fingerprint,omitempty"`
	Snapshot      string `json:"snapshot,omitempty"`
	SourceDir     string `json:"source_dir,omitempty"`
	LatestMS      int64  `json:"latest_message_ms,omitempty"`
	Conversations int    `json:"conversations,omitempty"`
	Users         int    `json:"users,omitempty"`
	SyncedAt      int64  `json:"synced_at,omitempty"`
}

var ErrBusy = errors.New("另一个同步正在进行，请稍后重试")

var ErrDecrypt = errors.New("解密失败")

func defaultDataDir() string {
	if x := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); x != "" {
		return filepath.Join(x, "dingtalk-reader-cli")
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".local", "share", "dingtalk-reader-cli")
	}
	return filepath.Join(os.TempDir(), "dingtalk-reader-cli")
}

func ensurePrivateDir(path string) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return err
	}
	return os.Chmod(path, 0o700)
}

func realPath(path string) string {
	path = filepath.Clean(path)
	var suffix []string
	for {
		resolved, err := filepath.EvalSymlinks(path)
		if err == nil {
			for i := len(suffix) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, suffix[i])
			}
			return filepath.Clean(resolved)
		}
		parent := filepath.Dir(path)
		if parent == path {
			return filepath.Clean(path)
		}
		suffix = append(suffix, filepath.Base(path))
		path = parent
	}
}

func pathsOverlap(a, b string) bool {
	within := func(parent, child string) bool {
		rel, err := filepath.Rel(parent, child)
		if err != nil {
			return false
		}
		return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
	}
	a, b = realPath(a), realPath(b)
	return within(a, b) || within(b, a)
}

func (v *Vault) checkDataDir() error {
	sources := []string{}
	for _, a := range discoverAccounts() {
		sources = append(sources, a.dir)
	}
	if v.dingtalkDir != "" {
		sources = append(sources, v.dingtalkDir)
	}
	targets := []string{
		v.dataDir,
		filepath.Join(v.dataDir, "decrypted"),
		v.statePath(),
		v.statePath() + ".tmp",
		v.pointerPath(),
		v.pointerPath() + ".tmp",
		v.lockPath(),
	}
	for _, target := range targets {
		for _, src := range sources {
			if pathsOverlap(target, src) {
				return errors.New("数据目录不能与钉钉账号目录重叠")
			}
		}
	}
	return nil
}

func newVault(o Options) (*Vault, error) {
	dir := strings.TrimSpace(o.DataDir)
	if dir == "" {
		dir = defaultDataDir()
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	dingtalkDir := ""
	if o.DingTalkDir != "" {
		dingtalkDir = filepath.Clean(o.DingTalkDir)
		if a, err := filepath.Abs(dingtalkDir); err == nil {
			dingtalkDir = a
		}
	}
	v := &Vault{
		dataDir:     abs,
		dingtalkDir: dingtalkDir,
		uid:         strings.TrimSpace(o.UID),
	}
	if err := v.checkDataDir(); err != nil {
		return nil, err
	}
	return v, nil
}

func Open(o Options) (*Vault, error) {
	v, err := newVault(o)
	if err != nil {
		return nil, err
	}
	if err := ensurePrivateDir(v.dataDir); err != nil {
		return nil, err
	}
	if err := ensurePrivateDir(filepath.Join(v.dataDir, "decrypted")); err != nil {
		return nil, err
	}
	v.state = v.loadState()
	return v, nil
}

func OpenReadOnly(o Options) (*Vault, error) {
	v, err := newVault(o)
	if err != nil {
		return nil, err
	}
	v.state = v.loadState()
	return v, nil
}

type pointer struct {
	Snapshot string `json:"snapshot"`
	UID      string `json:"uid"`
}

type Snapshot struct {
	Path string
	UID  string
	meta map[string]string
}

func (v *Vault) snapshotFromPointer(p pointer) *Snapshot {
	path := filepath.Join(v.dataDir, "decrypted", p.Snapshot)
	meta := map[string]string{}
	if m, err := snapshot.ReadMeta(path); err == nil && snapshot.ValidateMeta(m) == nil {
		meta = m
	}
	return &Snapshot{Path: path, UID: p.UID, meta: meta}
}

func (v *Vault) CurrentSnapshot() (*Snapshot, error) {
	p, err := v.readPointer()
	if err != nil {
		return nil, err
	}
	s := v.snapshotFromPointer(p)
	if _, err := os.Stat(s.Path); err != nil {
		return nil, err
	}
	return s, nil
}

func (v *Vault) readPointer() (pointer, error) {
	var p pointer
	b, err := os.ReadFile(v.pointerPath())
	if err != nil {
		return pointer{}, err
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return pointer{}, err
	}
	p.Snapshot = filepath.Base(strings.TrimSpace(p.Snapshot))
	p.UID = strings.TrimSpace(p.UID)
	if p.Snapshot == "" || p.Snapshot == "." || p.Snapshot == string(filepath.Separator) {
		return pointer{}, errors.New("快照指针无效")
	}
	return p, nil
}

func (v *Vault) ExplicitUID() string {
	return v.uid
}

func (v *Vault) SnapshotUID() string {
	p, err := v.readPointer()
	if err != nil {
		return ""
	}
	return p.UID
}

func (v *Vault) SyncedAt() int64 {
	p, err := v.readPointer()
	if err != nil {
		return v.state.SyncedAt
	}
	return v.SnapshotSyncedAt(v.snapshotFromPointer(p))
}

func (v *Vault) SnapshotSyncedAt(s *Snapshot) int64 {
	if s != nil {
		if v.state.Snapshot != "" && v.state.Snapshot == filepath.Base(s.Path) && v.state.SyncedAt > 0 {
			return v.state.SyncedAt
		}
		if ms, err := strconv.ParseInt(s.meta[snapshot.MetaSyncedAtMS], 10, 64); err == nil && ms > 0 {
			return ms
		}
	}
	return v.state.SyncedAt
}

func (v *Vault) SourceChanged() bool {
	p, err := v.readPointer()
	if err != nil {
		return false
	}
	return v.SnapshotSourceChanged(v.snapshotFromPointer(p))
}

func (v *Vault) SnapshotSourceChanged(s *Snapshot) bool {
	fingerprintValue := v.state.Fingerprint
	sourceDir := v.state.SourceDir
	uid := ""
	if s != nil {
		uid = s.UID
		if fp := s.meta[snapshot.MetaSourceFingerprint]; fp != "" {
			fingerprintValue = fp
		}
		if sd := s.meta[snapshot.MetaSourceDir]; sd != "" {
			sourceDir = sd
		}
	}
	if fingerprintValue == "" {
		return false
	}
	var dirs []string
	switch {
	case sourceDir != "":
		dirs = append(dirs, sourceDir)
	case v.dingtalkDir != "":
		dirs = append(dirs, v.dingtalkDir)
	default:
		for _, a := range discoverAccounts() {
			dirs = append(dirs, a.dir)
		}
	}
	if len(dirs) == 0 {
		return false
	}
	observed := false
	for _, dir := range dirs {
		fp := fingerprint(dir, uid)
		if fp == "" {
			continue
		}
		observed = true
		if fp == fingerprintValue {
			return false
		}
	}
	return observed
}

func (v *Vault) Current() (string, string, error) {
	s, err := v.CurrentSnapshot()
	if err != nil {
		return "", "", err
	}
	return s.Path, s.UID, nil
}

func (v *Vault) statePath() string {
	return filepath.Join(v.dataDir, "sync_state.json")
}

func (v *Vault) pointerPath() string {
	return filepath.Join(v.dataDir, "decrypted", "current")
}

func (v *Vault) lockPath() string {
	return filepath.Join(v.dataDir, "writer.lock.sqlite")
}

func (v *Vault) readState() (state, error) {
	var s state
	b, err := os.ReadFile(v.statePath())
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return s, err
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return state{}, err
	}
	return s, nil
}

func (v *Vault) loadState() state {
	s, err := v.readState()
	if err != nil {
		return state{}
	}
	return s
}

func writePrivateFile(path string, data []byte) error {
	f, err := createPrivate(path)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func (v *Vault) saveState() error {
	b, err := json.MarshalIndent(v.state, "", "  ")
	if err != nil {
		return err
	}
	tmp := v.statePath() + ".tmp"
	if err := writePrivateFile(tmp, b); err != nil {
		return err
	}
	if err := os.Rename(tmp, v.statePath()); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func (v *Vault) publish(path, uid string) error {
	b, err := json.Marshal(pointer{Snapshot: filepath.Base(path), UID: uid})
	if err != nil {
		return err
	}
	tmp := v.pointerPath() + ".tmp"
	if err := writePrivateFile(tmp, b); err != nil {
		return err
	}
	if err := os.Rename(tmp, v.pointerPath()); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func (v *Vault) cleanup() {
	cur := ""
	if p, err := v.readPointer(); err == nil {
		cur = p.Snapshot
	}
	files, _ := filepath.Glob(filepath.Join(v.dataDir, "decrypted", "dingtalk_*.db*"))
	raws, _ := filepath.Glob(filepath.Join(v.dataDir, "decrypted", "raw_*.db*"))
	files = append(files, raws...)
	for _, f := range files {
		if cur != "" && strings.HasPrefix(filepath.Base(f), cur) {
			continue
		}
		os.Remove(f)
	}
}

func (v *Vault) lock() (func(), error) {
	return acquireWriterLease(context.Background(), v.lockPath(), writerLeaseWait, writerLeaseRetry)
}

func fingerprint(accountDir, uid string) string {
	dbDir := filepath.Join(accountDir, "DBFiles")
	var b strings.Builder
	b.WriteString("v1|")
	b.WriteString(filepath.Clean(accountDir))
	b.WriteString("|")
	b.WriteString(uid)
	for i, name := range []string{"dingtalk.db", "dingtalk.db-wal"} {
		st, err := os.Stat(filepath.Join(dbDir, name))
		if err != nil {
			if i == 0 || !os.IsNotExist(err) {
				return ""
			}
			b.WriteString("|" + name + ":-")
			continue
		}
		b.WriteString("|" + name + ":" + strconv.FormatInt(st.Size(), 10) + ":" + strconv.FormatInt(st.ModTime().UnixNano(), 10))
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

func (v *Vault) Sync(force bool) (*SyncResult, error) {
	start := time.Now()
	unlock, err := v.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	st, err := v.readState()
	if err != nil {
		return nil, fmt.Errorf("读取同步状态失败：%w", err)
	}
	v.state = st
	v.cleanup()
	dir, uid, err := v.resolve()
	if err != nil {
		return nil, err
	}
	fp := fingerprint(dir, uid)
	if fp == "" {
		return nil, errNoSource
	}
	v.uid = uid
	curPath, curUID, curErr := v.Current()
	if !force && curErr == nil && curUID == uid {
		if meta, merr := snapshot.ReadMeta(curPath); merr == nil && snapshot.ValidateMeta(meta) == nil &&
			meta[snapshot.MetaProjectionVersion] == snapshot.ProjectionVersion &&
			meta[snapshot.MetaSourceFingerprint] == fp && meta[snapshot.MetaUID] == uid {
			if v.state.Fingerprint != fp || v.state.Snapshot != filepath.Base(curPath) {
				if stats, serr := inspectSnapshot(curPath); serr == nil {
					v.state.Fingerprint = fp
					v.state.Snapshot = filepath.Base(curPath)
					v.state.LatestMS = stats.latestMS
					v.state.Conversations = stats.conversations
					v.state.Users = stats.users
				}
			}
			if latest, err := strconv.ParseInt(meta[snapshot.MetaLatestMessageMS], 10, 64); err == nil {
				v.state.LatestMS = latest
			}
			v.state.Snapshot = filepath.Base(curPath)
			v.uid = uid
			v.state.SourceDir = filepath.Clean(dir)
			v.state.SyncedAt = time.Now().UnixMilli()
			if err := v.saveState(); err != nil {
				return nil, err
			}
			slog.Debug("钉钉数据未变化，跳过解密", "duration_ms", time.Since(start).Milliseconds())
			return &SyncResult{
				Skipped:           true,
				DurationMS:        time.Since(start).Milliseconds(),
				LatestMessageTime: v.state.LatestMS,
				LatestMessageAt:   formatMS(v.state.LatestMS),
				Conversations:     v.state.Conversations,
				Users:             v.state.Users,
			}, nil
		}
	}
	res, err := buildSnapshot(dir, uid, filepath.Join(v.dataDir, "decrypted"))
	if err != nil {
		return nil, err
	}
	stats, err := inspectSnapshot(res.path)
	if err != nil {
		removeSnapshot(res.path)
		return nil, err
	}
	prevState := v.state
	v.state = state{
		Fingerprint:   res.fingerprint,
		Snapshot:      filepath.Base(res.path),
		SourceDir:     filepath.Clean(dir),
		LatestMS:      stats.latestMS,
		Conversations: stats.conversations,
		Users:         stats.users,
		SyncedAt:      res.syncedAt,
	}
	if err := v.saveState(); err != nil {
		v.state = prevState
		removeSnapshot(res.path)
		return nil, err
	}
	if err := v.publish(res.path, uid); err != nil {
		v.state = prevState
		restoreErr := v.saveState()
		removeSnapshot(res.path)
		if restoreErr != nil {
			return nil, fmt.Errorf("%w；恢复同步状态失败：%v", err, restoreErr)
		}
		return nil, err
	}
	v.cleanup()
	slog.Debug("解密完成", "duration_ms", time.Since(start).Milliseconds(), "wal_frames", res.walFrames,
		"conversations", stats.conversations, "users", stats.users)
	return &SyncResult{
		DurationMS:        time.Since(start).Milliseconds(),
		WALFrames:         res.walFrames,
		LatestMessageTime: stats.latestMS,
		LatestMessageAt:   formatMS(stats.latestMS),
		Conversations:     stats.conversations,
		Users:             stats.users,
	}, nil
}

type snapshotStats struct {
	conversations int
	users         int
	latestMS      int64
}

func inspectSnapshot(path string) (*snapshotStats, error) {
	meta, err := snapshot.ReadMeta(path)
	if err != nil {
		return nil, snapshot.ErrLegacySnapshot
	}
	if err := snapshot.ValidateMeta(meta); err != nil {
		return nil, err
	}
	db, err := sqlitex.Open(path, "mode=ro&immutable=1")
	if err != nil {
		return nil, fmt.Errorf("无法读取解密后的快照")
	}
	defer db.Close()
	st := &snapshotStats{}
	if err := db.QueryRow(`SELECT count(*) FROM conversations WHERE is_archived = 0`).Scan(&st.conversations); err != nil {
		return nil, fmt.Errorf("无法读取会话表")
	}
	if err := db.QueryRow(`SELECT count(*) FROM users`).Scan(&st.users); err != nil {
		return nil, fmt.Errorf("无法读取用户表")
	}
	if latest, err := strconv.ParseInt(meta[snapshot.MetaLatestMessageMS], 10, 64); err == nil {
		st.latestMS = latest
	}
	return st, nil
}

func formatMS(ms int64) string {
	if ms == 0 {
		return ""
	}
	return time.UnixMilli(ms).Format("2006-01-02 15:04:05")
}
