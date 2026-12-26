package main

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

type displayMode int

const (
	displayStandard displayMode = iota
	displayMini
	displayKaraoke
)

func (m model) activeDisplay() displayMode {
	if m.display == displayStandard && m.w > 0 && m.h > 0 && (m.w < 70 || m.h < 22) {
		return displayMini
	}
	return m.display
}

const lyricOffsetStep = 250 * time.Millisecond

func (m *model) handleDisplayKey(key string) bool {
	switch key {
	case "M", "L":
		want := displayMini
		if key == "L" {
			want = displayKaraoke
		}
		if m.display == want {
			want = displayStandard
		}
		m.display = want
		m.lyScroll = lyricsScroll{}
		m.eqOpen = false
		if m.activeDisplay() != displayStandard {
			m.focus = focusPlayer
		}
		return true
	case "esc":
		if m.display != displayStandard {
			m.display = displayStandard
			return true
		}
	case "[", "]":
		step := lyricOffsetStep
		if key == "[" {
			step = -step
		}
		m.lyOffset += step
		m.lyScroll = lyricsScroll{}
		m.note, m.noteAt = m.lyricsOffsetLabel(), m.t
		return true
	case "tab", "Q", "enter":
		// Queue focus and EQ are available through the standard layout.
		return m.activeDisplay() != displayStandard
	}
	return false
}

func (m model) specialView() (string, bool) {
	switch m.activeDisplay() {
	case displayMini:
		return m.miniView(), true
	case displayKaraoke:
		return m.karaokeView(), true
	}
	return "", false
}

// Frame rows have a shared order for drawing and hit-testing.
type playerRows struct {
	title, progress, lyrics, lyricRows, footer int
}

func (m model) miniRows() playerRows {
	rows := playerRows{title: 0, progress: -1, lyrics: -1, footer: -1}
	if m.h >= 2 {
		rows.progress = 1
	}
	if m.h >= 3 {
		rows.lyrics, rows.lyricRows = 2, 1
	}
	if m.h >= 4 {
		rows.footer = 3
	} else if m.h == 3 && m.note != "" {
		rows.lyrics, rows.lyricRows, rows.footer = -1, 0, 2
	}
	return rows
}

func (m model) karaokeRows() playerRows {
	rows := playerRows{title: -1, progress: -1, lyrics: 0, lyricRows: m.h, footer: -1}
	if m.h >= 2 {
		rows.title, rows.lyrics = 0, 1
		rows.lyricRows--
	}
	if m.h >= 3 {
		rows.progress = m.h - 1
		rows.lyricRows--
	}
	if m.h >= 5 {
		rows.footer = m.h - 1
		rows.progress--
		rows.lyricRows--
	}
	return rows
}

func (m model) miniView() string {
	if m.w <= 0 || m.h <= 0 {
		return ""
	}
	geometry := m.miniRows()
	rows := make([]string, m.h)
	rows[geometry.title] = m.displayTitle()
	if geometry.progress >= 0 {
		rows[geometry.progress] = m.displayProgress()
	}
	if geometry.lyrics >= 0 {
		if cur := m.currentLyric(); cur >= 0 {
			rows[geometry.lyrics] = lipgloss.NewStyle().Foreground(accentHi).Render("♪ ") +
				m.displayLyric(cur, cur, m.w-2)
		}
	}
	if geometry.footer >= 0 {
		hint := fitHints("M player · L lyrics · ? help", m.w)
		if m.note != "" {
			hint = m.note
		}
		rows[geometry.footer] = lipgloss.NewStyle().Foreground(fgFaint).Render(hint)
	}
	return displayFrame(rows, m.w)
}

func (m model) karaokeView() string {
	if m.w <= 0 || m.h <= 0 {
		return ""
	}
	geometry := m.karaokeRows()
	rows := make([]string, m.h)
	if geometry.title >= 0 {
		rows[geometry.title] = m.displayTitle()
		if geometry.footer < 0 && m.note != "" {
			rows[geometry.title] = lipgloss.NewStyle().Foreground(fgFaint).Render(m.note)
		}
	}
	cur := m.currentLyric()
	if m.lyBusy || len(m.ly.Lines) == 0 {
		rows[geometry.lyrics+geometry.lyricRows/2] = displayCenter(strings.TrimRight(m.lyricsText(m.w, 1), " "), m.w)
	} else {
		window := m.karaokeLyricWindow(geometry.lyricRows, cur)
		for r := range geometry.lyricRows {
			i := window.lineAt(r)
			if i >= 0 && i < len(m.ly.Lines) {
				rows[geometry.lyrics+r] = displayCenter(m.displayLyric(i, cur, m.w), m.w)
			}
		}
	}
	if geometry.progress >= 0 {
		rows[geometry.progress] = m.displayProgress()
	}
	if geometry.footer >= 0 {
		hint := "[ ] " + m.lyricsOffsetLabel()
		if full := hint + " · L player · ? help"; lipgloss.Width(full) <= m.w {
			hint = full
		} else if lipgloss.Width(hint) > m.w {
			hint = "[ ] sync"
		}
		if m.note != "" && m.note != m.lyricsOffsetLabel() {
			hint = m.note
		}
		rows[geometry.footer] = lipgloss.NewStyle().Foreground(fgFaint).Render(hint)
	}
	return displayFrame(rows, m.w)
}

func displayFrame(rows []string, w int) string {
	for i := range rows {
		rows[i] = pad(rows[i], w)
	}
	return strings.Join(rows, "\n")
}

func displayCenter(s string, w int) string {
	s = ansi.Truncate(s, w, "")
	return strings.Repeat(" ", max(0, (w-lipgloss.Width(s))/2)) + s
}

