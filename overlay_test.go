package main

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/k1y0miiii/applemusic-tui/engine"
)

func TestSearchTabSwitchesCategory(t *testing.T) {
	for _, input := range []bool{true, false} {
		m := model{phase: phaseReady, searchOpen: true, sInput: input, sQuery: "daft punk"}
		next, _ := m.updateSearch(tea.KeyMsg{Type: tea.KeyTab})
		if got := next.(model).sTab; got != 1 {
			t.Errorf("sInput=%v: tab should switch category, got sTab=%d", input, got)
		}
	}
}

func TestSearchScrollRequestsNextPage(t *testing.T) {
	m := model{phase: phaseReady, searchOpen: true, w: 105, h: 26, sTab: 2}
	for i := 1; i <= 105; i++ {
		m.sRes.Albums = append(m.sRes.Albums, engine.Track{Title: fmt.Sprintf("Album %03d", i)})
	}
	m.sRes.Next = map[string]string{"album": "/v1/me/library/albums?offset=105"}
	next, cmd := m.updateSearch(tea.KeyMsg{Type: tea.KeyEnd})
	m = next.(model)
	if m.sSel != 104 || m.sOffset != 93 || cmd == nil || !m.sBusy {
		t.Fatalf("selection = %d, offset = %d, loading = %v", m.sSel, m.sOffset, m.sBusy)
	}
	if view := m.searchView(); !strings.Contains(view, "Album 105") || strings.Contains(view, "Album 001") {
		t.Fatalf("viewport did not scroll to the selection:\n%s", view)
	}
	m = m.applySearchPage(searchMsg{
		pageKind: "album",
		res:      engine.SearchResults{Albums: []engine.Track{{Title: "Album 106"}}},
	})
	next, _ = m.updateSearch(tea.KeyMsg{Type: tea.KeyDown})
	m = next.(model)
	if m.sSel != 105 || m.sBusy || !strings.Contains(m.searchView(), "Album 106") {
		t.Fatal("appended page was not reachable")
	}
}

func TestArtistAlbumDetailRestoresParentViewport(t *testing.T) {
	artist := engine.Track{Kind: "artist", ID: "2", Title: "An Artist"}
	album := engine.Track{Kind: "album", ID: "3", Title: "An Album"}
	m := model{phase: phaseReady, searchOpen: true, w: 95, h: 27, sTab: 4, sSel: 12, sOffset: 3}
	m = m.applySearchPage(searchMsg{pageKind: "album", detail: &artist, res: engine.SearchResults{Albums: []engine.Track{album}}})
	if len(m.curList()) != 1 || m.curList()[0].ID != album.ID {
		t.Fatal("artist detail did not open")
	}
	m = m.applySearchPage(searchMsg{pageKind: "song", detail: &album, res: engine.SearchResults{Songs: []engine.Track{{Title: "A Song"}}}})
	if !strings.Contains(m.searchView(), "A Song") {
		t.Fatal("track preview is missing")
	}
	for range 2 {
		next, _ := m.updateSearch(tea.KeyMsg{Type: tea.KeyEsc})
		m = next.(model)
	}
	if !m.searchOpen || len(m.sDetails) != 0 || m.sSel != 12 || m.sOffset != 3 {
		t.Fatal("back did not restore the artist search viewport")
	}
}

func TestPendingLibraryLoadDoesNotBlockCatalogSearch(t *testing.T) {
	m := model{phase: phaseReady, searchOpen: true, sInput: true, sBusy: true, sRequest: 3, sQuery: "daft punk"}
	next, cmd := m.updateSearch(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(model)
	if cmd == nil || m.sRequest != 4 || !m.sBusy {
		t.Fatal("catalog search did not supersede the pending library view")
	}
}
