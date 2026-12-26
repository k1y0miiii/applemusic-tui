package main

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/k1y0miiii/applemusic-tui/engine"
)

func (m *model) clearRestrictions() {
	m.blockedIDs, m.requestedSong, m.lastSkip = nil, "", ""
}

func (m model) blocked(t engine.Track) bool {
	// Albums and playlists can contain both explicit and clean tracks.
	if t.Kind != "" && t.Kind != "song" {
		return false
	}
	return t.Unavailable || t.Restricted || (t.Explicit && !m.st.WebSettings && m.st.RestrictExplicit()) ||
		m.blockedIDs[t.ID] || m.blockedIDs[t.CatalogID]
}

func (m model) markedTitle(t engine.Track) string {
	if t.Unavailable {
		return "⚠ " + t.Title
	}
	if m.blocked(t) {
		return "🚫 " + t.Title
	}
	return t.Title
}

func (m model) restrictedNote() (tea.Model, tea.Cmd) {
	m.note, m.noteAt = "🚫 Restricted by Apple Music · "+m.shortcut("B")+" browser", m.t
	return m, nil
}

// Keep the real MusicKit indices, including for duplicate songs and edits.
// A run of blocked songs ends at the boundary, even in repeat mode.
func (m model) playableIndex(i, step int) int {
	for ; i >= 0 && i < len(m.st.Queue); i += step {
		if !m.blocked(m.st.Queue[i]) {
			return i
		}
	}
	return -1
}

func (m model) playQueueIndex(start, step int) (tea.Model, tea.Cmd) {
	i := m.playableIndex(start, step)
	if i < 0 {
		m.note, m.noteAt = "No playable tracks in this direction", m.t
		return m, nil
	}
	if i != start {
		m.note, m.noteAt = "Skipped unplayable tracks", m.t
	}
	m.selIdx, m.loading = i, m.st.Queue[i].Title
	m.loadSnap, m.loadStart, m.loadHideQueue = snap(m.st), m.t, false
	eng := m.eng
	return m, doCmd(func() error { return eng.JumpTo(i) })
}

func (m model) stepQueue(step int) (tea.Model, tea.Cmd) {
	i := m.st.QueuePos + step
	if i >= 0 && i < len(m.st.Queue) && m.blocked(m.st.Queue[i]) {
		return m.playQueueIndex(i, step)
	}
	if step < 0 {
		return m, doCmd(m.eng.Prev)
	}
	return m, doCmd(m.eng.Next)
}

func unavailableError(message string) bool {
	return strings.Contains(message, "mk-160") || strings.Contains(message, "CONTENT_UNAVAILABLE")
}

// A rejected single-song request may leave the old queue untouched or empty.
// Never blame the old track or start another song from that queue.
func (m *model) handleRestrictions(wasPlaying bool) tea.Cmd {
	st := m.st
	i := st.QueuePos
	rejected := st.Err == engine.ContentRestricted
	if rejected && m.requestedSong != "" {
		m.rememberBlocked(m.requestedSong)
	}
	if i < 0 || i >= len(st.Queue) {
		m.lastSkip = ""
		return nil
	}
	current := st.Queue[i]
	if st.Playing {
		m.lastSkip = ""
		delete(m.blockedIDs, current.ID)
		delete(m.blockedIDs, current.CatalogID)
		return nil
	}
	if m.initPending && snap(st) == m.loadSnap && m.requestedSong != current.ID {
		return nil
	}
	if m.requestedSong != "" && m.requestedSong != current.ID && m.requestedSong != current.CatalogID {
		return nil
	}
	if rejected {
		m.rememberBlocked(current.ID, current.CatalogID)
	}
	// A failed asset load can be transient. Only skip a direct play failure
	// when MusicKit confirms this particular item is unavailable. Never
	// remember it as a profile restriction or blame an old queue on setQueue.
	failedPlay := current.Unavailable && strings.HasPrefix(st.Err, "play: ") && unavailableError(st.Err)
	if !m.blocked(current) || (st.Err != "" && !rejected && !failedPlay) {
		m.lastSkip = ""
		return nil
	}
	if !rejected && !failedPlay && !wasPlaying && !m.initPending && !st.Initializing {
		return nil // Never start music from an idle snapshot.
	}
	key := snap(st) + "|" + current.ID
	if key == m.lastSkip || m.eng == nil {
		return nil
	}
	m.lastSkip = key
	target := m.playableIndex(i+1, 1)
	if target < 0 {
		if st.Err == "" {
			m.st.Err = "No playable tracks left"
		}
		return nil
	}
	eng, next := m.eng, st.Queue[target]
	return doCmd(func() error { return eng.SkipRestricted(i, current.ID, target, next.ID) })
}

func (m *model) rememberBlocked(ids ...string) {
	if m.blockedIDs == nil {
		m.blockedIDs = make(map[string]bool)
	}
	for _, id := range ids {
		if id != "" {
			m.blockedIDs[id] = true
		}
	}
}
