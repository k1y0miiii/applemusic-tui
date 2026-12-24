package main

import (
	"math"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

func liveBarHeights(bands [32]float64, bars, rows int) []float64 {
	if bars <= 0 {
		return nil
	}
	heights := make([]float64, bars)
	for i := range heights {
		start := i * len(bands) / bars
		end := (i + 1) * len(bands) / bars
		if end <= start {
			end = start + 1
		}
		end = min(end, len(bands))

		var peak float64
		for _, value := range bands[start:end] {
			peak = max(peak, value)
		}
		heights[i] = min(peak*1.15, 1) * float64(max(rows, 0))
	}
	return heights
}

// peakDecay is the fall rate of the hold markers, per 30 fps frame.
const peakDecay = 0.012

// decayPeaks makes each peak follow its band up instantly and fall slowly —
// the Winamp behaviour.
func decayPeaks(peaks *[32]float64, bands [32]float64) {
	for i := range peaks {
		if bands[i] > peaks[i] {
			peaks[i] = bands[i]
			continue
		}
		peaks[i] = max(peaks[i]-peakDecay, 0)
	}
}

// waveBuckets is the resolution of the recorded waveform. Wider than any
// realistic progress bar, so a resize never loses detail.
const waveBuckets = 240

// wave records the audio level at each point of the track as it plays, so the
// progress bar can show the shape of what was already heard.
type wave struct {
	samples [waveBuckets]float64
}

// record stores level at position frac (0..1), keeping the loudest value seen
// in that bucket.
func (w *wave) record(frac, level float64) {
	i := int(frac * waveBuckets)
	i = min(max(i, 0), waveBuckets-1)
	if level > w.samples[i] {
		w.samples[i] = level
	}
}

func (w *wave) reset() { w.samples = [waveBuckets]float64{} }

// column returns the peak level for column col of a bar cols wide.
func (w *wave) column(col, cols int) float64 {
	if cols <= 0 {
		return 0
	}
	start := col * waveBuckets / cols
	end := (col + 1) * waveBuckets / cols
	end = min(max(end, start+1), waveBuckets)
	peak := 0.0
	for _, v := range w.samples[start:end] {
		peak = max(peak, v)
	}
	return peak
}

// bandsLevel is the overall loudness: the mean of all bands.
func bandsLevel(bands [32]float64) float64 {
	sum := 0.0
	for _, v := range bands {
		sum += v
	}
	return sum / float64(len(bands))
}

// bassLevel is the mean of the four lowest bands — what drives the pulse.
func bassLevel(bands [32]float64) float64 {
	sum := 0.0
	for _, v := range bands[:4] {
		sum += v
	}
	return sum / 4
}

// pulseAmount is the current bass energy, or 0 when the pulse is switched off.
func (m model) pulseAmount() float64 {
	if !configBool(m.cfg, "visualizer.pulse", true) || !m.st.Playing {
		return 0
	}
	return bassLevel(m.vizBands)
}

func (m model) pulsedAccent() lipgloss.Color { return pulse(accent, m.pulseAmount()) }

// simulatedBands is the fallback animation, moved out of vizPanel so the peak
// markers and the waveform see the same values in live and simulated modes.
func simulatedBands(t float64, playing bool) [32]float64 {
	var bands [32]float64
	for i := range bands {
		x := t*1.35 + float64(i)*0.55
		a := 0.24 + 0.62*math.Abs(math.Sin(x))*(0.5+0.5*math.Sin(t*0.43+float64(i)*1.9))
		if !playing {
			a *= 0.06 // ponytail: bars just collapse on pause, no decay animation
		}
		bands[i] = min(max(a, 0), 1)
	}
	return bands
}

// barZoneColor picks accentLo/accent/accentHi by how high up the bar area a
// row sits. Shared by the visualizer and the EQ panel so the two can't drift
// apart on this.
func barZoneColor(level float64, rows int) lipgloss.Color {
	zone := level / float64(rows)
	switch {
	case zone > 0.66:
		return accentHi
	case zone > 0.33:
		return accent
	default:
		return accentLo
	}
}

type barCellKind int

const (
	barCellEmpty barCellKind = iota
	barCellFull
	barCellPartial
	barCellPeak
)

// barPartialGlyphs is the fractional top-of-bar cell, empty to full.
var barPartialGlyphs = []rune("▁▂▃▄▅▆▇█")

// barCellAt decides what one column draws at one row: full once its bar
// height reaches this row's level (counting rows from the bottom of the bar
// area), a fractional glyph for the row the bar's top lands in, a peak marker
// above that if one is tracked and lands here, otherwise empty. Shared by the
// visualizer and the EQ panel.
func barCellAt(height, level, peak float64, hasPeak bool) (kind barCellKind, glyph rune) {
	switch {
	case height >= level:
		return barCellFull, 0
	case height > level-1:
		return barCellPartial, barPartialGlyphs[min(7, int((height-level+1)*8))]
	case hasPeak && peak > level-1 && peak <= level:
		return barCellPeak, 0
	default:
		return barCellEmpty, 0
	}
}

func (m model) vizPanel(w, h int) string {
	switch m.vizMode {
	case vizTorus:
		return orbPanel(w, h-1, m.orbSpin, m.orbWobble, m.vizBands)
	case vizSphere:
		return spherePanel(w, h-1, m.orbSpin, m.orbWobble, m.orbKick, m.vizBands)
	}
	rows, bars := h-1, max(1, w/3)
	heights := liveBarHeights(m.vizBands, bars, rows)
	var peaks []float64
	if configBool(m.cfg, "visualizer.peaks", true) {
		peaks = liveBarHeights(m.vizPeaks, bars, rows)
	}
	var b strings.Builder
	for r := 0; r < rows; r++ {
		level := float64(rows - r)
		st := lipgloss.NewStyle().Foreground(barZoneColor(level, rows))
		markSt := lipgloss.NewStyle().Foreground(fgDim)
		var row strings.Builder
		for i := 0; i < bars; i++ {
			peak := 0.0
			if peaks != nil {
				peak = peaks[i]
			}
			switch kind, glyph := barCellAt(heights[i], level, peak, peaks != nil); kind {
			case barCellFull:
				row.WriteString(st.Render("██"))
			case barCellPartial:
				c := string(glyph)
				row.WriteString(st.Render(c + c))
			case barCellPeak:
				row.WriteString(markSt.Render("▔▔"))
			default:
				row.WriteString("  ")
			}
			row.WriteString(" ")
		}
		b.WriteString(pad(" "+row.String(), w) + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}
