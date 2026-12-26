package main

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/k1y0miiii/applemusic-tui/engine"
)

func restrictedQueue() model {
	return model{phase: phaseReady, eng: &engine.Engine{}, st: engine.State{
		Authed: true, ProfileFilter: new(true),
		Queue: []engine.Track{
			{ID: "start", Title: "First", Duration: time.Minute},
			{ID: "x", Title: "Explicit", Explicit: true, Duration: time.Minute},
			{ID: "y", Title: "Blocked", Restricted: true, Duration: time.Minute},
			{ID: "last", Title: "Last", Duration: time.Minute},
		},
	}}
}

func TestRestrictedSelectionAndQueueTime(t *testing.T) {
	m := restrictedQueue()
	if strings.Count(m.queuePanel(45, 6), "🚫") != 2 || !strings.Contains(m.queueTitle(), "2:00") {
		t.Fatalf("markers or remaining time wrong: %s\n%s", m.queueTitle(), m.queuePanel(45, 6))
	}
	m.selIdx = 1
	for _, key := range []tea.KeyMsg{{Type: tea.KeyEnter}, {Type: tea.KeyRunes, Runes: []rune("n")}} {
		next, cmd := m.updateKeys(key)
		if got := next.(model); cmd == nil || got.selIdx != 3 || got.loading != "Last" {
			t.Fatalf("wrong selection on %s: %d %q", key.String(), got.selIdx, got.loading)
		}
	}
	m.st.QueuePos = 3
	next, cmd := m.stepQueue(-1)
	if cmd == nil || next.(model).selIdx != 0 {
		t.Fatal("previous did not skip blocked entries")
	}
	m.st.ProfileFilter = new(false)
	if m.blocked(m.st.Queue[1]) || !m.blocked(m.st.Queue[2]) {
		t.Fatal("explicit is playable when allowed")
	}
	if m.blocked(engine.Track{Kind: "album", Explicit: true, Restricted: true}) {
		t.Fatal("mixed album must remain accessible")
	}
}

func TestRestrictionSkipsOnlyOnceAndNeverWraps(t *testing.T) {
	m := restrictedQueue()
	m.st.QueuePos = 1
	if m.handleRestrictions(false) != nil {
		t.Fatal("idle poll started playback")
	}
	if m.handleRestrictions(true) == nil {
		t.Fatal("blocked track did not advance")
	}
	m.st.Err = engine.ContentRestricted
	if m.handleRestrictions(false) != nil {
		t.Fatal("repeat poll scheduled duplicate skip")
	}
	m.st.QueuePos = 3
	m.st.Repeat = 1
	if m.handleRestrictions(false) != nil || !m.blocked(m.st.Queue[3]) {
		t.Fatal("rejected last track must be marked without wrapping")
	}
	m.st.Queue[0].Restricted = true
	if i := m.playableIndex(0, 1); i != -1 {
		t.Fatalf("all blocked, got %d", i)
	}
}

func TestRejectedSongDoesNotDisplacePreviousQueue(t *testing.T) {
	m := restrictedQueue()
	next, _ := m.playSelection(engine.Track{Kind: "song", ID: "single", Title: "Single"})
	m = next.(model)
	m.st.Err = engine.ContentRestricted
	if m.handleRestrictions(false) != nil || m.blocked(m.st.Queue[0]) {
		t.Fatal("rejection affected old queue")
	}
	tr := engine.Track{ID: "i.123", CatalogID: "single", Kind: "song", Title: "Single"}
	if !strings.HasPrefix(m.markedTitle(tr), "🚫") {
		t.Fatal("missing catalog/library alias marker")
	}
	if _, cmd := m.playSearch(tr); cmd != nil {
		t.Fatal("blocked single replaced queue")
	}
	m.clearRestrictions()
	if m.blocked(tr) {
		t.Fatal("cached restriction survived reload")
	}
}

func TestFilterChangeDoesNotKeepPreviouslyRestrictedExplicitSongs(t *testing.T) {
	m := restrictedQueue()
	m.w, m.h = 70, 22
	m.st.QueueFilter = new(true)
	m.rememberBlocked("x")
	st := m.st
	st.ProfileFilter = new(false)
	next, _ := m.Update(stateMsg{st: st})
	got := next.(model)
	if got.blocked(got.st.Queue[1]) || !strings.Contains(got.accountView(), "profile off · queue on") {
		t.Fatal("live profile and older queue should be distinguished")
	}
}
