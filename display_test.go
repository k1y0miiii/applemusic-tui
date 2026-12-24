package main

import (
	"image"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/k1y0miiii/applemusic-tui/lyrics"
)

func TestSmallPlayersFitTheirTerminal(t *testing.T) {
	for _, size := range [][2]int{{1, 1}, {8, 2}, {32, 4}, {60, 16}, {96, 10}, {100, 25}} {
		for _, mode := range []displayMode{displayMini, displayKaraoke} {
			m := displayModel(size[0], size[1], mode)
			lines := strings.Split(m.View(), "\n")
			if len(lines) != size[1] {
				t.Errorf("mode %d at %v returned %d rows", mode, size, len(lines))
			}
			for _, line := range lines {
				if got := lipgloss.Width(line); got > m.w {
					t.Errorf("mode %d at %v returned a line of width %d", mode, size, got)
				}
			}
		}
	}

	m := displayModel(45, 5, displayStandard)
	if m.activeDisplay() != displayMini || !strings.Contains(m.View(), "Instant Crush") {
		t.Fatalf("small terminal did not show the compact player: %q", m.View())
	}
}

func TestClickOnLyricsSeeksToVisibleLine(t *testing.T) {
	for _, mode := range []displayMode{displayStandard, displayMini, displayKaraoke} {
		m := displayModel(110, 30, mode)
		m.art = image.NewRGBA(image.Rect(0, 0, 16, 16))
		m.lyOffset = 2 * time.Second
		m.st.Pos = 29 * time.Second
		frame := strings.Split(m.View(), "\n")
		var clicked bool
		for row, line := range frame {
			before, _, found := strings.Cut(ansi.Strip(line), "Middle marker")
			if found {
				clicked = true
				x := lipgloss.Width(before)
				if got := click(m, x, row).st.Pos; got != 28*time.Second {
					t.Errorf("mode %d click at %d,%d seeked to %v, want 28s", mode, x, row, got)
				}
			}
		}
		if !clicked {
			t.Errorf("mode %d did not display the test line", mode)
		}
	}
}

func TestKaraokeScrollMovesTowardCurrentLine(t *testing.T) {
	m := displayModel(84, 19, displayKaraoke)
	m.st.Pos = 15 * time.Second
	m.advanceLyricsScroll()
	if !m.lyScroll.valid || m.lyScroll.row != 0 {
		t.Fatalf("unexpected first lyrics frame: %+v", m.lyScroll)
	}
	m.st.Pos = 30 * time.Second
	m.advanceLyricsScroll()
	if row := m.lyScroll.row; row <= 0 || row >= 1 {
		t.Fatalf("first animation tick reached %f, want an intermediate row", row)
	}
	m.advanceLyricsScroll()
	clicked := false
	for y, line := range strings.Split(m.View(), "\n") {
		if before, _, found := strings.Cut(ansi.Strip(line), "Last marker"); found {
			clicked = true
			next := click(m, lipgloss.Width(before), y)
			if next.st.Pos != 45*time.Second || next.lyScroll.valid {
				t.Fatalf("click while scrolling = position %v, scroll %+v", next.st.Pos, next.lyScroll)
			}
		}
	}
	if !clicked {
		t.Fatal("the test line did not appear during the scroll")
	}
	for range 20 {
		m.advanceLyricsScroll()
	}
	window := m.karaokeLyricWindow(m.karaokeRows().lyricRows, m.currentLyric())
	if got := window.lineAt(m.karaokeRows().lyricRows / 2); got != 1 {
		t.Errorf("after animation, middle row contains line %d, want 1", got)
	}
}

func displayModel(w, h int, mode displayMode) model {
	return model{
		w: w, h: h, phase: phaseReady, display: mode, st: demoState(),
		ly: lyrics.ParseLRC("[00:15] First marker\n[00:30] Middle marker\n[00:45] Last marker"),
	}
}
