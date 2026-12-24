package main

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/k1y0miiii/applemusic-tui/engine"
)

type remoteMockPlayer struct {
	state engine.State
	calls chan string
}

func (p *remoteMockPlayer) Snapshot() (engine.State, error) { return p.state, nil }

func (p *remoteMockPlayer) SetPlaying(want bool) error {
	if want {
		p.calls <- "play"
	} else {
		p.calls <- "pause"
	}
	return nil
}

func (p *remoteMockPlayer) Play(kind, id string) error {
	p.calls <- "play/" + kind + "/" + id
	return nil
}

func (p *remoteMockPlayer) Next() error { p.calls <- "next"; return nil }
func (p *remoteMockPlayer) Prev() error { p.calls <- "prev"; return nil }

func (p *remoteMockPlayer) Search(term string) (engine.SearchResults, error) {
	return engine.SearchResults{
		Songs: []engine.Track{{ID: "123", Title: term, Artist: "Artist"}},
	}, nil
}

func TestRemoteCommands(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("APPDATA", dir)
	quit := make(chan struct{}, 1)
	server, err := openRemote(quit)
	if err != nil {
		t.Fatal(err)
	}
	defer server.close()

	if other, err := openRemote(quit); err == nil {
		other.close()
		t.Fatal("second server acquired the same endpoint")
	}

	address := server.listener.Addr().String()
	intruder, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	_ = intruder.SetDeadline(time.Now().Add(time.Second))
	if err := json.NewEncoder(intruder).Encode(remoteRequest{Token: "wrong", Args: []string{"stop"}}); err != nil {
		intruder.Close()
		t.Fatal(err)
	}
	var reply remoteResponse
	if err := json.NewDecoder(intruder).Decode(&reply); err == nil {
		intruder.Close()
		t.Fatal("unauthenticated client received a reply")
	}
	intruder.Close()
	select {
	case <-quit:
		t.Fatal("unauthenticated client stopped the player")
	default:
	}

	call := func(args ...string) remoteResponse {
		t.Helper()
		response, err := callRemote(args)
		if err != nil {
			t.Fatal(err)
		}
		return response
	}
	if got := call("now-playing", "--json").Error; got != "the player is still starting" {
		t.Fatalf("unexpected startup error: %q", got)
	}
	player := &remoteMockPlayer{
		state: engine.State{
			Playing: true, Pos: 1234 * time.Millisecond, Dur: 3 * time.Minute,
			Now: engine.Track{ID: "123", Title: "Title", Artist: "Artist", Album: "Album"},
		},
		calls: make(chan string, 8),
	}
	server.ready(player)
	for _, cmd := range [][]string{{"play"}, {"pause"}, {"play", "album", "42"}, {"next"}, {"prev"}} {
		if got := call(cmd...).Error; got != "" {
			t.Fatalf("%v: %s", cmd, got)
		}
	}
	var calls []string
	for range 5 {
		select {
		case got := <-player.calls:
			calls = append(calls, got)
		case <-time.After(time.Second):
			t.Fatal("missing player command")
		}
	}
	if want := []string{"play", "pause", "play/album/42", "next", "prev"}; !reflect.DeepEqual(calls, want) {
		t.Fatalf("player calls = %v, want %v", calls, want)
	}
	if got := call("search", "multi", "word").Output; got != "song\t123\tmulti word\tArtist\n" {
		t.Fatalf("unexpected search output: %q", got)
	}
	if got := call("now-playing", "--json").Output; got != "{\"track\":{\"id\":\"123\",\"title\":\"Title\",\"artist\":\"Artist\",\"album\":\"Album\"},\"playing\":true,\"position_ms\":1234,\"duration_ms\":180000}\n" {
		t.Fatalf("unexpected now-playing output: %q", got)
	}
	if got := call("sleep", "20ms").Error; got != "" {
		t.Fatal(got)
	}
	select {
	case got := <-player.calls:
		if got != "pause" {
			t.Fatalf("sleep timer invoked %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("sleep timer did not pause playback")
	}
	if got := call("sleep", "status").Output; got != "off\n" {
		t.Fatalf("unexpected sleep status: %q", got)
	}
	if got := call("stop").Error; got != "" {
		t.Fatal(got)
	}
	select {
	case <-quit:
	case <-time.After(time.Second):
		t.Fatal("stop did not signal the player")
	}
}

func TestRemoteEndpointIsReplacedAfterCrash(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("APPDATA", dir)
	server, err := openRemote(make(chan struct{}, 1))
	if err != nil {
		t.Fatal(err)
	}
	path, staleToken := server.path, server.token
	server.close()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("endpoint still exists after cleanup: %v", err)
	}
	if err := os.WriteFile(path, []byte(`{"port":12345,"token":"stale"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	server, err = openRemote(make(chan struct{}, 1))
	if err != nil {
		t.Fatal(err)
	}
	defer server.close()
	if server.token == staleToken || filepath.Base(server.path) != "endpoint.json" {
		t.Fatal("server did not generate a fresh endpoint")
	}
}
