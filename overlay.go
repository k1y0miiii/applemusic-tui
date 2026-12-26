package main

import (
	"maps"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/k1y0miiii/applemusic-tui/engine"
)

var tabNames = [...]string{"RECENT", "SONGS", "ALBUMS", "PLAYLISTS", "ARTISTS"}
var tabKinds = [...]string{"recent", "song", "album", "playlist", "artist"}

type searchDetailView struct {
	item        engine.Track
	page        engine.TrackPage
	sel, offset int // parent viewport restored on Back
}

type searchActionMsg struct {
	eng  *engine.Engine
	text string
}

func searchList(res *engine.SearchResults, kind string) *[]engine.Track {
	switch kind {
	case "song":
		return &res.Songs
	case "album":
		return &res.Albums
	case "playlist":
		return &res.Playlists
	case "artist":
		return &res.Artists
	default:
		return &res.Recent
	}
}

func detailKind(tr engine.Track) string {
	if tr.Kind == "artist" {
		return "album"
	}
	return "song"
}

func (m model) curList() []engine.Track {
	if n := len(m.sDetails); n > 0 {
		return m.sDetails[n-1].page.Items
	}
	return *searchList(&m.sRes, tabKinds[m.sTab])
}

func (m model) continuation() (kind, next string) {
	if n := len(m.sDetails); n > 0 {
		detail := m.sDetails[n-1]
		return detailKind(detail.item), detail.page.Next
	}
	kind = tabKinds[m.sTab]
	return kind, m.sRes.Next[kind]
}

func (m model) searchCmd() tea.Cmd {
	eng, term, seq := m.eng, strings.TrimSpace(m.sQuery), m.sRequest
	return func() tea.Msg {
		res, err := eng.Search(term)
		return searchMsg{eng: eng, seq: seq, res: res, err: err}
	}
}

func (m model) libraryCmd() tea.Cmd {
	eng, seq := m.eng, m.sRequest
	return func() tea.Msg {
		res, err := eng.Library()
		return searchMsg{eng: eng, seq: seq, res: res, err: err, keepInput: true}
	}
}

func (m model) pageCmd(kind, next string, detail *engine.Track) tea.Cmd {
	eng, seq := m.eng, m.sRequest
	return func() tea.Msg {
		var page engine.TrackPage
		var err error
		if detail != nil {
			page, err = eng.Details(*detail)
		} else {
			page, err = eng.More(kind, next)
		}
		var res engine.SearchResults
		*searchList(&res, kind) = page.Items
		res.Next = map[string]string{kind: page.Next}
		return searchMsg{eng: eng, seq: seq, pageKind: kind, detail: detail, res: res, err: err}
	}
}

func (m model) applySearchPage(msg searchMsg) model {
	m.sBusy = false
	if msg.err != nil {
		m.note, m.noteAt = msg.err.Error(), m.t
		return m
	}
	kind := msg.pageKind
	page := engine.TrackPage{Items: *searchList(&msg.res, kind), Next: msg.res.Next[kind]}
	switch {
	case msg.detail != nil:
		m.sDetails = append(slices.Clone(m.sDetails), searchDetailView{
			item: *msg.detail, page: page, sel: m.sSel, offset: m.sOffset,
		})
		m.sSel, m.sOffset, m.sInput = 0, 0, false
	case len(m.sDetails) > 0:
		m.sDetails = slices.Clone(m.sDetails)
		d := &m.sDetails[len(m.sDetails)-1]
		d.page.Items = append(slices.Clone(d.page.Items), page.Items...)
		d.page.Next = page.Next
	default:
		list := searchList(&m.sRes, kind)
		*list = append(slices.Clone(*list), page.Items...)
		m.sRes.Next = maps.Clone(m.sRes.Next)
		if m.sRes.Next == nil {
			m.sRes.Next = make(map[string]string)
		}
		m.sRes.Next[kind] = page.Next
	}
	return m
}

func (m model) searchRows() int { return max(1, min(12, m.h-12)) }

func (m model) searchStart(list []engine.Track) int {
	rows := m.searchRows()
	start := min(m.sOffset, m.sSel)
	start = max(start, m.sSel-rows+1)
	return min(start, max(0, len(list)-rows))
}

