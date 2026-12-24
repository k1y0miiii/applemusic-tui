package main

import (
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// Focus zones, cycled by Tab in visual order down the left column and then to
// the transport bar.
const (
	focusQueue = iota
	focusRecent
	focusPlayer
)

// recentCols is how many cover tiles sit in a grid row. Fixed at two: it keeps
// the tiles readable at the width the left column actually gets.
const recentCols = 2

// recentPanelHeight is the on-screen height of the recently-played grid for a
// given top-area height, or 0 when the terminal is too short to fit both the
// grid and a usable queue.
func recentPanelHeight(topH int) int {
	h := topH * 46 / 100
	if h > 16 {
		h = 16 // past this the covers stop growing — width is the binding limit
	}
	if h < 9 {
		return 0 // tiles this short are unreadable — give the queue the space
	}
	return h
}

// recentVisible reports whether the grid is on screen and therefore focusable.
func (m model) recentVisible() bool {
	return m.activeDisplay() == displayStandard && len(m.recent) > 0 && recentPanelHeight(m.h-4) > 0
}

func (m model) updateKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.phase != phaseReady {
		if s := msg.String(); s == "q" || s == "ctrl+c" {
			m.closeVisualizerAsync()
			return m, tea.Quit
		}
		return m, nil
	}
	key := m.boundKey(msg.String())
	if m.audioInitializing() {
		switch key {
		case " ", "n", "p", "enter":
			m.note, m.noteAt = audioInitializingText, m.t
			return m, nil
		}
	}
	eng := m.eng
	if m.handleDisplayKey(key) {
		return m, nil
	}
	if (m.w > 0 && m.w < 70 || m.h > 0 && m.h < 22) && (key == "/" || key == "?" || key == "a" || key == "Q" || key == "H") {
		m.note, m.noteAt = "expand to 70×22", m.t
		return m, nil
	}
	if m.eqOpen {
		switch key {
		case "esc", "Q":
			m.eqOpen = false
			return m, nil
		case "left", "h":
			m.eqSel = (m.eqSel + 9) % 10
			return m, nil
		case "right", "l":
			m.eqSel = (m.eqSel + 1) % 10
			return m, nil
		case "down", "j":
			m.eqGains[m.eqSel] = clampEQGain(m.eqGains[m.eqSel] - 1)
			saveEQGains(m.eqGains)
			gains := m.eqGains
			return m, doCmd(func() error { return eng.SetEQ(gains) })
		case "up", "k":
			m.eqGains[m.eqSel] = clampEQGain(m.eqGains[m.eqSel] + 1)
			saveEQGains(m.eqGains)
			gains := m.eqGains
			return m, doCmd(func() error { return eng.SetEQ(gains) })
		case "P":
			m.eqGains = nextEQPreset(m.eqGains)
			saveEQGains(m.eqGains)
			gains := m.eqGains
			return m, doCmd(func() error { return eng.SetEQ(gains) })
		case "0":
			m.eqGains = [10]int{}
			saveEQGains(m.eqGains)
			gains := m.eqGains
			return m, doCmd(func() error { return eng.SetEQ(gains) })
		}
	}
	switch key {
	case "q", "ctrl+c":
		m.shutdown()
		return m, tea.Quit
	case "S":
		if m.sleepTimer != nil {
			options := [...]string{"15m", "30m", "60m", "off"}
			m.note, m.noteAt = "sleep · "+strings.TrimSpace(m.sleepTimer(options[m.sleepIndex])), m.t
			m.sleepIndex = (m.sleepIndex + 1) % len(options)
		}
		return m, nil
	case "H":
		return m.openStats()
	case "U":
		return m.restoreSession()
	case "d", "J", "K":
		return m.editQueue(key)
	case "tab":

		m.focus = (m.focus + 1) % 3
		if m.focus == focusRecent && !m.recentVisible() {
			m.focus = focusPlayer
		}
	case " ":
		m.st.Playing = !m.st.Playing
		return m, doCmd(eng.PlayPause)
	case "n":
		return m, doCmd(eng.Next)
	case "p":
		return m, doCmd(eng.Prev)
	case "s":
		return m, doCmd(eng.ToggleShuffle)
	case "r":
		return m, doCmd(eng.CycleRepeat)
	case "?":
		m.helpOpen = true
	case "a":
		m.acctOpen, m.acctLoading = true, true
		return m, accountCmd(eng)
	case "v":
		m.vizMode = (m.vizMode + 1) % vizModes
		saveVizMode(m.vizMode)
		m.note, m.noteAt = "visualizer · "+vizModeName(m.vizMode), m.t
	case "Q":
		m.eqOpen = true
	case "t":
		next := nextTheme(m.themeName)
		m.themeName = next.name
		applyTheme(next)
		saveThemeName(next.name)
		m.applyAutoTheme()
		m.note, m.noteAt = "theme · "+next.name, m.t
	case "R": // reload the web player when it wedges
		m.note, m.noteAt = "reloading engine…", m.t
		m.lyFor = ""
		m.resetAudioInitialization()
		return m, doCmd(eng.Reload)
	case "/":
		m.searchOpen, m.sInput = true, true
		if strings.TrimSpace(m.sQuery) == "" {
			m.sRequest++
			m.sDetails, m.sOffset = nil, 0
			m.sBusy, m.sTab, m.sSel = true, 0, 0 // open on recently played
			return m, m.libraryCmd()
		}
	case "j", "down":
		switch m.focus {
		case focusQueue:
			m.selIdx = min(m.selIdx+1, max(0, len(m.st.Queue)-1))
		case focusRecent:
			m.recentSel = min(m.recentSel+recentCols, max(0, len(m.recent)-1))
		default:
			m.st.Volume = max(m.st.Volume-5, 0)
			v := m.st.Volume
			return m, doCmd(func() error { return eng.SetVolume(v) })
		}
	case "k", "up":
		switch m.focus {
		case focusQueue:
			m.selIdx = max(m.selIdx-1, 0)
		case focusRecent:
			m.recentSel = max(m.recentSel-recentCols, 0)
		default:
			m.st.Volume = min(m.st.Volume+5, 100)
			v := m.st.Volume
			return m, doCmd(func() error { return eng.SetVolume(v) })
		}
	case "enter":
		if m.focus == focusQueue && len(m.st.Queue) > 0 {
			i := m.selIdx
			m.loading = m.st.Queue[i].Title
			m.loadSnap, m.loadStart, m.loadHideQueue = snap(m.st), m.t, false
			return m, doCmd(func() error { return eng.JumpTo(i) })
		}
		if m.focus == focusRecent && m.recentSel < len(m.recent) {
			tr := m.recent[m.recentSel]
			m.loading, m.loadSnap, m.loadStart = tr.Title, snap(m.st), m.t
			m.loadHideQueue = true // an album or playlist replaces the whole queue
			m.beginAudioInitialization()
			kind, id := tr.Kind, tr.ID
			return m, doCmd(func() error { return eng.Play(kind, id) })
		}
	case "left":
		if m.focus == focusRecent {
			m.recentSel = max(m.recentSel-1, 0)
			return m, nil
		}
		if m.focus == focusPlayer {
			return m.seekDisplayPosition(m.st.Pos - 5*time.Second)
		}
	case "right":
		if m.focus == focusRecent {
			m.recentSel = min(m.recentSel+1, max(0, len(m.recent)-1))
			return m, nil
		}
		if m.focus == focusPlayer {
			return m.seekDisplayPosition(m.st.Pos + 5*time.Second)
		}
	}
	return m, nil
}
