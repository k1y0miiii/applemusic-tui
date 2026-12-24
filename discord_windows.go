package main

import (
	"context"
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

func dialDiscord(ctx context.Context) (discordStream, error) {
	for i := 0; i < 10; i++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		path := fmt.Sprintf(`\\.\pipe\discord-ipc-%d`, i)
		name, err := windows.UTF16PtrFromString(path)
		if err != nil {
			return nil, err
		}
		handle, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil,
			windows.OPEN_EXISTING, windows.FILE_FLAG_OVERLAPPED|windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION, 0)
		if err == nil {
			return os.NewFile(uintptr(handle), path), nil
		}
	}
	return nil, fmt.Errorf("Discord IPC unavailable")
}