func (m model) moveSearchSelection(to int) (tea.Model, tea.Cmd) {
	list := m.curList()
	m.sInput = false
	m.sSel = min(max(0, to), max(0, len(list)-1))
	m.sOffset = m.searchStart(list)
	if kind, next := m.continuation(); !m.sBusy && next != "" && m.sSel >= len(list)-3 {
		m.sRequest++
		m.sBusy = true
		return m, m.pageCmd(kind, next, nil)
	}
	return m, nil
}

func (m model) updateSearchMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		return m.moveSearchSelection(m.sSel - 3)
	case tea.MouseButtonWheelDown:
		return m.moveSearchSelection(m.sSel + 3)
	}
	return m, nil
}

func (m model) playSearch(tr engine.Track) (tea.Model, tea.Cmd) {
	if m.blocked(tr) {
		return m.restrictedNote()
	}
	if m.audioInitializing() {
		m.note, m.noteAt = audioInitializingText, m.t
		return m, nil
	}
	m.searchOpen, m.sBusy = false, false
	m.sDetails, m.sOffset = nil, 0
	m.sRequest++
	return m.playSelection(tr)
}

func (m model) playSelection(tr engine.Track) (tea.Model, tea.Cmd) {
	if m.blocked(tr) {
		return m.restrictedNote()
	}
	eng := m.eng
	m.loading, m.loadSnap, m.loadStart = tr.Title, snap(m.st), m.t
	m.loadHideQueue = true
	m.beginAudioInitialization()
	if tr.Kind == "song" {
		m.requestedSong = tr.ID
	}
	return m, doCmd(func() error { return eng.Play(tr.Kind, tr.ID) })
}

func (m model) updateSearch(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	eng, list := m.eng, m.curList()
	key := msg.String()
	if m.sInput && (msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace) && key != "/" {
		m.sQuery += key
		return m, nil
	}
	switch key {
	case "esc", "ctrl+c", "left":
		if n := len(m.sDetails); n > 0 && key != "ctrl+c" {
			detail := m.sDetails[n-1]
			m.sDetails = m.sDetails[:n-1]
			m.sSel, m.sOffset = detail.sel, detail.offset
		} else if key != "left" {
			m.searchOpen = false
			m.sDetails, m.sOffset = nil, 0
		} else {
			return m, nil
		}
		m.sRequest++
		m.sBusy = false
	case "enter", "right":
		if m.sInput {
			if key == "right" {
				return m.moveSearchSelection(m.sSel)
			}
			if strings.TrimSpace(m.sQuery) != "" {
				m.sRequest++
				m.sBusy = true
				return m, m.searchCmd()
			}
			if !m.sBusy {
				m.sRequest++
				m.sBusy = true
				return m, m.libraryCmd()
			}
			return m, nil
		}
		if m.sSel < len(list) {
			tr := list[m.sSel]
			if tr.Kind == "song" {
				if key == "enter" {
					return m.playSearch(tr)
				}
				return m, nil
			}
			m.sRequest++
			m.sBusy = true
			return m, m.pageCmd(detailKind(tr), "", &tr)
		}
	case "tab", "shift+tab":
		step := 1
		if key == "shift+tab" {
			step = len(tabNames) - 1
		}
		if len(m.sDetails) > 0 {
			m.sDetails = nil
			m.sRequest++
			m.sBusy = false
		}
		m.sTab, m.sSel, m.sOffset = (m.sTab+step)%len(tabNames), 0, 0
	case "/", "backspace":
		if len(m.sDetails) > 0 {
			m.sDetails = nil
			m.sRequest++
			m.sBusy = false
			m.sSel, m.sOffset = 0, 0
		}
		m.sInput = true
		if key == "backspace" && len(m.sQuery) > 0 {
			r := []rune(m.sQuery)
			m.sQuery = string(r[:len(r)-1])
		}
	case "up", "k":
		if m.sInput {
			return m.moveSearchSelection(m.sSel)
		}
		return m.moveSearchSelection(m.sSel - 1)
	case "down", "j":
		if m.sInput {
			return m.moveSearchSelection(0)
		}
		return m.moveSearchSelection(m.sSel + 1)
	case "pgup":
		return m.moveSearchSelection(m.sSel - m.searchRows())
	case "pgdown":
		return m.moveSearchSelection(m.sSel + m.searchRows())
	case "home":
		return m.moveSearchSelection(0)
	case "end":
		return m.moveSearchSelection(len(list) - 1)
	case "a", "A", "p", "f", "l":
		if n := len(m.sDetails); key == "p" && n > 0 && m.sDetails[n-1].item.Kind != "artist" {
			return m.playSearch(m.sDetails[n-1].item)
		}
		if m.sSel >= len(list) {
			return m, nil
		}
		tr := list[m.sSel]
		if key == "f" || key == "l" {
			return m, func() tea.Msg {
				action, text := eng.Favorite, "favorite request accepted: "+tr.Title
				if key == "l" {
					action, text = eng.AddToLibrary, "library request accepted: "+tr.Title
				}
				if err := action(tr); err != nil {
					text = err.Error()
				}
				return searchActionMsg{eng: eng, text: text}
			}
		}
		if tr.Kind == "artist" {
			m.note, m.noteAt = "open the artist to select an album", m.t
			return m, nil
		}
		switch key {
		case "p":
			return m.playSearch(tr)
		case "a", "A":
			if m.blocked(tr) {
				return m.restrictedNote()
			}
			f := eng.QueueLater
			m.note, m.noteAt = "added to queue: "+tr.Title, m.t
			if key == "A" {
				f = eng.QueueNext
				m.note = "playing next: " + tr.Title
			}
			return m, doCmd(func() error { return f(tr.Kind, tr.ID) })
		}
	default:
		if len(m.sDetails) == 0 && (msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace) {
			m.sInput = true
			m.sQuery += key
		}
	}
	return m, nil
}

