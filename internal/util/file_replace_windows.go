//go:build windows

package util

import (
	"errors"
	"syscall"
	"unsafe"
)

const (
	moveFileReplaceExisting = 0x00000001
	moveFileWriteThrough    = 0x00000008
	errorSharingViolation   = syscall.Errno(32)
)

var (
	replaceKernel32 = syscall.NewLazyDLL("kernel32.dll")
	moveFileExProc  = replaceKernel32.NewProc("MoveFileExW")
)

// IsFileBusy reports a transient error: another handle holds the file open
// (Go opens files without FILE_SHARE_DELETE) or the file is pending delete.
func IsFileBusy(err error) bool {
	return errors.Is(err, syscall.ERROR_ACCESS_DENIED) || errors.Is(err, errorSharingViolation)
}

// ReplaceFile moves tmpPath over path, retrying while path is busy.
func ReplaceFile(tmpPath, path string) error {
	from, err := syscall.UTF16PtrFromString(tmpPath)
	if err != nil {
		return err
	}
	to, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	return retryBusy(func() error {
		r, _, callErr := moveFileExProc.Call(uintptr(unsafe.Pointer(from)), uintptr(unsafe.Pointer(to)), moveFileReplaceExisting|moveFileWriteThrough)
		if r != 0 {
			return nil
		}
		return callErr
	})
}
