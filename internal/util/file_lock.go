package util

import (
	"os"
	"time"
)

const (
	busyAttempts   = 50
	busyRetryDelay = 10 * time.Millisecond
)

// retryBusy runs op and retries while it fails with a busy error (see IsFileBusy).
func retryBusy(op func() error) error {
	for i := 1; ; i++ {
		err := op()
		if err == nil || !IsFileBusy(err) || i == busyAttempts {
			return err
		}
		time.Sleep(busyRetryDelay)
	}
}

// CreateLockFile exclusively creates path (O_EXCL). Callers check os.IsExist.
func CreateLockFile(path string) (*os.File, error) {
	var f *os.File
	err := retryBusy(func() error {
		var err error
		f, err = os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		return err
	})
	return f, err
}

// RemoveLockFile removes path, retrying while a reader holds it.
func RemoveLockFile(path string) error {
	return retryBusy(func() error { return os.Remove(path) })
}

// ReadFileRetry reads path, retrying while a writer holds it.
func ReadFileRetry(path string) ([]byte, error) {
	var raw []byte
	err := retryBusy(func() error {
		var err error
		raw, err = os.ReadFile(path)
		return err
	})
	return raw, err
}
