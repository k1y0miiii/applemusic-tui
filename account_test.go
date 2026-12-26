package main

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/k1y0miiii/applemusic-tui/engine"
)

func TestAccountOverlayOnlyEnterSignsOut(t *testing.T) {
	// A stray key must not sign the user out — this overlay has an action in it,
	// unlike the help one where any key just closes.
	for _, key := range []tea.KeyMsg{
		{Type: tea.KeyRunes, Runes: []rune("a")},
		{Type: tea.KeyEsc},
		{Type: tea.KeySpace},
	} {
		m := model{phase: phaseReady, acctOpen: true}
		next, cmd := m.updateAccount(key)
		got := next.(model)
		if got.acctOpen {
			t.Fatalf("%v left the overlay open", key)
		}
		if cmd != nil {
			t.Fatalf("%v fired a command, want none", key)
		}
		if got.acctBusy {
			t.Fatalf("%v started a sign-out", key)
		}
	}
}

func TestAccountOverlayEnterNeedsAnEngine(t *testing.T) {
	m := model{phase: phaseReady, acctOpen: true} // eng is nil mid-reconnect
	next, cmd := m.updateAccount(tea.KeyMsg{Type: tea.KeyEnter})
	got := next.(model)
	if cmd != nil || got.acctBusy {
		t.Fatal("sign out ran without an engine")
	}
	if got.acctOpen {
		t.Fatal("overlay should close rather than hang on a dead engine")
	}
}

func TestSignedOutReconnects(t *testing.T) {
	m := model{phase: phaseReady, acctOpen: true, acctBusy: true, statusCh: make(chan string, 1)}
	next, cmd := m.Update(signedOutMsg{})
	got := next.(model)
	if got.phase != phaseBoot {
		t.Fatalf("phase = %v after signing out, want phaseBoot", got.phase)
	}
	if cmd == nil {
		t.Fatal("signing out did not start a reconnect")
	}
	if got.acctOpen || got.acctBusy {
		t.Fatal("overlay still open after signing out")
	}
}

func TestSignOutFailureKeepsThePlayer(t *testing.T) {
	m := model{phase: phaseReady, acctBusy: true, statusCh: make(chan string, 1)}
	next, _ := m.Update(signedOutMsg{err: errors.New("unauthorize wedged")})
	got := next.(model)
	if got.phase != phaseReady {
		t.Fatalf("phase = %v, want phaseReady — a failed sign-out must not kill the session", got.phase)
	}
	if !strings.Contains(got.note, "unauthorize wedged") {
		t.Fatalf("note = %q, want the failure reason", got.note)
	}
}

func TestAccountLinesFallBackWithoutAProfile(t *testing.T) {
	// A subscriber who never made an Apple Music profile has no name; the
	// overlay must say something true rather than render an empty line.
	m := model{acct: engine.Account{Storefront: "United States", Country: "us"}}
	lines := m.accountLines()
	if lines[0] != "signed in" {
		t.Fatalf("who = %q, want %q", lines[0], "signed in")
	}
	if lines[1] != "United States (us)" {
		t.Fatalf("where = %q, want %q", lines[1], "United States (us)")
	}

	m.acct = engine.Account{Name: "k1y0mi", Handle: "k1y0mi", Storefront: "United States", Country: "us"}
	if lines = m.accountLines(); lines[0] != "k1y0mi · @k1y0mi" {
		t.Fatalf("who = %q, want the name and handle", lines[0])
	}
}

func TestLibraryErrorKeepsWhateverArrived(t *testing.T) {
	// Apple grants CloudLibrary and ListeningHistory separately, so a refusal
	// can come back next to real results; dropping them with the note would
	// blank a grid the account is still allowed to see.
	m := model{phase: phaseReady, w: 100, h: 40}
	next, _ := m.Update(searchMsg{
		res:       engine.SearchResults{Recent: []engine.Track{{ID: "1", Title: "Track"}}},
		err:       errors.New("does not have access to privilege: ListeningHistory"),
		keepInput: true,
	})
	got := next.(model)
	if len(got.recent) != 1 {
		t.Fatalf("recent = %d entries, want 1 — results were dropped with the error", len(got.recent))
	}
	if !strings.Contains(got.note, "ListeningHistory") {
		t.Fatalf("note = %q, want Apple's reason", got.note)
	}
}

func TestAccountBrowserShortcut(t *testing.T) {
	for _, key := range []string{"B", "x"} {
		m := model{phase: phaseReady, acctOpen: true, eng: &engine.Engine{}, bindings: keyBindings(map[string]string{"keys.browser": key})}
		next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
		if got := next.(model); got.acctOpen || got.acctBusy || cmd == nil {
			t.Fatalf("%s didn't route to browser", key)
		}
	}
}

func TestAccountRestrictionHintsAndRefresh(t *testing.T) {
	m := model{phase: phaseReady, acctOpen: true, w: 80, h: 20, bindings: keyBindings(map[string]string{"keys.browser": "x"})}
	m.st.WebSettings = true
	m.st.ProfileFilter, m.st.QueueFilter = new(false), new(false)
	m.acct.ExplicitRestricted = new(true)
	view := m.accountView()
	for _, want := range []string{"profile off · queue off", "Explicit on web account · restricted", "x browser · Content Restrictions On → Explicit"} {
		if !strings.Contains(view, want) {
			t.Fatalf("missing %q in %s", want, view)
		}
	}
	if m.blocked(engine.Track{Kind: "song", Explicit: true}) {
		t.Fatal("diagnosis prevented a playback attempt")
	}
	m.acctLoading = true
	if strings.Contains(m.accountView(), "· restricted") {
		t.Fatal("displayed stale status during refresh")
	}
	next, _ := m.Update(accountMsg{err: errors.New("timeout")})
	m = next.(model)
	if !strings.Contains(m.accountView(), "Explicit on web account · unknown") {
		t.Fatal("failed refresh kept stale status")
	}
	next, _ = m.Update(accountMsg{acct: engine.Account{ExplicitRestricted: new(false)}})
	m = next.(model)
	if !strings.Contains(m.accountView(), "no restriction listed") || strings.Contains(m.filterHint(), "→ Explicit") {
		t.Fatal("unexpected warning after settings change")
	}
}
