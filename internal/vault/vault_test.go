package vault

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWriterLeaseBlocksConcurrentWriterAndReleases(t *testing.T) {
	dir := t.TempDir()
	lockPath := filepath.Join(dir, "writer.lock.sqlite")
	release, err := acquireWriterLease(context.Background(), lockPath, time.Second, 10*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := acquireWriterLease(context.Background(), lockPath, 80*time.Millisecond, 10*time.Millisecond); !errors.Is(err, ErrBusy) {
		t.Fatalf("second writer err = %v, want ErrBusy", err)
	}
	release()
	release2, err := acquireWriterLease(context.Background(), lockPath, time.Second, 10*time.Millisecond)
	if err != nil {
		t.Fatalf("reacquire after release: %v", err)
	}
	release2()
	info, err := os.Stat(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("lock mode = %#o, want 0600", info.Mode().Perm())
	}
}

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

func TestSyncNeededComparesRecordedSource(t *testing.T) {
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
	snap := &Snapshot{UID: "123", meta: map[string]string{"source_fingerprint": fingerprint(dirA, "123"), "source_dir": filepath.Clean(dirA)}}
	v.dingtalkDir = ""
	if changed, observed := v.SyncNeeded(snap); !observed || changed {
		t.Fatalf("unchanged source: changed=%v observed=%v", changed, observed)
	}
	if err := os.WriteFile(filepath.Join(dirA, "DBFiles", "dingtalk.db"), []byte("A-changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if changed, observed := v.SyncNeeded(snap); !observed || !changed {
		t.Fatalf("changed source: changed=%v observed=%v", changed, observed)
	}
	if changed, observed := v.SyncNeeded(&Snapshot{UID: "123", meta: map[string]string{"source_fingerprint": "other", "source_dir": filepath.Join(root, "missing")}}); observed || changed {
		t.Fatalf("missing source should degrade to read-only: changed=%v observed=%v", changed, observed)
	}
	v.dingtalkDir = dirB
	if changed, observed := v.SyncNeeded(&Snapshot{UID: "123", meta: map[string]string{"source_fingerprint": "other", "source_dir": filepath.Clean(dirA)}}); !observed || !changed {
		t.Fatalf("explicit override dir should be observed: changed=%v observed=%v", changed, observed)
	}
}

func TestCleanupWithoutCurrentRemovesUnpublishedFiles(t *testing.T) {
	dir := t.TempDir()
	dec := filepath.Join(dir, "decrypted")
	if err := os.MkdirAll(dec, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"raw_1.db", "dingtalk_1.db", "dingtalk_1.db-wal"} {
		if err := os.WriteFile(filepath.Join(dec, p), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	v := &Vault{dataDir: dir}
	v.cleanup()
	for _, p := range []string{"raw_1.db", "dingtalk_1.db", "dingtalk_1.db-wal"} {
		if _, err := os.Stat(filepath.Join(dec, p)); !os.IsNotExist(err) {
			t.Fatalf("unpublished file survived cleanup: %s", p)
		}
	}
}

func TestCleanupKeepsCurrentSnapshotOnly(t *testing.T) {
	dir := t.TempDir()
	dec := filepath.Join(dir, "decrypted")
	if err := os.MkdirAll(dec, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"dingtalk_2.db", "dingtalk_2.db-wal", "dingtalk_1.db", "raw_3.db"} {
		if err := os.WriteFile(filepath.Join(dec, p), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dec, "current"), []byte(`{"snapshot":"dingtalk_2.db","uid":"123"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	v := &Vault{dataDir: dir}
	v.cleanup()
	for _, p := range []string{"dingtalk_2.db", "dingtalk_2.db-wal"} {
		if _, err := os.Stat(filepath.Join(dec, p)); err != nil {
			t.Fatalf("current snapshot file removed: %s: %v", p, err)
		}
	}
	for _, p := range []string{"dingtalk_1.db", "raw_3.db"} {
		if _, err := os.Stat(filepath.Join(dec, p)); !os.IsNotExist(err) {
			t.Fatalf("stale file survived cleanup: %s", p)
		}
	}
}

func TestSyncRollbackRestoresLockedDiskState(t *testing.T) {
	accountDir, uid, _ := encryptedAccount(t, 4096)
	dataDir := t.TempDir()
	opts := Options{DataDir: dataDir, DingTalkDir: accountDir, UID: uid}
	initial, err := Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := initial.Sync(true); err != nil {
		t.Fatal(err)
	}
	stale, err := Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fresh.Sync(true); err != nil {
		t.Fatal(err)
	}
	want := fresh.loadState()
	if want.Snapshot == stale.state.Snapshot {
		t.Fatalf("test setup did not advance disk state: stale=%+v want=%+v", stale.state, want)
	}
	if err := os.Mkdir(filepath.Join(dataDir, "decrypted", "current.tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := stale.Sync(true); err == nil {
		t.Fatal("sync succeeded despite publish failure")
	}
	got := stale.loadState()
	if got != want {
		t.Fatalf("rolled back sync state = %+v, want %+v", got, want)
	}
}

func TestSyncRefusesPublishWhenStateUnreadable(t *testing.T) {
	for _, mode := range []string{"corrupt", "directory"} {
		t.Run(mode, func(t *testing.T) {
			accountDir, uid, _ := encryptedAccount(t, 4096)
			dataDir := t.TempDir()
			opts := Options{DataDir: dataDir, DingTalkDir: accountDir, UID: uid}
			initial, err := Open(opts)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := initial.Sync(true); err != nil {
				t.Fatal(err)
			}
			currentPath := filepath.Join(dataDir, "decrypted", "current")
			oldCurrent, err := os.ReadFile(currentPath)
			if err != nil {
				t.Fatal(err)
			}
			oldSnap := initial.state.Snapshot
			statePath := filepath.Join(dataDir, "sync_state.json")
			corrupt := []byte("{not json")
			if mode == "corrupt" {
				if err := os.WriteFile(statePath, corrupt, 0o600); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.Remove(statePath); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(statePath, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			v, err := Open(opts)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := v.Sync(true); err == nil {
				t.Fatal("sync succeeded despite unreadable state")
			}
			if mode == "corrupt" {
				gotState, err := os.ReadFile(statePath)
				if err != nil {
					t.Fatal(err)
				}
				if string(gotState) != string(corrupt) {
					t.Fatalf("corrupt state was overwritten: %q", gotState)
				}
			} else if info, err := os.Stat(statePath); err != nil || !info.IsDir() {
				t.Fatalf("state directory changed: info=%v err=%v", info, err)
			}
			gotCurrent, err := os.ReadFile(currentPath)
			if err != nil {
				t.Fatal(err)
			}
			if string(gotCurrent) != string(oldCurrent) {
				t.Fatalf("current changed: %s -> %s", oldCurrent, gotCurrent)
			}
			if _, err := os.Stat(filepath.Join(dataDir, "decrypted", oldSnap)); err != nil {
				t.Fatalf("old snapshot missing: %v", err)
			}
		})
	}
}
