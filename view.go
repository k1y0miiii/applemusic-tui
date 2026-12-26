package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
)

// pad truncates/pads a styled line to exactly w columns.
func pad(s string, w int) string {
	if lipgloss.Width(s) > w {
		s = lipgloss.NewStyle().MaxWidth(w).Render(s)
	}
	return s + strings.Repeat(" ", max(0, w-lipgloss.Width(s)))
}

func centeredRows(s string, w, rows int) string {
	var b strings.Builder
	for r := 0; r < rows; r++ {
		line := ""
		if r == rows/2 {
			line = strings.Repeat(" ", max(0, (w-lipgloss.Width(s))/2)) + s
		}
		b.WriteString(pad(line, w) + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// panel draws a bordered box. accentNow is the (possibly bass-pulsed) accent
// used for the focused border; callers pass m.pulsedAccent().
func panel(title, body string, w, h int, focused bool, accentNow lipgloss.Color) string {
	bc, tc := borderDim, fgFaint
	if focused {
		bc, tc = accentNow, accentHi
	}
	head := lipgloss.NewStyle().Foreground(tc).Bold(true).Render(" " + title)
	content := pad(head, w) + "\n" + body
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).BorderForeground(bc).
		Width(w).Height(h).Render(content)
}

func (m model) queuePanel(w, h int) string {
	var b strings.Builder
	rows := h - 1
	if m.audioInitializing() {
		return centeredRows(m.audioInitializingLine(), w, rows)
	}
	if m.loading != "" && m.loadHideQueue {
		sp := []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")
		line := lipgloss.NewStyle().Foreground(accentHi).Render(" "+string(sp[int(m.t*12)%len(sp)])+" ") +
			lipgloss.NewStyle().Foreground(fgDim).Render("loading ") +
			lipgloss.NewStyle().Foreground(fgBright).Bold(true).Render(m.loading) +
			lipgloss.NewStyle().Foreground(fgDim).Render("…")
		for r := 0; r < rows; r++ {
			s := ""
			if r == rows/2 {
				s = line
			}
			b.WriteString(pad(s, w) + "\n")
		}
		return strings.TrimRight(b.String(), "\n")
	}
	q := m.st.Queue
	if len(q) == 0 {
		empty := lipgloss.NewStyle().Foreground(fgFaint).Render(" queue is empty — press / to search")
		return pad(empty, w)
	}
	start := max(0, min(m.selIdx-rows/2, len(q)-rows))
	for r := 0; r < rows; r++ {
		i := start + r
		if i >= len(q) {
			b.WriteString(pad("", w) + "\n")
			continue
		}
		tr := q[i]
		prefix, ts, as := "  ", fgDim, fgFaint
		if i == m.st.QueuePos {
			prefix, ts, as = "▶ ", fgBright, fgDim
		}
		left := lipgloss.NewStyle().Foreground(accentHi).Render(prefix) +
			lipgloss.NewStyle().Foreground(ts).Render(m.markedTitle(tr)) +
			lipgloss.NewStyle().Foreground(as).Render(" — "+tr.Artist)
		dur := lipgloss.NewStyle().Foreground(fgFaint).Render(fmtTime(tr.Duration))
		gap := w - lipgloss.Width(left) - lipgloss.Width(dur) - 1
		line := left + strings.Repeat(" ", max(1, gap)) + dur
		if m.focus == focusQueue && i == m.selIdx {
			line = lipgloss.NewStyle().Background(selBg).Render(pad(line, w))
		}
		b.WriteString(pad(line, w) + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// recentTitle counts the grid rows so the scroll position is visible.
func (m model) recentTitle() string {
	if len(m.recent) == 0 {
		return "RECENTLY PLAYED"
	}
	rows := (len(m.recent) + recentCols - 1) / recentCols
	return fmt.Sprintf("RECENTLY PLAYED · %d/%d", m.recentSel/recentCols+1, rows)
}

// placeholderTile stands in until a cover arrives, or forever when the entry has
// no artwork at all.
func placeholderTile(w, h int) []string {
	st := lipgloss.NewStyle().Foreground(borderDim)
	out := make([]string, h)
	for r := range out {
		out[r] = st.Render(strings.Repeat("░", w))
	}
	return out
}

// recentPanel draws one row of cover tiles from the recently-played list.
// Rows scroll with ↑/↓; ←/→ move between the tiles of the current row.
func (m model) recentPanel(w, h int) string {
	faint := lipgloss.NewStyle().Foreground(fgFaint)
	rows := h - 1
	if len(m.recent) == 0 {
		return centeredRows(faint.Render(" nothing played yet"), w, rows)
	}
	// Covers are square in half-block cells: two columns per row. Start from the
	// height available and shrink if the width is the tighter bound.
	const minGap = 2
	artRows := rows - 2 // two text lines under every cover
	artCols := artRows * 2
	if maxCols := (w - (recentCols+1)*minGap) / recentCols; artCols > maxCols {
		artCols = maxCols - maxCols%2
		artRows = artCols / 2
	}
	if artCols < 6 || artRows < 2 {
		return centeredRows(faint.Render(" pane too narrow for covers"), w, rows)
	}
	// Tiles are exactly as wide as their cover, so a caption never sticks out
	// past the artwork above it. The slack spreads into equal margins at both
	// edges and between the tiles, which centers the row in the panel.
	tileW := artCols
	gap := (w - recentCols*artCols) / (recentCols + 1)

	start := m.recentSel / recentCols * recentCols
	grid := make([]string, artRows+2)
	for c := 0; c < recentCols; c++ {
		for r := range grid {
			grid[r] += strings.Repeat(" ", gap)
		}
		i := start + c
		if i >= len(m.recent) {
			for r := range grid {
				grid[r] += strings.Repeat(" ", tileW)
			}
			continue
		}
		tr := m.recent[i]
		cover := placeholderTile(artCols, artRows)
		if img := m.tileArt[tr.ID]; img != nil {
			cover = renderArtwork(img, artCols, artRows)
		}
		for r := 0; r < artRows; r++ {
			line := ""
			if r < len(cover) {
				line = cover[r]
			}
			grid[r] += pad(line, tileW)
		}
		ts, as, mark := lipgloss.NewStyle().Foreground(fgDim), faint, " "
		if m.focus == focusRecent && i == m.recentSel {
			ts = lipgloss.NewStyle().Foreground(accentHi).Bold(true)
			as = lipgloss.NewStyle().Foreground(fgDim)
			mark = "▸"
		}
		title := pad(ts.Render(mark+m.markedTitle(tr)), tileW)
		artist := pad(as.Render(" "+tr.Artist), tileW)
		if m.focus == focusRecent && i == m.recentSel {
			sel := lipgloss.NewStyle().Background(selBg)
			title, artist = sel.Render(title), sel.Render(artist)
		}
		grid[artRows] += title
		grid[artRows+1] += artist
	}
	for r := range grid {
		grid[r] = pad(grid[r], w)
	}
	for len(grid) < rows {
		grid = append(grid, pad("", w))
	}
	return strings.Join(grid[:rows], "\n")
}

func (m model) lyricsPanel(w, h int) string {
	rows := h - 1
	artCols, artRows := m.lyricsArtworkLayout(w, rows)
	textW := w
	if artCols > 0 {
		textW = w - artCols - artworkGap
	}
	text := m.lyricsText(textW, rows)
	if artCols == 0 {
		return text
	}
	cover := renderArtwork(m.art, artCols, artRows)
	lines := strings.Split(text, "\n")
	top := (rows - artRows) / 2
	var b strings.Builder
	for r := 0; r < rows; r++ {
		line := ""
		if r < len(lines) {
			line = lines[r]
		}
		// Center the cover vertically against the lyrics block.
		left := strings.Repeat(" ", artCols)
		if r >= top && r-top < len(cover) {
			left = cover[r-top]
		}
		b.WriteString(left + strings.Repeat(" ", artworkGap) + pad(line, textW) + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// lyricsWidth is how many columns the lyrics actually use: the widest line plus
// the one-column indent lyricsText draws. Zero when there are no lines, which
// leaves the cover bounded by the configured minimum instead.
func (m model) lyricsWidth() int {
	n := 0
	for _, l := range m.ly.Lines {
		if w := lipgloss.Width(l.Text); w > n {
			n = w
		}
	}
	if n == 0 {
		return 0
	}
	return n + 1
}

// lyricsText is the text column of the lyrics panel, sized independently of the
// cover so the two can sit side by side.
func (m model) lyricsText(w, rows int) string {
	faint := lipgloss.NewStyle().Foreground(fgFaint)
	center := func(s string) string {
		var b strings.Builder
		for r := 0; r < rows; r++ {
			line := ""
			if r == rows/2 {
				line = s
			}
			b.WriteString(pad(line, w) + "\n")
		}
		return strings.TrimRight(b.String(), "\n")
	}
	switch {
	case m.lyBusy:
		sp := []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")
		return center(faint.Render(" " + string(sp[int(m.t*12)%len(sp)]) + " looking up lyrics…"))
	case len(m.ly.Lines) == 0:
		return center(faint.Render(" no lyrics for this track"))
	}
	cur, start := m.lyricsWindow(rows)
	var b strings.Builder
	for r := 0; r < rows; r++ {
		i := start + r
		if i >= len(m.ly.Lines) {
			b.WriteString(pad("", w) + "\n")
			continue
		}
		text := m.ly.Lines[i].Text
		st := faint // past lines
		if i > cur {
			st = lipgloss.NewStyle().Foreground(fgDim) // upcoming, slightly brighter
		}
		if m.ly.Synced && i == cur {
			st = lipgloss.NewStyle().Foreground(accentHi).Bold(true)
			if text == "" {
				text = "♪"
			}
		}
		b.WriteString(pad(st.Render(" "+text), w) + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func fmtTime(d time.Duration) string {
	s := int(d.Seconds())
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// fmtLongTime is fmtTime with an hours field for queue totals.
func fmtLongTime(d time.Duration) string {
	s := int(d.Seconds())
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, (s%3600)/60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// queueTitle labels the queue panel with the position and the time left,
// counting the unplayed part of the current track plus everything after it.
func (m model) queueTitle() string {
	q := m.st.Queue
	if len(q) == 0 || m.st.QueuePos < 0 || m.st.QueuePos >= len(q) {
		return "QUEUE"
	}
	left := q[m.st.QueuePos].Duration - m.st.Pos
	if left < 0 || m.blocked(q[m.st.QueuePos]) {
		left = 0
	}
	for _, tr := range q[m.st.QueuePos+1:] {
		if !m.blocked(tr) {
			left += tr.Duration
		}
	}
	return fmt.Sprintf("QUEUE · %d/%d · %s left",
		m.st.QueuePos+1, len(q), fmtLongTime(left))
}

func (m model) transportPanel(w int) string {
	icon := "⏸"
	if !m.st.Playing {
		icon = "▶"
	}
	dim := lipgloss.NewStyle().Foreground(fgDim)
	faint := lipgloss.NewStyle().Foreground(fgFaint)
	pink := lipgloss.NewStyle().Foreground(accentHi)

	title, artist := m.st.Now.Title, m.st.Now.Artist
	if title == "" {
		title, artist = "nothing playing", "press "+m.shortcut("/")+" to find music"
	}
	hints := transportHints(m.focus)
	if m.eqOpen {
		hints = eqHints
	}

	l1 := pink.Render(" ▀▀ ") +
		lipgloss.NewStyle().Foreground(fgBright).Bold(true).Render(title) +
		faint.Render(" — "+artist)
	if album := m.st.Now.Album; album != "" {
		l1 += faint.Render(" · " + album)
	}
	if m.st.DialogOpen || m.audioInitializing() {
		l1 = m.audioInitializingLine()
	} else if m.loading != "" {
		sp := []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")
		l1 = pink.Render(" "+string(sp[int(m.t*12)%len(sp)])+" ") +
			dim.Render("loading ") +
			lipgloss.NewStyle().Foreground(fgBright).Bold(true).Render(m.loading) +
			dim.Render("…")
	}
	// The hints share this row with the track title, so on a narrow terminal
	// there may be no room for them. pad() truncates silently, which is how the
	// old line lost its tail without anyone noticing; drop to the short form
	// instead, and then to nothing, so whatever is shown is shown whole.
	hints = fitHints(hints, w-lipgloss.Width(l1)-1)
	if m.note != "" {
		// Keep confirmations and failures visible even when the song title
		// alone would fill the transport row.
		hints = singleLine(m.note) + " "
		room := w - lipgloss.Width(hints) - 1
		if room < 12 {
			l1 = ""
			hints = pad(hints, w-1)
		} else if lipgloss.Width(l1) > room {
			l1 = pad(l1, room)
		}
	}
	r1 := faint.Render(hints)
	line1 := l1 + strings.Repeat(" ", max(1, w-lipgloss.Width(l1)-lipgloss.Width(r1))) + r1

	volSegs := (m.st.Volume + 9) / 17 // 0..6 segments
	volSt := faint
	if m.focus == focusPlayer {
		volSt = pink
	}
	shuf, rep := "off", [3]string{"off", "one", "all"}[min(m.st.Repeat, 2)]
	if m.st.Shuffle {
		shuf = "on"
	}
	r2 := faint.Render(fmt.Sprintf("⇄ %s  ↻ %s  vol ", shuf, rep)) +
		volSt.Render(strings.Repeat("▮", volSegs)+strings.Repeat("▯", 6-volSegs)) +
		dim.Render(fmt.Sprintf(" %d%% ", m.st.Volume))
	times := fmtTime(m.st.Pos) + " "
	timee := " " + fmtTime(m.st.Dur)
	_, barW := m.progressGeometry(w)
	frac := 0.0
	if m.st.Dur > 0 {
		frac = min(float64(m.st.Pos)/float64(m.st.Dur), 1)
	}
	filled := int(frac * float64(barW))
	bar := m.progressBar(barW, filled)
	l2 := lipgloss.NewStyle().Foreground(accent).Render(" ▄▄ ") +
		pink.Render(icon+" ") + dim.Render(times) + bar + dim.Render(timee)
	line2 := l2 + strings.Repeat(" ", max(1, w-lipgloss.Width(l2)-lipgloss.Width(r2))) + r2
	return pad(line1, w) + "\n" + pad(line2, w)
}

// progressBar draws the played part of the track as the recorded waveform and
// the rest as a flat rule. Falls back to a plain filled bar when the waveform
// is disabled in the config.
func (m model) progressBar(barW, filled int) string {
	rest := lipgloss.NewStyle().Foreground(borderDim).
		Render(strings.Repeat("─", max(0, barW-filled)))
	if !configBool(m.cfg, "visualizer.wave", true) {
		return lipgloss.NewStyle().Foreground(pulse(accentHi, m.pulseAmount())).
			Render(strings.Repeat("━", filled)) + rest
	}
	steps := []rune("▁▂▃▄▅▆▇█")
	st := lipgloss.NewStyle().Foreground(pulse(accentHi, m.pulseAmount()))
	var b strings.Builder
	for c := 0; c < filled; c++ {
		lvl := m.wv.column(c, barW)
		b.WriteString(st.Render(string(steps[min(int(lvl*float64(len(steps))), len(steps)-1)])))
	}
	return b.String() + rest
}

func (m model) bootView() string {
	logo := lipgloss.NewStyle().Foreground(accentHi).Bold(true).Render("amtui")
	sub := lipgloss.NewStyle().Foreground(fgFaint).Render("apple music in your terminal")
	var line string
	if m.phase == phaseFail {
		full := lipgloss.NewStyle().Foreground(accent).Render("✕ "+m.status) +
			lipgloss.NewStyle().Foreground(fgFaint).Render("  ·  q quit")
		// Wrap instead of letting the fixed-grid renderer clip long errors —
		// open()'s AMTUI_CHROME hint must stay readable on an 80-col terminal.
		line = lipgloss.NewStyle().Width(max(1, min(m.w-4, 76))).Render(full)
	} else {
		sp := []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")
		line = lipgloss.NewStyle().Foreground(fgDim).
			Render(string(sp[int(m.t*12)%len(sp)]) + " " + m.status)
	}
	return lipgloss.Place(m.w, m.h, lipgloss.Center, lipgloss.Center,
		logo+"\n"+sub+"\n\n"+line)
}

func (m model) View() string {
	if m.w < 1 || m.h < 1 {
		return ""
	}
	if m.phase == phaseReady && (m.w < 70 || m.h < 22) {
		v, _ := m.specialView()
		return v
	}
	if m.phase != phaseReady {
		if m.h < 4 || m.w < 32 {
			return pad(m.status, m.w)
		}
		return m.bootView()
	}
	if m.statsOpen {
		return m.statsView()
	}
	if m.helpOpen {
		if m.extraHelp {
			return m.moreKeys()
		}
		return m.helpView()
	}
	if m.acctOpen {
		return m.accountView()
	}
	if m.searchOpen {
		return m.searchView()
	}
	if v, ok := m.specialView(); ok {
		return v
	}
	lay := m.layout()

	left := panel(m.queueTitle(), m.queuePanel(lay.qw, lay.qh), lay.qw, lay.qh,
		m.focus == focusQueue, m.pulsedAccent())
	if lay.recH > 0 {
		left = lipgloss.JoinVertical(lipgloss.Left, left,
			panel(m.recentTitle(), m.recentPanel(lay.qw, lay.recH-2), lay.qw, lay.recH-2,
				m.focus == focusRecent, m.pulsedAccent()))
	}
	var vizTitle, vizBody string
	if m.eqOpen {
		vizTitle = eqTitle(m.eqGains, m.eqSel)
		vizBody = eqPanel(lay.vw, lay.vh-2, m.eqGains, m.eqSel)
	} else {
		vizTitle, vizBody = m.visualizerTitle(), m.vizPanel(lay.vw, lay.vh-2)
	}
	viz := panel(vizTitle, vizBody, lay.vw, lay.vh-2, false, m.pulsedAccent())
	lyr := panel("LYRICS", m.lyricsPanel(lay.vw, lay.lh), lay.vw, lay.lh, false, m.pulsedAccent())
	right := lipgloss.JoinVertical(lipgloss.Left, viz, lyr)
	top := lipgloss.JoinHorizontal(lipgloss.Top, left, right)

	tw := m.w - 2
	transport := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(map[bool]lipgloss.Color{true: m.pulsedAccent(), false: borderDim}[m.focus == focusPlayer]).
		Width(tw).Render(m.transportPanel(tw))

	return lipgloss.JoinVertical(lipgloss.Left, top, transport)
}
