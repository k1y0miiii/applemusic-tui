package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/k1y0miiii/applemusic-tui/engine"
)

const (
	remoteTimeout = 30 * time.Second
	remoteAddress = "127.0.0.1"
)

type remoteEndpoint struct {
	Port  int    `json:"port"`
	Token string `json:"token"`
}

type remoteServer struct {
	ctx       context.Context
	cancel    context.CancelFunc
	listener  net.Listener
	unlock    func()
	path      string
	token     string
	quit      chan struct{}
	closeOnce sync.Once

	mu         sync.Mutex
	player     remotePlayer
	sleepTimer *remoteSleep
}

func remoteDir() (string, error) {
	config, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(config, "amtui", "remote"), nil
}

func openRemote(quit chan struct{}) (*remoteServer, error) {
	dir, err := remoteDir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := checkRemoteDir(dir); err != nil {
		return nil, err
	}
	unlock, err := lockRemote(filepath.Join(dir, "server.lock"))
	if err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp4", net.JoinHostPort(remoteAddress, "0"))
	if err != nil {
		unlock()
		return nil, err
	}
	var secret [32]byte
	rand.Read(secret[:]) // Go 1.26's crypto/rand.Read always succeeds.
	token := hex.EncodeToString(secret[:])
	endpoint := remoteEndpoint{Port: listener.Addr().(*net.TCPAddr).Port, Token: token}
	path := filepath.Join(dir, "endpoint.json")
	if err := writeRemoteEndpoint(path, endpoint); err != nil {
		listener.Close()
		unlock()
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	server := &remoteServer{ctx: ctx, cancel: cancel, listener: listener, unlock: unlock, path: path, token: token, quit: quit}
	go server.serve()
	return server, nil
}

func writeRemoteEndpoint(path string, endpoint remoteEndpoint) error {
	file, err := os.CreateTemp(filepath.Dir(path), "endpoint-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err := json.NewEncoder(file).Encode(endpoint); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func (s *remoteServer) ready(player remotePlayer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.player = player
	s.sleepTimer = &remoteSleep{player: player}
}

func (s *remoteServer) close() {
	s.closeOnce.Do(func() {
		s.cancel()
		s.listener.Close()
		s.mu.Lock()
		if s.sleepTimer != nil {
			s.sleepTimer.close()
		}
		s.mu.Unlock()
		os.Remove(s.path)
		s.unlock()
	})
}

type remoteSleep struct {
	mu     sync.Mutex
	player remotePlayer
	timer  *time.Timer
	until  time.Time
	closed bool
}

func (s *remoteSleep) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.timer != nil {
		s.timer.Stop()
	}
}

func (s *remoteSleep) command(arg string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return "off\n"
	}
	if arg == "status" {
		if remaining := time.Until(s.until); remaining > 0 {
			return fmt.Sprintf("%s\n", max(time.Second, remaining.Round(time.Second)))
		}
		return "off\n"
	}
	var delay time.Duration
	if arg != "off" {
		var err error
		delay, err = time.ParseDuration(arg)
		if err != nil || delay <= 0 {
			return "invalid duration\n"
		}
	}
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
		s.until = time.Time{}
	}
	if arg == "off" {
		return "off\n"
	}
	deadline := time.Now().Add(delay)
	s.until = deadline
	s.timer = time.AfterFunc(delay, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.closed && s.until == deadline {
			s.until = time.Time{}
			s.timer = nil
			_ = s.player.SetPlaying(false)
		}
	})
	return fmt.Sprintf("%s\n", delay)
}

func (s *remoteServer) serve() {
	workers := make(chan struct{}, 16)
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		select {
		case workers <- struct{}{}:
			go func() {
				defer func() { <-workers }()
				s.serveConn(conn)
			}()
		default:
			conn.Close()
		}
	}
}

