package main

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"testing"
	"time"

	"github.com/k1y0miiii/applemusic-tui/engine"
)

func TestDiscordActivity(t *testing.T) {
	now := time.Unix(1000, 0)
	st := engine.State{
		Authed: true, Playing: true, Pos: 30 * time.Second, Dur: 2 * time.Minute,
		Now: engine.Track{ID: "1", Title: "Test", Artist: "Artist"},
	}
	activity := activityForDiscord(st, now)
	if activity == nil || activity.Details != "Test" || activity.State != "Artist" ||
		activity.Timestamps.Start != 970 || activity.Timestamps.End != 1090 {
		t.Fatalf("unexpected active presence: %#v", activity)
	}
	st.Playing = false
	if activity := activityForDiscord(st, now); activity != nil {
		t.Fatalf("expected paused playback to clear presence: %#v", activity)
	}
}

func TestDiscordIPCHandshakeAndActivity(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	_ = server.SetDeadline(time.Now().Add(time.Second))
	result := make(chan error, 1)
	go func() {
		if err := handshakeDiscord(client, "42"); err != nil {
			result <- err
			return
		}
		result <- setDiscordActivity(client, nil)
	}()

	op, payload := readTestDiscordFrame(t, server)
	var hello struct {
		Version  int    `json:"v"`
		ClientID string `json:"client_id"`
	}
	if err := json.Unmarshal(payload, &hello); err != nil || op != discordHandshake || hello.Version != 1 || hello.ClientID != "42" {
		t.Fatalf("invalid Discord handshake: op %d, payload %s, error %v", op, payload, err)
	}
	writeTestDiscordFrame(t, server, discordPing, []byte(`{ "id": 42 }`))
	op, payload = readTestDiscordFrame(t, server)
	if op != discordPong || string(payload) != `{ "id": 42 }` {
		t.Fatalf("invalid Discord pong: op %d, payload %s", op, payload)
	}
	writeTestDiscordFrame(t, server, discordFrame, []byte(`{"evt":"READY"}`))

	op, payload = readTestDiscordFrame(t, server)
	var activity struct {
		Command string `json:"cmd"`
		Nonce   string `json:"nonce"`
		Args    struct {
			PID      int             `json:"pid"`
			Activity json.RawMessage `json:"activity"`
		} `json:"args"`
	}
	if err := json.Unmarshal(payload, &activity); err != nil || op != discordFrame || activity.Command != "SET_ACTIVITY" ||
		activity.Nonce == "" || activity.Args.PID <= 0 || string(activity.Args.Activity) != "null" {
		t.Fatalf("invalid Discord activity: op %d, payload %s, error %v", op, payload, err)
	}
	ack, err := json.Marshal(map[string]string{"nonce": activity.Nonce})
	if err != nil {
		t.Fatal(err)
	}
	writeTestDiscordFrame(t, server, discordFrame, ack)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

func readTestDiscordFrame(t *testing.T, conn net.Conn) (uint32, []byte) {
	t.Helper()
	var header [8]byte
	if _, err := io.ReadFull(conn, header[:]); err != nil {
		t.Fatal(err)
	}
	size := binary.LittleEndian.Uint32(header[4:])
	if size > 1<<20 {
		t.Fatalf("frame exceeded expected size: %d", size)
	}
	body := make([]byte, size)
	if _, err := io.ReadFull(conn, body); err != nil {
		t.Fatal(err)
	}
	return binary.LittleEndian.Uint32(header[:4]), body
}

func writeTestDiscordFrame(t *testing.T, conn net.Conn, op uint32, body []byte) {
	t.Helper()
	if err := writeDiscordFrame(conn, op, body); err != nil {
		t.Fatal(err)
	}
}
