package main

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/k1y0miiii/applemusic-tui/engine"
	_ "github.com/ncruces/go-sqlite3/driver"
	_ "github.com/ncruces/go-sqlite3/embed"
)

type historyStore struct{ *sql.DB }
type statsMsg string
type listening struct {
	track       engine.Track
	index       int
	pos, played time.Duration
	started     time.Time
}

func openHistory(dir string) (*historyStore, error) {
	if dir == "" {
		return nil, errors.New("no config directory")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	name := filepath.Join(dir, "history.db")
	f, err := os.OpenFile(name, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite3", name)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS plays (
 id INTEGER PRIMARY KEY, started INTEGER NOT NULL, title TEXT NOT NULL,
 artist TEXT NOT NULL, album TEXT NOT NULL, played_ms INTEGER NOT NULL)`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &historyStore{db}, nil
}

func (m *model) recordListening(elapsed time.Duration) {
	if m.history == nil {
		return
	}
	l := &m.listen
	st := m.st
	if trackKey(st.Now) != trackKey(l.track) || nextPlay(st, l.pos, l.index) {
		m.flushListening()
	}
	if st.Now.Title == "" || !st.Playing || st.Initializing || m.badPolls > 0 {
		return
	}
	if l.started.IsZero() {
		l.started = time.Now()
		l.track = st.Now
	}
	l.pos, l.index = st.Pos, st.QueuePos
	l.played += elapsed
}

func (m *model) flushListening() {
	l := m.listen
	m.listen = listening{}
	if m.history == nil || l.played < time.Second {
		return
	}
	if _, err := m.history.Exec("INSERT INTO plays(started,title,artist,album,played_ms) VALUES(?,?,?,?,?)", l.started.Unix(), l.track.Title, l.track.Artist, l.track.Album, l.played.Milliseconds()); err != nil {
		m.note, m.noteAt = "history: "+err.Error(), m.t
	}
}

// Include the active play in the report without splitting it into two visits
// every time the history view opens.
func (h *historyStore) report(l listening) (string, error) {
	const plays = `WITH p AS (SELECT started,title,artist,album,played_ms FROM plays
 UNION ALL SELECT ?,?,?,?,? WHERE ?>=1000) `
	args := []any{l.started.Unix(), l.track.Title, l.track.Artist, l.track.Album, l.played.Milliseconds(), l.played.Milliseconds()}
	var count, ms int64
	if err := h.QueryRow(plays+"SELECT count(*), coalesce(sum(played_ms),0) FROM p", args...).Scan(&count, &ms); err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d plays · %s listened\n", count, (time.Duration(ms) * time.Millisecond).Truncate(time.Second))
	for _, part := range [][2]string{
		{"TOP ARTISTS", "SELECT artist,sum(played_ms) FROM p WHERE artist<>'' GROUP BY artist ORDER BY 2 DESC,1 LIMIT 3"},
		{"TOP ALBUMS", "SELECT album || ' · ' || artist,sum(played_ms) FROM p WHERE album<>'' GROUP BY album,artist ORDER BY 2 DESC,1 LIMIT 3"},
		{"RECENT", "SELECT title || ' · ' || artist,played_ms FROM p ORDER BY started DESC LIMIT 4"},
	} {
		b.WriteString("\n" + part[0] + "\n")
		rows, err := h.Query(plays+part[1], args...)
		if err != nil {
			return "", err
		}
		for rows.Next() {
			var label string
			if err := rows.Scan(&label, &ms); err != nil {
				rows.Close()
				return "", err
			}
			fmt.Fprintf(&b, "%9s   %s\n", (time.Duration(ms) * time.Millisecond).Truncate(time.Second), strings.Join(strings.Fields(label), " "))
		}
		if err := rows.Err(); err != nil {
			return "", err
		}
		rows.Close()
	}
	return strings.TrimSpace(b.String()), nil
}
func (m model) openStats() (tea.Model, tea.Cmd) {
	m.statsOpen = true
	h, l := m.history, m.listen
	if h == nil {
		m.statsText = "History is off. Set history.enabled = true in config.toml."
		return m, nil
	}
	m.statsText = "Loading…"
	return m, func() tea.Msg {
		text, err := h.report(l)
		if err != nil {
			return statsMsg(err.Error())
		}
		return statsMsg(text)
	}
}
func (m model) statsView() string {
	width := min(72, m.w-6)
	lines := strings.Split(m.statsText, "\n")
	for i, line := range lines {
		lines[i] = pad(line, width)
	}
	frame := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(accent).Padding(0, 1)
	body := "LISTENING HISTORY   ·   any key closes\n\n" + strings.Join(lines, "\n")
	return lipgloss.Place(m.w, m.h, lipgloss.Center, lipgloss.Center, frame.Render(body))
}
