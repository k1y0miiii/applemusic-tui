package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/k1y0miiii/applemusic-tui/engine"
	"github.com/k1y0miiii/applemusic-tui/lyrics"
)

type savedQueue struct {
	IDs      []string
	Index    int
	Position time.Duration
}

func (q savedQueue) valid() bool {
	if q.Index < 0 || q.Index >= len(q.IDs) || q.Position < 0 {
		return false
	}
	for _, id := range q.IDs {
		if id == "" {
			return false
		}
	}
	return true
}

func saveQueue(st engine.State) error {
	if len(st.Queue) == 0 {
		return nil
	}
	q := savedQueue{Index: st.QueuePos, Position: st.Pos}
	for _, track := range st.Queue {
		q.IDs = append(q.IDs, track.ID)
	}
	if !q.valid() {
		return errors.New("queue contains unavailable tracks")
	}
	return writeQueue(q)
}

func clearSavedQueue() error {
	// Invalidate a previous opt-in snapshot even if saving is now disabled.
	if _, err := os.Stat(filepath.Join(configDir(), "queue.json")); os.IsNotExist(err) {
		return nil
	}
	return writeQueue(savedQueue{})
}

func writeQueue(q savedQueue) error {
	dir := configDir()
	if dir == "" {
		return errors.New("no config directory")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "queue-*.tmp")
	if err != nil {
		return err
	}
	err = json.NewEncoder(f).Encode(q)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, "queue.json"))
}

func loadQueue() (savedQueue, error) {
	var q savedQueue
	if configDir() == "" {
		return q, errors.New("no config directory")
	}
	data, err := os.ReadFile(filepath.Join(configDir(), "queue.json"))
	if errors.Is(err, os.ErrNotExist) {
		return q, errors.New("no saved queue")
	}
	if err != nil {
		return q, err
	}
	if json.Unmarshal(data, &q) != nil || !q.valid() {
		return q, errors.New("no usable saved queue")
	}
	return q, nil
}

func (m model) restoreSession() (tea.Model, tea.Cmd) {
	if !m.resume {
		m.note, m.noteAt = "enable playback.save_queue in config.toml", m.t
		return m, nil
	}
	if m.audioInitializing() || m.eng == nil {
		return m, nil
	}
	q, err := loadQueue()
	if err != nil {
		m.note, m.noteAt = err.Error(), m.t
		return m, nil
	}
	m.loading, m.loadSnap, m.loadStart, m.loadHideQueue = "saved queue", snap(m.st), m.t, true
	m.beginAudioInitialization()
	eng := m.eng
	return m, doCmd(func() error { return eng.RestoreQueue(q.IDs, q.Index, q.Position) })
}

type queueEdited struct {
	eng   *engine.Engine
	index int
	err   error
}

func (m model) editQueue(key string) (tea.Model, tea.Cmd) {
	i, eng := m.selIdx, m.eng
	if m.focus != focusQueue || m.audioInitializing() || m.editing || i < 0 || i >= len(m.st.Queue) || eng == nil {
		return m, nil
	}
	if key == "d" && i == m.st.QueuePos {
		m.note, m.noteAt = "select a track other than the one playing", m.t
		return m, nil
	}
	target := i
	switch key {
	case "J":
		target++
	case "K":
		target--
	}
	if target < 0 || target >= len(m.st.Queue) {
		return m, nil
	}
	m.editing = true
	return m, func() tea.Msg {
		var err error
		if key == "d" {
			err = eng.RemoveQueue(i)
		} else {
			err = eng.MoveQueue(i, target)
		}
		return queueEdited{eng, target, err}
	}
}

// Release all account-specific in-memory data together. Late replies carry
// the old engine pointer and are discarded by Update.
func (m *model) endSession(quitting bool) {
	if m.remoteClose != nil {
		m.remoteClose()
		m.remoteClose = nil
		m.sleepTimer = nil
		m.sleepIndex = 0
	}
	m.flushListening()
	if quitting && m.resume && m.st.Authed {
		if err := saveQueue(m.st); err != nil {
			fmt.Fprintln(os.Stderr, "amtui: save queue:", err)
		}
	}
	m.recent, m.tileArt, m.recentSel = nil, nil, 0
	m.acct, m.acctOpen, m.acctBusy, m.acctLoading = engine.Account{}, false, false, false
	m.sRequest++
	m.sRes, m.sQuery, m.sBusy, m.searchOpen = engine.SearchResults{}, "", false, false
	m.sDetails, m.sSel, m.sTab, m.sOffset = nil, 0, 0, 0
	m.focus, m.selIdx, m.editing = focusQueue, 0, false
	m.art, m.artFor, m.artCache = nil, "", newArtCache(8)
	m.ly, m.lyFor, m.lyBusy, m.lyScroll = lyrics.Lyrics{}, "", false, lyricsScroll{}
	m.loading, m.note, m.statsOpen, m.statsText = "", "", false, ""
	m.scrKey, m.scrDone, m.scrPlayed = "", false, 0
	m.wv.reset()
	m.resetAudioInitialization()
}

// Both a keyboard quit and a signal delivered directly to Bubble Tea close
// the same resources. p.Run can return a model already shut down by Update.
func (m *model) shutdown() {
	if m.stopped {
		return
	}
	m.stopped = true
	m.endSession(true)
	m.closeVisualizerAsync()
	m.mpris.Close()
	if m.eng != nil {
		m.eng.Close()
	}
}
