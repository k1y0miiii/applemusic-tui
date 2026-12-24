package lyrics

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestFetchCachedReusesLyricsOffline(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lyrics", "track.json")
	ctx := context.Background()
	want := ParseLRC("[00:05] test line")

	ly, err := fetchCached(ctx, path, func(context.Context) (Lyrics, error) {
		return want, nil
	})
	if err != nil || !reflect.DeepEqual(ly, want) {
		t.Fatalf("first fetch = %+v, %v, want %+v", ly, err, want)
	}
	ly, err = fetchCached(ctx, path, func(context.Context) (Lyrics, error) {
		return Lyrics{}, errors.New("offline")
	})
	if err != nil || !reflect.DeepEqual(ly, want) {
		t.Fatalf("offline fetch = %+v, %v, want %+v", ly, err, want)
	}
}

func TestFetchCachedRetriesAfterEmptyOrCorruptEntry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "track.json")
	ctx := context.Background()
	if err := os.WriteFile(path, []byte(`{"Synced":true,"Lines":`), 0o600); err != nil {
		t.Fatal(err)
	}
	offline := errors.New("offline")
	_, err := fetchCached(ctx, path, func(context.Context) (Lyrics, error) {
		return Lyrics{}, offline
	})
	if !errors.Is(err, offline) {
		t.Fatalf("fetch with corrupt entry returned %v, want %v", err, offline)
	}

	_, err = fetchCached(ctx, path, func(context.Context) (Lyrics, error) {
		return Lyrics{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := readCache(path); ok {
		t.Fatal("an empty search should leave future lookups free to retry")
	}
	want := plain("first\nsecond")
	ly, err := fetchCached(ctx, path, func(context.Context) (Lyrics, error) {
		return want, nil
	})
	if err != nil || !reflect.DeepEqual(ly, want) {
		t.Fatalf("recovered fetch = %+v, %v, want %+v", ly, err, want)
	}
	if ly, ok := readCache(path); !ok || !reflect.DeepEqual(ly, want) {
		t.Fatalf("recovered cache = %+v, %v, want %+v", ly, ok, want)
	}
}
