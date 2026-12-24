//go:build !windows

package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

func dialDiscord(ctx context.Context) (discordStream, error) {
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	dirs := []string{runtimeDir, os.TempDir()}
	if runtimeDir != "" {
		dirs = append(dirs, filepath.Join(runtimeDir, "app", "com.discordapp.Discord"),
			filepath.Join(runtimeDir, "snap.discord"))
	}
	dialer := net.Dialer{Timeout: 250 * time.Millisecond}
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		for i := 0; i < 10; i++ {
			path := filepath.Join(dir, fmt.Sprintf("discord-ipc-%d", i))
			socket, err := filepath.EvalSymlinks(path)
			if err == nil && ownDiscordSocket(socket) {
				if conn, err := dialer.DialContext(ctx, "unix", socket); err == nil {
					return conn, nil
				}
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
		}
	}
	return nil, fmt.Errorf("Discord IPC unavailable")
}

func ownDiscordSocket(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSocket == 0 {
		return false
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	return ok && owner.Uid == uint32(os.Geteuid())
}
