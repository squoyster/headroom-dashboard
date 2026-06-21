package dash

import (
	"testing"
	"time"

	"github.com/rivo/tview"
)

// ponytail: one tiny self-check for the non-trivial format logic. No table
// fixtures — just the smallest thing that breaks if the math drifts.

func TestHumanTokens(t *testing.T) {
	cases := map[int64]string{
		0:         "0",
		999:       "999",
		1_000:     "1.0k",
		12_345:    "12.3k",
		1_000_000: "1.00M",
		1_500_000: "1.50M",
	}
	for n, want := range cases {
		if got := HumanTokens(n); got != want {
			t.Errorf("HumanTokens(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestBarShadedBounds(t *testing.T) {
	w := 10
	empty := BarShaded(0, w)
	full := BarShaded(100, w)
	if len([]rune(empty)) != w || empty != "░░░░░░░░░░" {
		t.Errorf("BarShaded(0) = %q (runes=%d)", empty, len([]rune(empty)))
	}
	if full != "██████████" {
		t.Errorf("BarShaded(100) = %q", full)
	}
	// 50% of 10 cells = 5 full blocks + 4 shade (remainder 0).
	half := BarShaded(50, w)
	if half != "█████░░░░░" {
		t.Errorf("BarShaded(50) = %q, want █████░░░░░", half)
	}
}

func TestSparklineMonotonic(t *testing.T) {
	// Rising series must be non-decreasing in block height.
	s := Sparkline([]float64{1, 2, 3, 4}, 4)
	got := []rune(s)
	if len(got) != 4 {
		t.Fatalf("Sparkline len = %d, want 4 (%q)", len(got), s)
	}
	for i := 1; i < len(got); i++ {
		if got[i] < got[i-1] {
			t.Errorf("Sparkline not monotonic at %d: %q", i, s)
		}
	}
}

// ponytail: adjustInterval is the only non-trivial App mutation. Verify
// direction (+ grows, - shrinks) and clamp bounds — these are exactly what
// the +/- key fix got right. No tview.Application needed; footer alone is
// enough to satisfy SetText. interval is an atomic.Int64 on the struct, so
// we initialize it via Store rather than a struct literal.
func TestAdjustIntervalDirectionAndClamp(t *testing.T) {
	mk := func(start time.Duration) *App {
		a := &App{footer: tview.NewTextView()}
		a.setInterval(start)
		return a
	}

	t.Run("positive delta grows interval", func(t *testing.T) {
		a := mk(2 * time.Second)
		a.adjustInterval(500 * time.Millisecond)
		if got := a.loadInterval(); got != 2500*time.Millisecond {
			t.Errorf("got %v, want 2500ms", got)
		}
	})

	t.Run("negative delta shrinks interval", func(t *testing.T) {
		a := mk(2 * time.Second)
		a.adjustInterval(-500 * time.Millisecond)
		if got := a.loadInterval(); got != 1500*time.Millisecond {
			t.Errorf("got %v, want 1500ms", got)
		}
	})

	t.Run("lower clamp at 500ms", func(t *testing.T) {
		a := mk(600 * time.Millisecond)
		a.adjustInterval(-time.Second)
		if got := a.loadInterval(); got != 500*time.Millisecond {
			t.Errorf("got %v, want 500ms", got)
		}
	})

	t.Run("upper clamp at 30s", func(t *testing.T) {
		a := mk(29 * time.Second)
		a.adjustInterval(5 * time.Second)
		if got := a.loadInterval(); got != 30*time.Second {
			t.Errorf("got %v, want 30s", got)
		}
	})
}
