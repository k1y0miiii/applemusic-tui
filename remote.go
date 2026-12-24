package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/k1y0miiii/applemusic-tui/engine"
	"github.com/k1y0miiii/applemusic-tui/lyrics"
)

type remotePlayer interface {
	Snapshot() (engine.State, error)
	SetPlaying(bool) error
	Play(kind, id string) error
	Next() error
	Prev() error
	Search(term string) (engine.SearchResults, error)
}

type remoteRequest struct {
	Token string   `json:"token"`
	Args  []string `json:"args"`
}

type remoteResponse struct {
	Output string `json:"output,omitempty"`
	Error  string `json:"error,omitempty"`
}

type remoteNow struct {
	Track      *remoteTrack `json:"track"`
	Playing    bool         `json:"playing"`
	PositionMS int64        `json:"position_ms"`
	DurationMS int64        `json:"duration_ms"`
}

type remoteTrack struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Artist string `json:"artist"`
	Album  string `json:"album"`
}

const remoteUsage = `Usage: amtui [command]

  daemon                      run the player in the foreground without the TUI
  play [kind id]              resume playback or play a song, album, or playlist
  pause                       pause playback
  next | prev                 change tracks
  search <query>              search the Apple Music catalog
  now-playing [--json]        display the current track and playback state
  lyrics                      display lyrics for the current track
  sleep <duration|off|status> manage the sleep timer (e.g. 20m)
  stop                        shut down the running player
`

func runRemote(args []string) (exit int, handled bool) {
	if len(args) == 0 {
		return 0, false
	}
	switch args[0] {
	case "-h", "--help", "help":
		fmt.Print(remoteUsage)
		return 0, true
	case "daemon", "play", "pause", "next", "prev", "search", "now-playing", "lyrics", "sleep", "stop":
	default:
		return 0, false
	}
	if err := validateRemoteArgs(args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2, true
	}
	if args[0] == "daemon" {
		if err := runDaemon(); err != nil {
			fmt.Fprintln(os.Stderr, "amtui:", err)
			return 1, true
		}
		return 0, true
	}

	resp, err := callRemote(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, "amtui:", err)
		return 1, true
	}
	if resp.Error != "" {
		fmt.Fprintln(os.Stderr, "amtui:", remotePlain(resp.Error))
		return 1, true
	}
	fmt.Print(resp.Output)
	return 0, true
}

func validateRemoteArgs(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("missing command")
	}
	switch args[0] {
	case "play":
		if len(args) == 1 || (len(args) == 3 && strings.TrimSpace(args[2]) != "" &&
			(args[1] == "song" || args[1] == "album" || args[1] == "playlist")) {
			return nil
		}
		return fmt.Errorf("usage: amtui play [<song|album|playlist> <id>]")
	case "search":
		if len(args) >= 2 && strings.TrimSpace(strings.Join(args[1:], " ")) != "" {
			return nil
		}
		return fmt.Errorf("usage: amtui search <query>")
	case "now-playing":
		if len(args) == 1 || (len(args) == 2 && args[1] == "--json") {
			return nil
		}
		return fmt.Errorf("usage: amtui now-playing [--json]")
	case "sleep":
		if len(args) == 2 {
			switch args[1] {
			case "off", "status":
				return nil
			}
			if delay, err := time.ParseDuration(args[1]); err == nil && delay > 0 {
				return nil
			}
		}
		return fmt.Errorf("usage: amtui sleep <duration|off|status> (e.g. 20m)")
	case "daemon", "pause", "next", "prev", "lyrics", "stop":
		if len(args) == 1 {
			return nil
		}
		return fmt.Errorf("usage: amtui %s", args[0])
	default:
		return fmt.Errorf("unknown command")
	}
}

func runDaemon() error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	quit := make(chan struct{}, 1)
	server, err := openRemote(quit)
	if err != nil {
		return err
	}
	defer server.close()
	go func() {
		select {
		case <-quit:
			cancel()
		case <-ctx.Done():
		}
	}()
	eng, err := engine.ConnectContext(ctx, func(status string) {
		fmt.Fprintln(os.Stderr, status)
	})
	if ctx.Err() != nil {
		if eng != nil {
			eng.Close()
		}
		return nil
	}
	if err != nil {
		return err
	}
	server.ready(eng)
	closeDiscord := startDiscord(eng)
	defer eng.Close()
	defer closeDiscord()
	defer server.close()
	poll := time.NewTicker(time.Second)
	defer poll.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-poll.C:
			state, err := eng.State()
			if err == nil && state.Err != "" {
				fmt.Fprintln(os.Stderr, "amtui:", remotePlain(state.Err))
			}
		}
	}
}

// startRemote attaches local commands and optional Discord presence to a TUI engine.
func startRemote(eng *engine.Engine, quit chan struct{}) (cleanup func(), sleep func(string) string) {
	closeDiscord := startDiscord(eng)
	server, err := openRemote(quit)
	if err != nil {
		timer := &remoteSleep{player: eng}
		return func() {
			timer.close()
			closeDiscord()
		}, timer.command
	}
	server.ready(eng)
	return func() {
		server.close()
		closeDiscord()
	}, server.sleepTimer.command
}

func dispatchRemote(ctx context.Context, eng remotePlayer, args []string) (string, error) {
	switch args[0] {
	case "play":
		if len(args) > 1 {
			return "", eng.Play(args[1], args[2])
		}
		return "", eng.SetPlaying(true)
	case "pause":
		return "", eng.SetPlaying(false)
	case "next":
		return "", eng.Next()
	case "prev":
		return "", eng.Prev()
	case "search":
		results, err := eng.Search(strings.Join(args[1:], " "))
		if err != nil {
			return "", err
		}
		var out strings.Builder
		for i, tracks := range [][]engine.Track{results.Songs, results.Albums, results.Playlists} {
			kind := []string{"song", "album", "playlist"}[i]
			for _, track := range tracks {
				fmt.Fprintf(&out, "%s\t%s\t%s\t%s\n", kind, remotePlain(track.ID), remotePlain(track.Title), remotePlain(track.Artist))
			}
		}
		return out.String(), nil
	case "now-playing", "lyrics":
		state, err := eng.Snapshot()
		if err != nil {
			return "", err
		}
		if args[0] == "now-playing" {
			return renderRemoteNow(state, len(args) == 2)
		}
		if state.Now.ID == "" {
			return "", fmt.Errorf("no current track")
		}
		data, err := lyrics.Fetch(ctx, state.Now.Artist, state.Now.Title, state.Dur)
		if err != nil {
			return "", err
		}
		if len(data.Lines) == 0 {
			return "", fmt.Errorf("lyrics unavailable")
		}
		var out strings.Builder
		for _, line := range data.Lines {
			fmt.Fprintln(&out, remotePlain(line.Text))
		}
		return out.String(), nil
	default:
		return "", fmt.Errorf("unknown command")
	}
}

func remotePlain(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}
