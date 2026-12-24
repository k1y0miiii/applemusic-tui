package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/k1y0miiii/applemusic-tui/engine"
)

const (
	discordHandshake = 0
	discordFrame     = 1
	discordClose     = 2
	discordPing      = 3
	discordPong      = 4
)

type discordStream interface {
	io.ReadWriteCloser
	SetDeadline(time.Time) error
}

type discordActivity struct {
	Details    string            `json:"details"`
	State      string            `json:"state,omitempty"`
	Timestamps discordTimestamps `json:"timestamps"`
}

type discordTimestamps struct {
	Start int64 `json:"start,omitempty"`
	End   int64 `json:"end,omitempty"`
}

func startDiscord(eng *engine.Engine) func() {
	clientID := strings.TrimSpace(os.Getenv("AMTUI_DISCORD_CLIENT_ID"))
	if _, err := strconv.ParseUint(clientID, 10, 64); err != nil || clientID == "0" {
		return func() {}
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		followDiscord(ctx, eng.Snapshot, clientID)
	}()
	return func() {
		cancel()
		// The engine can be busy with another CDP command. Let shutdown proceed
		// while Discord clears its presence with its own short deadline.
		select {
		case <-done:
		case <-time.After(750 * time.Millisecond):
		}
	}
}

func followDiscord(ctx context.Context, snapshot func() (engine.State, error), clientID string) {
	var conn discordStream
	var published *discordActivity
	var publishedID string
	var refreshed time.Time
	defer func() {
		if conn != nil {
			defer conn.Close()
			if published != nil {
				_ = setDiscordActivity(conn, nil)
			}
		}
	}()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}

		state, err := snapshot()
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			state = engine.State{}
		}
		next := activityForDiscord(state, time.Now())
		if next == nil && published == nil {
			continue
		}
		if conn == nil {
			conn, err = dialDiscord(ctx)
			if err != nil {
				continue
			}
			if err := handshakeDiscord(conn, clientID); err != nil {
				conn.Close()
				conn = nil
				continue
			}
		}
		if next != nil && published != nil && state.Now.ID == publishedID && next.Details == published.Details &&
			next.State == published.State && absDiscordTime(next.Timestamps.Start-published.Timestamps.Start) <= 3 &&
			absDiscordTime(next.Timestamps.End-published.Timestamps.End) <= 3 {
			if time.Since(refreshed) < 30*time.Second {
				continue
			}
			next = published // refresh the connection without resetting the displayed timer
		}
		if err := setDiscordActivity(conn, next); err != nil {
			conn.Close()
			conn, published = nil, nil
			continue
		}
		published, publishedID, refreshed = next, state.Now.ID, time.Now()
	}
}

func absDiscordTime(delta int64) int64 {
	if delta < 0 {
		return -delta
	}
	return delta
}

func activityForDiscord(state engine.State, now time.Time) *discordActivity {
	if !state.Authed || !state.Playing || state.Now.ID == "" || state.Now.Title == "" {
		return nil
	}
	dur := state.Dur
	if dur <= 0 {
		dur = state.Now.Duration
	}
	pos := max(0, state.Pos)
	if dur > 0 {
		pos = min(pos, dur)
	}
	start := now.Add(-pos)
	activity := &discordActivity{
		Details: discordText(state.Now.Title),
		State:   discordText(state.Now.Artist),
		Timestamps: discordTimestamps{
			Start: start.Unix(),
		},
	}
	if dur > 0 {
		activity.Timestamps.End = start.Add(dur).Unix()
	}
	return activity
}

func discordText(text string) string {
	characters := []rune(remotePlain(text))
	return string(characters[:min(128, len(characters))])
}

func handshakeDiscord(conn discordStream, clientID string) error {
	if err := conn.SetDeadline(time.Now().Add(700 * time.Millisecond)); err != nil {
		return err
	}
	if err := writeDiscord(conn, discordHandshake, map[string]any{"v": 1, "client_id": clientID}); err != nil {
		return err
	}
	reply, err := readDiscord(conn)
	if err != nil {
		return err
	}
	if reply.Event != "READY" {
		return fmt.Errorf("Discord IPC did not acknowledge handshake")
	}
	return nil
}

func setDiscordActivity(conn discordStream, activity *discordActivity) error {
	if err := conn.SetDeadline(time.Now().Add(700 * time.Millisecond)); err != nil {
		return err
	}
	nonce := strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := writeDiscord(conn, discordFrame, map[string]any{
		"cmd":   "SET_ACTIVITY",
		"args":  map[string]any{"pid": os.Getpid(), "activity": activity},
		"nonce": nonce,
	}); err != nil {
		return err
	}
	for {
		reply, err := readDiscord(conn)
		if err != nil {
			return err
		}
		if reply.Nonce == nonce {
			return nil
		}
	}
}

type discordReply struct {
	Event string `json:"evt"`
	Nonce string `json:"nonce"`
}

func readDiscord(conn discordStream) (discordReply, error) {
	for {
		var header [8]byte
		if _, err := io.ReadFull(conn, header[:]); err != nil {
			return discordReply{}, err
		}
		op, size := binary.LittleEndian.Uint32(header[:4]), binary.LittleEndian.Uint32(header[4:])
		if size > 1<<20 {
			return discordReply{}, fmt.Errorf("Discord IPC frame exceeds size limit")
		}
		body := make([]byte, size)
		if _, err := io.ReadFull(conn, body); err != nil {
			return discordReply{}, err
		}
		switch op {
		case discordPing:
			if err := writeDiscordFrame(conn, discordPong, body); err != nil {
				return discordReply{}, err
			}
		case discordClose:
			return discordReply{}, fmt.Errorf("Discord closed IPC")
		case discordFrame:
			var reply discordReply
			if err := json.Unmarshal(body, &reply); err != nil {
				return discordReply{}, err
			}
			if reply.Event == "ERROR" {
				return discordReply{}, fmt.Errorf("Discord rejected IPC request")
			}
			return reply, nil
		default:
			return discordReply{}, fmt.Errorf("unexpected Discord IPC frame")
		}
	}
}

func writeDiscord(w io.Writer, op uint32, value any) error {
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return writeDiscordFrame(w, op, body)
}

func writeDiscordFrame(w io.Writer, op uint32, body []byte) error {
	frame := make([]byte, 8, 8+len(body))
	binary.LittleEndian.PutUint32(frame[:4], op)
	binary.LittleEndian.PutUint32(frame[4:8], uint32(len(body)))
	frame = append(frame, body...)
	n, err := w.Write(frame)
	if err == nil && n != len(frame) {
		return io.ErrShortWrite
	}
	return err
}
