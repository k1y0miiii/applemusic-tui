package main

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

var actions = []struct{ name, key string }{
	{"play_pause", " "}, {"next", "n"}, {"previous", "p"}, {"shuffle", "s"}, {"repeat", "r"},
	{"search", "/"}, {"mini", "M"}, {"lyrics", "L"}, {"offset_down", "["}, {"offset_up", "]"},
	{"remove", "d"}, {"move_down", "J"}, {"move_up", "K"}, {"restore", "U"}, {"stats", "H"},
	{"sleep", "S"}, {"theme", "t"}, {"visualizer", "v"}, {"equalizer", "Q"}, {"reload", "R"},
	{"browser", "B"}, {"account", "a"}, {"help", "?"}, {"quit", "q"},
}

// A custom shortcut swaps with the displaced action so every command remains
// reachable. Editing text and the exit chord are never remapped.
func keyBindings(cfg map[string]string) map[string]string {
	keys := map[string]string{}
	for _, a := range actions {
		keys[a.key] = a.key
	}
	for _, a := range actions {
		key := cfg["keys."+a.name]
		if key == "space" {
			key = " "
		}
		if len([]rune(key)) != 1 || strings.Contains("jkhl0P", key) {
			continue
		}
		for k, cmd := range keys {
			if cmd == a.key {
				old, ok := keys[key]
				if ok {
					keys[k] = old
				} else {
					keys[k] = ""
				}
				keys[key] = cmd
				break
			}
		}
	}
	return keys
}
func (m model) boundKey(k string) string {
	if v, ok := m.bindings[k]; ok {
		return v
	}
	return k
}
func (m model) shortcut(k string) string {
	for candidate, cmd := range m.bindings {
		if cmd == k {
			return candidate
		}
	}
	return k
}
func (m model) moreKeys() string {
	rows := []string{"MORE KEYS  ·  Tab back", ""}
	for _, e := range [][2]string{{"M", "compact player"}, {"L", "fullscreen lyrics"}, {"[", "lyrics −250 ms"}, {"]", "lyrics +250 ms"}, {"d", "remove selected track"}, {"J", "move selection down"}, {"K", "move selection up"}, {"U", "resume saved queue"}, {"S", "sleep 15 / 30 / 60 min / off"}, {"H", "listening history"}, {"B", "show/hide browser"}} {
		rows = append(rows, " "+pad(m.shortcut(e[0]), 4)+e[1])
	}
	rows = append(rows, "", "SEARCH  ·  Enter opens a collection", " f favorite   l add to library   p play", " click a timed lyric to seek")
	return lipgloss.Place(m.w, m.h, lipgloss.Center, lipgloss.Center, lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(accent).Padding(0, 2).Render(strings.Join(rows, "\n")))
}
