package vault

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOpenReadOnlyLeavesDataDirUntouched(t *testing.T) {
	root := t.TempDir()
	missing := filepath.Join(root, "missing")
	if _, err := OpenReadOnly(Options{DataDir: missing}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("read-only open created %s: %v", missing, err)
	}

	existing := filepath.Join(root, "existing")
	if err := os.Mkdir(existing, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(existing, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenReadOnly(Options{DataDir: existing}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(existing)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Fatalf("read-only open changed mode to %#o", info.Mode().Perm())
	}
}

func TestSourceChangedPrefersSyncedSourceDir(t *testing.T) {
	root := t.TempDir()
	dirA := filepath.Join(root, "A")
	dirB := filepath.Join(root, "B")
	for _, d := range []string{dirA, dirB} {
		if err := os.MkdirAll(filepath.Join(d, "DBFiles"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dirA, "DBFiles", "dingtalk.db"), []byte("A"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirB, "DBFiles", "dingtalk.db"), []byte("B"), 0o644); err != nil {
		t.Fatal(err)
	}
	dataDir := filepath.Join(root, "data")
	if err := os.MkdirAll(filepath.Join(dataDir, "decrypted"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "decrypted", "current"), []byte(`{"snapshot":"x.db","uid":"123"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	v := &Vault{
		dataDir: dataDir, dingtalkDir: dirB,
		state: state{Fingerprint: fingerprint(dirA, "123"), SourceDir: filepath.Clean(dirA)},
	}
	if v.SourceChanged() {
		t.Fatal("current override dir masked unchanged synced source")
	}
	v.dingtalkDir = filepath.Join(root, "missing")
	if v.SourceChanged() {
		t.Fatal("missing override dir masked unchanged synced source")
	}
	if err := os.WriteFile(filepath.Join(dirA, "DBFiles", "dingtalk.db"), []byte("A-changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !v.SourceChanged() {
		t.Fatal("changed synced source not detected with other override dir")
	}
}