func (s *remoteServer) serveConn(conn net.Conn) {
	defer conn.Close()
	stopClose := context.AfterFunc(s.ctx, func() { conn.Close() })
	defer stopClose()
	_ = conn.SetDeadline(time.Now().Add(remoteTimeout))
	var req remoteRequest
	if err := json.NewDecoder(io.LimitReader(conn, 16<<10)).Decode(&req); err != nil ||
		subtle.ConstantTimeCompare([]byte(req.Token), []byte(s.token)) != 1 {
		return
	}
	encoder := json.NewEncoder(conn)
	if err := validateRemoteArgs(req.Args); err != nil {
		_ = encoder.Encode(remoteResponse{Error: err.Error()})
		return
	}
	if req.Args[0] == "stop" {
		_ = encoder.Encode(remoteResponse{})
		select {
		case s.quit <- struct{}{}:
		default:
		}
		return
	}
	s.mu.Lock()
	player, sleepTimer := s.player, s.sleepTimer
	s.mu.Unlock()
	if player == nil {
		_ = encoder.Encode(remoteResponse{Error: "the player is still starting"})
		return
	}
	if req.Args[0] == "sleep" {
		_ = encoder.Encode(remoteResponse{Output: sleepTimer.command(req.Args[1])})
		return
	}
	out, err := dispatchRemote(s.ctx, player, req.Args)
	if err != nil {
		_ = encoder.Encode(remoteResponse{Error: err.Error()})
		return
	}
	_ = encoder.Encode(remoteResponse{Output: out})
}

func callRemote(args []string) (remoteResponse, error) {
	dir, err := remoteDir()
	if err != nil {
		return remoteResponse{}, err
	}
	if err := checkRemoteDir(dir); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return remoteResponse{}, fmt.Errorf("no running player; start amtui or amtui daemon")
		}
		return remoteResponse{}, err
	}
	file, err := os.Open(filepath.Join(dir, "endpoint.json"))
	if errors.Is(err, os.ErrNotExist) {
		return remoteResponse{}, fmt.Errorf("no running player; start amtui or amtui daemon")
	}
	if err != nil {
		return remoteResponse{}, err
	}
	var endpoint remoteEndpoint
	err = json.NewDecoder(io.LimitReader(file, 4096)).Decode(&endpoint)
	file.Close()
	if err != nil || len(endpoint.Token) != 64 || endpoint.Port < 1 || endpoint.Port > 65535 {
		return remoteResponse{}, fmt.Errorf("invalid local player endpoint")
	}
	address := net.JoinHostPort(remoteAddress, strconv.Itoa(endpoint.Port))
	conn, err := net.DialTimeout("tcp4", address, 1500*time.Millisecond)
	if err != nil {
		return remoteResponse{}, fmt.Errorf("could not connect to the local player: %w", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(remoteTimeout))
	if err := json.NewEncoder(conn).Encode(remoteRequest{Token: endpoint.Token, Args: args}); err != nil {
		return remoteResponse{}, err
	}
	var resp remoteResponse
	err = json.NewDecoder(io.LimitReader(conn, 4<<20)).Decode(&resp)
	return resp, err
}

func renderRemoteNow(state engine.State, asJSON bool) (string, error) {
	now := remoteNow{
		Playing: state.Playing, PositionMS: state.Pos.Milliseconds(), DurationMS: state.Dur.Milliseconds(),
	}
	if state.Now.ID != "" {
		now.Track = &remoteTrack{ID: state.Now.ID, Title: state.Now.Title, Artist: state.Now.Artist, Album: state.Now.Album}
	}
	if asJSON {
		data, err := json.Marshal(now)
		return string(data) + "\n", err
	}
	if now.Track == nil {
		return "No current track\n", nil
	}
	if now.Track.Artist == "" {
		return remotePlain(now.Track.Title) + "\n", nil
	}
	return fmt.Sprintf("%s — %s\n", remotePlain(now.Track.Artist), remotePlain(now.Track.Title)), nil
}
