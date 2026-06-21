package dash

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// ---- numeric formatting ----------------------------------------------------

// HumanTokens formats a token count with k/M/G suffixes and thin separators
// stripped for terminal density (e.g. 1.2M, 845k, 12).
func HumanTokens(n int64) string {
	if n == 0 {
		return "0"
	}
	abs := n
	sign := ""
	if abs < 0 {
		abs = -abs
		sign = "-"
	}
	switch {
	case abs >= 1_000_000_000:
		return fmt.Sprintf("%s%.2fB", sign, float64(abs)/1e9)
	case abs >= 1_000_000:
		return fmt.Sprintf("%s%.2fM", sign, float64(abs)/1e6)
	case abs >= 1_000:
		return fmt.Sprintf("%s%.1fk", sign, float64(abs)/1e3)
	default:
		return fmt.Sprintf("%s%d", sign, abs)
	}
}

// HumanUSD formats a USD amount. Small values show more precision.
func HumanUSD(f float64) string {
	a := math.Abs(f)
	switch {
	case a >= 1000:
		return fmt.Sprintf("$%.0f", f)
	case a >= 100:
		return fmt.Sprintf("$%.1f", f)
	case a >= 1:
		return fmt.Sprintf("$%.2f", f)
	case a > 0:
		return fmt.Sprintf("$%.3f", f)
	default:
		return "$0.00"
	}
}

// HumanMS turns a millisecond value into a compact latency string.
func HumanMS(ms float64) string {
	if ms <= 0 {
		return "—"
	}
	if ms < 1000 {
		return fmt.Sprintf("%.0fms", ms)
	}
	s := ms / 1000
	if s < 60 {
		return fmt.Sprintf("%.2fs", s)
	}
	d := time.Duration(s*1000) * time.Millisecond
	return d.Round(time.Second).String()
}

// HumanDuration from seconds.
func HumanDuration(sec float64) string {
	if sec <= 0 {
		return "—"
	}
	d := time.Duration(sec*1000) * time.Millisecond
	d = d.Round(time.Second)
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm%ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	if d < 24*time.Hour {
		return fmt.Sprintf("%dh%dm", h, m)
	}
	return fmt.Sprintf("%dd%dh", h/24, h%24)
}

// HumanPct renders a percentage; pct is already 0..100.
func HumanPct(pct float64) string {
	return fmt.Sprintf("%.1f%%", pct)
}

// PadRight pads s to width with spaces, truncating with an ellipsis if longer.
func PadRight(s string, width int) string {
	w := runeWidth(s)
	if w == width {
		return s
	}
	if w > width {
		// Truncate by runes.
		runes := []rune(s)
		if width <= 1 {
			return string([]rune("…")[:width])
		}
		return string(runes[:width-1]) + "…"
	}
	return s + strings.Repeat(" ", width-w)
}

// runeWidth counts runes as width 1 (good enough for ASCII dashboard labels).
func runeWidth(s string) int {
	return len([]rune(s))
}

// ---- bars ------------------------------------------------------------------

// Block eighths, indexed 0..8 (0 = empty, 8 = full).
var blockEighths = []string{" ", "▏", "▎", "▍", "▌", "▋", "▊", "▉", "█"}

// BarShaded renders a filled/empty bar where the empty part uses a faint shade
// rather than a blank, for better visibility in dense layouts.
func BarShaded(pct float64, width int) string {
	if width <= 0 {
		return ""
	}
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	totalEighths := float64(width) * 8
	filled := pct / 100 * totalEighths
	fullBlocks := int(filled) / 8
	rem := int(filled) % 8
	var b strings.Builder
	if fullBlocks > width {
		fullBlocks = width
	}
	b.WriteString(strings.Repeat("█", fullBlocks))
	remaining := width - fullBlocks
	if rem > 0 && remaining > 0 {
		b.WriteString(blockEighths[rem])
		remaining--
	}
	if remaining > 0 {
		b.WriteString(strings.Repeat("░", remaining))
	}
	return b.String()
}

// Sparkline renders a series of non-negative values into a single row of
// block characters whose heights track the relative magnitude. width trims
// or zero-pads the result; the most recent value is on the right.
var sparkBlocks = []rune("▁▁▂▃▄▅▆▇█") // index 0..8

func Sparkline(vals []float64, width int) string {
	if len(vals) == 0 || width <= 0 {
		return strings.Repeat(" ", width)
	}
	// Keep the most recent `width` values.
	if len(vals) > width {
		vals = vals[len(vals)-width:]
	}
	maxv := 0.0
	for _, v := range vals {
		if v > maxv {
			maxv = v
		}
	}
	var b strings.Builder
	for _, v := range vals {
		if maxv <= 0 {
			b.WriteRune('▁')
			continue
		}
		idx := int(v / maxv * 8)
		if idx < 0 {
			idx = 0
		}
		if idx > 8 {
			idx = 8
		}
		b.WriteRune(sparkBlocks[idx])
	}
	// Left-pad to width so the spark stays right-aligned.
	for b.Len() < width {
		b.WriteString(" ")
	}
	// Trim if we overshot.
	r := []rune(b.String())
	if len(r) > width {
		r = r[len(r)-width:]
	}
	return string(r)
}

// ColorForPct returns a tview color tag for a 0..100 percentage, using green
// for high savings, yellow for mid, red for low.
func ColorForPct(pct float64) string {
	switch {
	case pct >= 50:
		return "green"
	case pct >= 20:
		return "yellow"
	default:
		return "red"
	}
}
