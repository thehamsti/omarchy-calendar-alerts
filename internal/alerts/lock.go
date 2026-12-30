package alerts

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const (
	lockFileName       = ".lock"
	defaultLockTimeout = 5 * time.Second
	lockRetryInterval  = 25 * time.Millisecond
)

func WithStateLock(stateDir string, timeout time.Duration, fn func() error) error {
	return WithLockFile(stateDir, lockFileName, timeout, fn)
}

func WithLockFile(stateDir, lockName string, timeout time.Duration, fn func() error) error {
	if lockName == "" {
		lockName = lockFileName
	}
	if timeout <= 0 {
		timeout = defaultLockTimeout
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return fmt.Errorf("create state dir %s: %w", stateDir, err)
	}

	lockPath := filepath.Join(stateDir, lockName)
	file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("open lock %s: %w", lockPath, err)
	}
	defer func() {
		_ = file.Close()
	}()

	fd := int(file.Fd())
	deadline := time.Now().Add(timeout)
	for {
		err = syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			defer func() {
				_ = syscall.Flock(fd, syscall.LOCK_UN)
			}()
			return fn()
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) && !errors.Is(err, syscall.EINTR) {
			return fmt.Errorf("acquire lock %s: %w", lockPath, err)
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return fmt.Errorf("acquire lock %s: timed out after %s", lockPath, timeout)
		}
		time.Sleep(min(lockRetryInterval, remaining))
	}
}
