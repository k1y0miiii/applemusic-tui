package main

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

func checkRemoteDir(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("local player endpoint path is not a directory: %s", path)
	}
	return nil
}

func lockRemote(path string) (func(), error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	var overlap windows.Overlapped
	if err := windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &overlap); err != nil {
		file.Close()
		return nil, fmt.Errorf("could not reserve local player endpoint (is amtui already running?): %w", err)
	}
	return func() { file.Close() }, nil
}
