package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/k1y0miiii/applemusic-tui/engine"
)

func TestLogoutDropsOldLibraryAndLateMessages(t *testing.T) {
	t.Setenv("AMTUI_CONFIG_DIR", t.TempDir())
	old := &engine.Engine{}
	m := recentModel()
	m.eng = old
	m.sRes.Recent = m.recent
	m.sQuery = "private"
	m.lyFor = "old"
	m.acct = engine.Account{Name: "user"}
	n, _ := m.Update(signedOutMsg{eng: old})
	m = n.(model)
	m.eng = &engine.Engine{}
	for _, msg := range []tea.Msg{
		searchMsg{eng: old, res: engine.SearchResults{Recent: demoRecent(4)}},
		tileArtMsg{eng: old, id: "old"},
		stateMsg{eng: old, st: demoState()},
		accountMsg{eng: old, acct: engine.Account{Name: "old"}},
	} {
		n, _ = m.Update(msg)
		m = n.(model)
	}
	if m.sQuery != "" || len(m.recent) != 0 || len(m.sRes.Recent) != 0 || m.lyFor != "" || len(m.tileArt) > 0 || m.acct.Name != "" || m.st.Now.Title != "" {
		t.Fatal("old user data survived sign out")
	}
}

func TestQueueSnapshotRoundTrip(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AMTUI_CONFIG_DIR", dir)
	st := engine.State{Queue: []engine.Track{{ID: "a"}, {ID: "b"}, {ID: "a"}}, QueuePos: 2, Pos: 37 * time.Second}
	if err := saveQueue(st); err != nil {
		t.Fatal(err)
	}
	q, err := loadQueue()
	if err != nil || strings.Join(q.IDs, ",") != "a,b,a" || q.Index != 2 || q.Position != st.Pos {
		t.Fatalf("restored %#v %v", q, err)
	}
	if err := clearSavedQueue(); err != nil {
		t.Fatal(err)
	}
	if _, err := loadQueue(); err == nil {
		t.Fatal("signed out queue remained readable")
	}
	if err := os.WriteFile(filepath.Join(dir, "queue.json"), []byte(`{"IDs":["one"],"Index":9}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadQueue(); err == nil {
		t.Fatal("accepted out of range index")
	}
}

func TestSameTitleAndLoopHaveDistinctPlays(t *testing.T) {
	m := scrobbleModel(song)
	m.st.Now.ID = "one"
	if !run(&m, 3*time.Minute) {
		t.Fatal("no first play")
	}
	m.st.Now.ID = "two"
	if !run(&m, 3*time.Minute) {
		t.Fatal("different ID lost")
	}
	m.st.Pos = m.st.Dur - time.Second
	m.advanceScrobble(frame)
	m.st.Pos = 0
	if !run(&m, 3*time.Minute) {
		t.Fatal("repeat-one was lost")
	}
	m.beginAudioInitialization()
	n, _ := m.Update(infoMsg("scrobbled · Song"))
	if !n.(model).audioInitializing() {
		t.Fatal("notification ended playback initialization")
	}
}

func TestHistoryTotalsAndActivePlay(t *testing.T) {
	h, err := openHistory(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	m := model{history: h, st: engine.State{Now: song, Playing: true}, w: 70, h: 22}
	m.st.Now.Album = "Record"
	m.recordListening(30 * time.Second)
	m.st.Playing = false
	m.recordListening(time.Hour)
	m.st.Now.Title = "Second"
	m.st.Playing = true
	m.recordListening(5 * time.Second)
	for range 2 {
		m.statsText, err = h.report(m.listen)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(m.statsText, "2 plays · 35s") || !strings.Contains(m.statsText, "Record") {
			t.Fatal(m.statsText)
		}
		if lipgloss.Height(m.statsView()) > 22 || lipgloss.Width(m.statsView()) > 70 {
			t.Fatal("history overflows")
		}
	}
	m.flushListening()
	report, err := h.report(m.listen)
	if err != nil || !strings.Contains(report, "2 plays · 35s") {
		t.Fatal(report, err)
	}
}

func TestKeySwapsAndSleepTimer(t *testing.T) {
	m := model{phase: phaseReady, w: 80, h: 25, bindings: keyBindings(map[string]string{"keys.next": "p", "keys.lyrics": "x"})}
	if m.boundKey("p") != "n" || m.boundKey("n") != "p" || m.boundKey("x") != "L" || m.boundKey("L") != "" {
		t.Fatal(m.bindings)
	}
	m.sleepTimer = func(arg string) string { return arg }
	for _, want := range []string{"15m", "30m", "60m", "off"} {
		n, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("S")})
		m = n.(model)
		if m.note != "sleep · "+want {
			t.Fatal(m.note, want)
		}
	}
}

func TestReadyHasOneQuitListenerWithOrWithoutDesktopBus(t *testing.T) {
	dir := t.TempDir()
	for _, key := range []string{"XDG_CONFIG_HOME", "HOME", "APPDATA"} {
		t.Setenv(key, dir)
	}
	t.Setenv("AMTUI_DISCORD_CLIENT_ID", "")
	m := model{mprisQuit: make(chan struct{}, 1)}
	for attempt, want := range []int{4, 3} {
		next, cmd := m.Update(readyMsg{eng: &engine.Engine{}})
		m = next.(model)
		batch, ok := cmd().(tea.BatchMsg)
		m.endSession(false)
		m.mpris.Close()
		m.mpris = nil
		if !ok || len(batch) != want || !m.mprisListening {
			t.Fatalf("connection %d: %d commands, want %d with one listener", attempt, len(batch), want)
		}
	}
}

func TestQueueEditGuardAndFeedback(t *testing.T) {
	m := model{phase: phaseReady, w: 70, h: 22, eng: &engine.Engine{}, st: demoState()}
	m.selIdx = m.st.QueuePos
	n, cmd := m.editQueue("d")
	if cmd != nil || n.(model).note == "" {
		t.Fatal("must not remove the playing track")
	}
	m.st.Now.Title = strings.Repeat("X", 100)
	m.note = "sleep · 15m"
	if !strings.Contains(m.transportPanel(68), m.note) {
		t.Fatal("long track title hid the confirmation")
	}
}