func (m model) displayTitle() string {
	if m.st.DialogOpen || m.audioInitializing() {
		return m.audioInitializingLine()
	}

	bright := lipgloss.NewStyle().Foreground(fgBright).Bold(true)
	dim := lipgloss.NewStyle().Foreground(fgDim)
	if m.loading != "" {
		return dim.Render("loading ") + bright.Render(singleLine(m.loading)) + dim.Render("…")
	}
	if m.st.Now.Title == "" {
		return dim.Render("nothing playing · / search")
	}
	icon := "▶"
	if m.st.Playing {
		icon = "⏸"
	}
	title := lipgloss.NewStyle().Foreground(accentHi).Render(icon+" ") + bright.Render(singleLine(m.st.Now.Title))
	if m.st.Now.Artist != "" {
		title += dim.Render(" · " + singleLine(m.st.Now.Artist))
	}
	return title
}

var displayLineBreaks = strings.NewReplacer("\n", " ", "\r", " ", "\t", " ")

func singleLine(s string) string { return displayLineBreaks.Replace(ansi.Strip(s)) }

func (m model) displayProgressGeometry() (prefix, suffix string, width int) {
	elapsed := fmtTime(m.st.Pos)
	total := fmtTime(m.st.Dur)
	prefix, suffix = elapsed+" ", " "+total
	width = m.w - lipgloss.Width(prefix) - lipgloss.Width(suffix)
	if width < 3 {
		prefix, suffix, width = "", "", m.w
	}
	return prefix, suffix, width
}

func (m model) displayProgress() string {
	prefix, suffix, width := m.displayProgressGeometry()
	frac := 0.0
	if m.st.Dur > 0 {
		frac = clampFraction(float64(m.st.Pos) / float64(m.st.Dur))
	}
	dim := lipgloss.NewStyle().Foreground(fgDim)
	return dim.Render(prefix) + m.progressBar(width, int(frac*float64(width))) + dim.Render(suffix)
}

func clampFraction(f float64) float64 { return min(max(f, 0), 1) }

func (m model) lyricsOffsetLabel() string {
	return fmt.Sprintf("lyrics sync %+.2fs", m.lyOffset.Seconds())
}

type lyricsScroll struct {
	row   float64
	valid bool
}

func (m *model) advanceLyricsScroll() {
	if m.activeDisplay() != displayKaraoke || m.lyBusy || len(m.ly.Lines) == 0 {
		m.lyScroll = lyricsScroll{}
		return
	}
	target := float64(max(0, m.currentLyric()))
	delta := target - m.lyScroll.row
	if !m.lyScroll.valid || math.Abs(delta) >= 4 {
		m.lyScroll = lyricsScroll{row: target, valid: true}
		return
	}
	m.lyScroll.row += delta * 0.18
}

func (m model) currentLyric() int {
	if m.lyBusy || len(m.ly.Lines) == 0 {
		return -1
	}
	if m.ly.Synced {
		return m.ly.Current(m.st.Pos + m.lyOffset)
	}
	if m.st.Dur > 0 {
		frac := clampFraction(float64(m.st.Pos) / float64(m.st.Dur))
		return min(int(frac*float64(len(m.ly.Lines))), len(m.ly.Lines)-1)
	}
	return 0
}

func (m model) lyricsWindow(rows int) (current, start int) {
	current = m.currentLyric()
	return current, max(0, min(current-rows/2, len(m.ly.Lines)-rows))
}

type karaokeWindow struct {
	start  int
	stride int
}

func (m model) karaokeLyricWindow(rows, current int) karaokeWindow {
	stride := 1
	if rows >= 9 {
		stride = 2
	}
	center := float64(max(0, current))
	if m.lyScroll.valid && math.Abs(center-m.lyScroll.row) < 4 {
		center = m.lyScroll.row
	}
	return karaokeWindow{start: int(math.Round(center*float64(stride))) - rows/2, stride: stride}
}

func (w karaokeWindow) lineAt(row int) int {
	offset := w.start + row
	if offset < 0 || offset%w.stride != 0 {
		return -1
	}
	return offset / w.stride
}

func (m model) displayLyric(i, current, w int) string {
	if w <= 0 {
		return ""
	}
	text := ansi.Truncate(singleLine(m.ly.Lines[i].Text), w, "")
	if i < current {
		return lipgloss.NewStyle().Foreground(fgFaint).Render(text)
	}
	if i > current || !m.ly.Synced {
		return lipgloss.NewStyle().Foreground(fgDim).Render(text)
	}
	if text == "" {
		text = "♪"
	}
	active := lipgloss.NewStyle().Foreground(accentHi).Bold(true)
	if m.activeDisplay() != displayKaraoke {
		return active.Render(text)
	}

	from := m.ly.Lines[i].At
	to := m.st.Dur + m.lyOffset
	if i+1 < len(m.ly.Lines) {
		to = m.ly.Lines[i+1].At
	}
	fraction := 1.0
	if to > from {
		fraction = clampFraction(float64(m.st.Pos+m.lyOffset-from) / float64(to-from))
	}
	played := ansi.Truncate(text, int(fraction*float64(lipgloss.Width(text))), "")
	upcoming := lipgloss.NewStyle().Foreground(fgBright).Bold(true)
	return active.Render(played) + upcoming.Render(strings.TrimPrefix(text, played))
}

func (m model) lyricsArtworkLayout(w, rows int) (cols, height int) {
	if configBool(m.cfg, "artwork.enabled", true) && m.art != nil {
		return artworkLayout(w, rows, configInt(m.cfg, "artwork.min_lyrics_width", 30), m.lyricsWidth())
	}
	return 0, 0
}
