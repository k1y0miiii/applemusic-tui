package lyrics

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const maxCacheEntryBytes = 1 << 20

func cachePath(artist, title string, duration time.Duration) string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	key := fmt.Sprintf("%q %q %d", strings.TrimSpace(artist), strings.TrimSpace(title), duration)
	name := fmt.Sprintf("%x.json", sha256.Sum256([]byte(key)))
	return filepath.Join(dir, "amtui", "lyrics", name)
}

func fetchCached(ctx context.Context, path string, fetch func(context.Context) (Lyrics, error)) (Lyrics, error) {
	if path != "" {
		if cached, ok := readCache(path); ok {
			return cached, nil
		}
	}
	ly, err := fetch(ctx)
	if err == nil && path != "" && len(ly.Lines) != 0 {
		_ = writeCache(path, ly)
	}
	return ly, err
}

func readCache(path string) (Lyrics, bool) {
	file, err := os.Open(path)
	if err != nil {
		return Lyrics{}, false
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxCacheEntryBytes+1))
	if err != nil || len(data) > maxCacheEntryBytes {
		return Lyrics{}, false
	}
	var ly Lyrics
	if err := json.Unmarshal(data, &ly); err != nil || len(ly.Lines) == 0 {
		return Lyrics{}, false
	}
	var prev time.Duration
	for _, line := range ly.Lines {
		if (ly.Synced && line.At < prev) || (!ly.Synced && line.At != -1) {
			return Lyrics{}, false
		}
		prev = line.At
	}
	return ly, true
}

func writeCache(path string, ly Lyrics) error {
	data, err := json.Marshal(ly)
	if err != nil {
		return err
	}
	if len(data) > maxCacheEntryBytes {
		return fmt.Errorf("lyrics cache entry exceeds %d bytes", maxCacheEntryBytes)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, "lyrics-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name()) // only a temporary file created by this write
	_, writeErr := file.Write(data)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	// Readers only see whole entries, including during simultaneous fetches.
	return os.Rename(file.Name(), path)
}
