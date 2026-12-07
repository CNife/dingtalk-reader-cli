package vault

import (
	"bytes"
	"crypto/aes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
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
	frames, err := decryptWAL(walSrc, dst+"-wal", block, 4096)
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
	frames, err := decryptWAL(walSrc, dst+"-wal", block, 4096)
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

func setWALHeaderChecksum(hdr []byte) {
	var order binary.ByteOrder = binary.BigEndian
	if binary.BigEndian.Uint32(hdr) == 0x377F0682 {
		order = binary.LittleEndian
	}
	var s0, s1 uint32
	for i := 0; i < 24; i += 8 {
		s0 += order.Uint32(hdr[i:]) + s1
		s1 += order.Uint32(hdr[i+4:]) + s0
	}
	binary.BigEndian.PutUint32(hdr[24:28], s0)
	binary.BigEndian.PutUint32(hdr[28:32], s1)
}

func TestDecryptWALRejectsInvalidPageSize(t *testing.T) {
	_, key, _, walBytes := loadKnownVector(t)
	orig := bytes.Clone(walBytes)
	setWALHeaderChecksum(walBytes)
	if !bytes.Equal(walBytes[24:32], orig[24:32]) {
		t.Fatal("WAL header checksum helper disagrees with vector")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	for _, ps := range []uint32{16, 8192} {
		tampered := bytes.Clone(walBytes)
		binary.BigEndian.PutUint32(tampered[8:12], ps)
		setWALHeaderChecksum(tampered)
		dir := t.TempDir()
		src := filepath.Join(dir, "enc.db-wal")
		if err := os.WriteFile(src, tampered, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := decryptWAL(src, filepath.Join(dir, "plain.db-wal"), block, 4096); err == nil {
			t.Fatalf("page size %d accepted", ps)
		}
	}
}

func TestDecryptWALBindsToMainDBPageSize(t *testing.T) {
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
	if ps, err := sqlitePageSize(dst); err != nil || ps != 4096 {
		t.Fatalf("page size = %d, %v; want 4096", ps, err)
	}
	setWALHeaderChecksum(walBytes)
	walSrc := filepath.Join(dir, "enc.db-wal")
	if err := os.WriteFile(walSrc, walBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if frames, err := decryptWAL(walSrc, filepath.Join(dir, "ok.db-wal"), block, 4096); err != nil || frames != 1 {
		t.Fatalf("matching page size frames = %d, err = %v", frames, err)
	}

	plain, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	copyPlain := bytes.Clone(plain)
	binary.BigEndian.PutUint16(copyPlain[16:18], 8192)
	if err := os.WriteFile(dst, copyPlain, 0o600); err != nil {
		t.Fatal(err)
	}
	if ps, err := sqlitePageSize(dst); err != nil || ps != 8192 {
		t.Fatalf("page size = %d, %v; want 8192", ps, err)
	}
	if frames, err := decryptWAL(walSrc, filepath.Join(dir, "mismatch.db-wal"), block, 8192); err == nil {
		t.Fatalf("WAL page size 4096 accepted for main DB page size 8192 (frames = %d)", frames)
	}
}

func TestSQLitePageSizeFromHeader(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		raw  uint16
		want int
	}{
		{512, 512},
		{8192, 8192},
		{1, 65536},
	} {
		path := filepath.Join(dir, fmt.Sprintf("page_%d.db", tc.raw))
		hdr := make([]byte, 100)
		copy(hdr, "SQLite format 3\x00")
		binary.BigEndian.PutUint16(hdr[16:18], tc.raw)
		if err := os.WriteFile(path, hdr, 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := sqlitePageSize(path); err != nil || got != tc.want {
			t.Fatalf("raw %d: page size = %d, %v; want %d", tc.raw, got, err, tc.want)
		}
	}
	path := filepath.Join(dir, "invalid.db")
	hdr := make([]byte, 100)
	copy(hdr, "SQLite format 3\x00")
	binary.BigEndian.PutUint16(hdr[16:18], 3000)
	if err := os.WriteFile(path, hdr, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlitePageSize(path); err == nil {
		t.Fatal("invalid page size accepted")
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