func (m model) searchView() string {
	bw := max(3, min(84, m.w-8))
	iw := bw - 2
	pink := lipgloss.NewStyle().Foreground(accentHi)
	dim := lipgloss.NewStyle().Foreground(fgDim)
	faint := lipgloss.NewStyle().Foreground(fgFaint)

	cursor := " "
	if m.sInput {
		cursor = pink.Render("▊")
	}
	input := pink.Render(" / ") + lipgloss.NewStyle().Foreground(fgBright).Render(m.sQuery) + cursor
	var tabs []string
	for i, name := range tabNames {
		st := faint
		if i == m.sTab {
			st = pink.Bold(true)
		}
		tabs = append(tabs, st.Render(name))
	}
	tabLine := " " + strings.Join(tabs, faint.Render("  ·  "))
	title := "SEARCH APPLE MUSIC"
	if n := len(m.sDetails); n > 0 {
		detail := m.sDetails[n-1]
		title = detail.item.Title
		input = " " + detail.item.Artist
		tabLine = " " + strings.ToUpper(detailKind(detail.item)) + "S"
	}

	rows := m.searchRows()
	list := m.curList()
	start := m.searchStart(list)
	end := min(start+rows, len(list))
	var body []string
	switch {
	case len(list) == 0 && m.sBusy:
		body = append(body, dim.Render(" loading…"))
	case len(list) == 0 && len(m.sDetails) > 0:
		body = append(body, faint.Render(" no items"))
	case len(list) == 0 && strings.TrimSpace(m.sQuery) != "":
		body = append(body, faint.Render(" no results — enter to search"))
	case len(list) == 0:
		body = append(body, faint.Render(" your library — albums & playlists tabs · type to search the catalog"))
	default:
		for i := start; i < end; i++ {
			tr := list[i]
			line := dim.Render(" " + m.markedTitle(tr))
			if tr.Artist != "" {
				line += faint.Render(" — " + tr.Artist)
			}
			if tr.Duration > 0 {
				line += faint.Render("  " + fmtTime(tr.Duration))
			}
			if !m.sInput && i == m.sSel {
				line = lipgloss.NewStyle().Background(selBg).Render(pad(pink.Render(" ")+line, iw))
			}
			body = append(body, pad(line, iw))
		}
	}
	hint := " ↵ open/play · ↑↓ · a queue · A next · f favorite · l library"
	navigation := " tab category · p play · esc close"
	if len(m.sDetails) > 0 {
		navigation = " p play · esc back"
	}
	if m.sBusy {
		navigation += " · loading…"
	} else if _, next := m.continuation(); next != "" {
		navigation += " · scroll for more"
	}
	if m.note != "" {
		hint = " " + m.note
	}

	content := pad(input, iw) + "\n" + pad(tabLine, iw) + "\n\n" +
		strings.Join(body, "\n") + "\n\n" + pad(faint.Render(hint), iw) + "\n" + pad(faint.Render(navigation), iw)
	box := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(accent).Width(iw).Render(content)
	return lipgloss.Place(m.w, m.h, lipgloss.Center, lipgloss.Center, pad(pink.Bold(true).Render(title), bw)+"\n"+box)
}
