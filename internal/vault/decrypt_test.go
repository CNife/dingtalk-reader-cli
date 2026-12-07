package vault

import (
	"bytes"
	"crypto/aes"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/CNife/dingtalk-reader-cli/internal/sqlitex"
)

func TestDeriveKeyMatchesPythonReference(t *testing.T) {
	key, err := deriveKey("123456789", "abcsalt")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(key), "5d6b06a070e74f40"; got != want {
		t.Fatalf("key = %s, want %s", got, want)
	}
}

func TestDeriveKeyV2MatchesPythonReference(t *testing.T) {
	if got, want := string(deriveKeyV2("123456789")), "25f9e794323b4538"; got != want {
		t.Fatalf("key = %s, want %s", got, want)
	}
}

type knownVector struct {
	Key string `json:"key"`
	DB  string `json:"db"`
	WAL string `json:"wal"`
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}

func loadKnownVector(t *testing.T) (knownVector, []byte, []byte, []byte) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(moduleRoot(t), "testdata", "wal_vector.json"))
	if err != nil {
		t.Fatal(err)
	}
	var v knownVector
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	key, err := hex.DecodeString(v.Key)
	if err != nil {
		t.Fatal(err)
	}
	db, err := hex.DecodeString(v.DB)
	if err != nil {
		t.Fatal(err)
	}
	wal, err := hex.DecodeString(v.WAL)
	if err != nil {
		t.Fatal(err)
	}
	return v, key, db, wal
}

func TestKnownVectorKey(t *testing.T) {
	v := knownVector{}
	b, err := os.ReadFile(filepath.Join(moduleRoot(t), "testdata", "wal_vector.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	key, err := deriveKey("123456789", "abcsalt")
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(key); got != v.Key {
		t.Fatalf("derived key = %s, want vector key %s", got, v.Key)
	}
}

func TestKnownVectorDecryptAndReplay(t *testing.T) {
	_, key, dbBytes, walBytes := loadKnownVector(t)
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "enc.db")
	dst := filepath.Join(dir, "plain.db")
	if err := os.WriteFile(src, dbBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := decryptPages(src, dst, block); err != nil {
		t.Fatal(err)
	}
	plain, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(plain, []byte("SQLite format 3\x00")) {
		t.Fatalf("decrypted page header = %x", plain[:16])
	}
	walSrc := filepath.Join(dir, "enc.db-wal")
	if err := os.WriteFile(walSrc, walBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	frames, err := decryptWAL(walSrc, dst+"-wal", block)
	if err != nil {
		t.Fatal(err)
	}
	if frames != 1 {
		t.Fatalf("frames = %d, want 1", frames)
	}
	assertVectorRows(t, dst, true)
}

func TestKnownVectorRejectsTamperedFrame(t *testing.T) {
	_, key, dbBytes, walBytes := loadKnownVector(t)
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "enc.db")
	dst := filepath.Join(dir, "plain.db")
	if err := os.WriteFile(src, dbBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := decryptPages(src, dst, block); err != nil {
		t.Fatal(err)
	}
	tampered := bytes.Clone(walBytes)
	tampered[32+24+64] ^= 0xFF
	walSrc := filepath.Join(dir, "enc.db-wal")
	if err := os.WriteFile(walSrc, tampered, 0o600); err != nil {
		t.Fatal(err)
	}
	frames, err := decryptWAL(walSrc, dst+"-wal", block)
	if err != nil {
		t.Fatal(err)
	}
	if frames != 0 {
		t.Fatalf("tampered frames = %d, want 0", frames)
	}
	assertVectorRows(t, dst, false)
}

func assertVectorRows(t *testing.T, path string, wantWAL bool) {
	t.Helper()
	db, err := sqlitex.Open(path, "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	rows, err := db.Query(`SELECT mid FROM tbmsg_000 ORDER BY mid`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if wantWAL {
		if len(ids) != 2 || ids[0] != 1 || ids[1] != 2 {
			t.Fatalf("replayed rows = %v", ids)
		}
		return
	}
	if len(ids) != 1 || ids[0] != 1 {
		t.Fatalf("rows = %v, want only the base row", ids)
	}
}

func TestPointerBindsSnapshotAndUID(t *testing.T) {
	dir := t.TempDir()
	v := &Vault{dataDir: dir}
	if err := ensurePrivateDir(filepath.Join(dir, "decrypted")); err != nil {
		t.Fatal(err)
	}
	snap := filepath.Join(dir, "decrypted", "dingtalk_1.db")
	if err := os.WriteFile(snap, []byte("snapshot"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := v.publish(snap, "123456789"); err != nil {
		t.Fatal(err)
	}
	if path, uid, err := v.Current(); err != nil || path != snap || uid != "123456789" {
		t.Fatalf("Current = %q, %q, %v; want %q, 123456789", path, uid, err, snap)
	}
	if err := os.Remove(snap); err != nil {
		t.Fatal(err)
	}
	if _, _, err := v.Current(); err == nil {
		t.Fatal("Current succeeded after snapshot removal")
	}
}
