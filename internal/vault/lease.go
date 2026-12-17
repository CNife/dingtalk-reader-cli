package vault

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/CNife/dingtalk-reader-cli/internal/sqlitex"
)

const (
	writerLeaseWait  = 3 * time.Second
	writerLeaseRetry = 25 * time.Millisecond
)

type sqliteCoder interface {
	Code() int
}

func sqliteBusy(err error) bool {
	if err == nil {
		return false
	}
	var coder sqliteCoder
	if errors.As(err, &coder) {
		code := coder.Code() & 0xff
		if code == 5 || code == 6 {
			return true
		}
	}
	raw := strings.ToLower(err.Error())
	return strings.Contains(raw, "sqlite_busy") || strings.Contains(raw, "database is locked") || strings.Contains(raw, "database is busy")
}

func tryWriterLease(ctx context.Context, lockPath string) (func(), error) {
	db, err := sqlitex.Open(lockPath, "")
	if err != nil {
		return nil, err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		db.Close()
		return nil, err
	}
	fail := func(e error) (func(), error) {
		conn.Close()
		db.Close()
		return nil, e
	}
	if _, err := conn.ExecContext(ctx, "PRAGMA busy_timeout=0"); err != nil {
		return fail(err)
	}
	if _, err := conn.ExecContext(ctx, "PRAGMA journal_mode=MEMORY"); err != nil {
		if sqliteBusy(err) {
			conn.Close()
			db.Close()
			return nil, nil
		}
		return fail(err)
	}
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		if sqliteBusy(err) {
			conn.Close()
			db.Close()
			return nil, nil
		}
		return fail(err)
	}
	var once sync.Once
	release := func() {
		once.Do(func() {
			_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
			conn.Close()
			db.Close()
		})
	}
	return release, nil
}

func acquireWriterLease(ctx context.Context, lockPath string, wait, retry time.Duration) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(lockPath, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return nil, err
	}
	f.Close()
	if retry <= 0 {
		retry = writerLeaseRetry
	}
	deadline := time.Now().Add(wait)
	for {
		release, err := tryWriterLease(ctx, lockPath)
		if err != nil {
			return nil, err
		}
		if release != nil {
			return release, nil
		}
		if wait <= 0 {
			return nil, ErrBusy
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil, ErrBusy
		}
		sleep := retry
		if sleep > remaining {
			sleep = remaining
		}
		time.Sleep(sleep)
	}
}
