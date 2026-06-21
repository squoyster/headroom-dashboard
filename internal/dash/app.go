// Package dash implements the terminal dashboard application for the
// Headroom proxy. It polls the proxy control endpoints on a fixed cadence
// and renders a dense, colourful tview UI.
package dash

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"sort"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/squoyster/headroom-dashboard/internal/headroom"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// Defaults — overridable via the App builder.
const (
	DefaultEndpoint = "http://127.0.0.1:8787"
	DefaultInterval = 1 * time.Second
	DefaultTimeout  = 3 * time.Second
)

// App wires together the tview application, the headroom client, and the
// polling loop.
type App struct {
	endpoint string
	interval atomic.Int64 // poll interval in nanoseconds
	timeout  time.Duration
	client   atomic.Pointer[headroom.Client]
	refresh  chan struct{} // cap-1 signal: 'r' asks poll loop to fire now

	app *tview.Application

	// widgets
	header        *tview.TextView
	savings       *tview.TextView
	cost          *tview.TextView
	tokenflow     *tview.TextView
	requests      *tview.TextView
	latency       *tview.TextView
	compression   *tview.TextView
	prefix        *tview.TextView
	health        *tview.TextView
	history       *tview.TextView
	recent        *tview.Table
	footer        *tview.TextView
	help          *tview.Modal
	pages         *tview.Pages
	helpVisible   bool

	// poll-owned state. The poll goroutine is the sole writer; the UI
	// goroutine never reads these directly — it receives snapshot copies
	// via the QueueUpdateDraw closure.
	lastPoll      atomic.Int64 // unix nano of last successful poll
	errCount      atomic.Int64
	latencySeries []float64 // rolling latency samples for the sparkline
	savedSeries   []float64 // rolling saved-tokens-per-sample
}

// New constructs an App with the given endpoint and poll interval.
func New(endpoint string, interval, timeout time.Duration) *App {
	if endpoint == "" {
		endpoint = DefaultEndpoint
	}
	if interval <= 0 {
		interval = DefaultInterval
	}
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	a := &App{
		endpoint: endpoint,
		timeout:  timeout,
		refresh:  make(chan struct{}, 1),
	}
	a.interval.Store(int64(interval))
	a.client.Store(headroom.New(endpoint, timeout))
	return a
}

// Run starts the dashboard. It blocks until the user quits.
func (a *App) Run(ctx context.Context) error {
	a.build()
	pollerCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	go a.poll(pollerCtx)

	// Deadlock-immune exit. Typed Ctrl+C hits the KeyCtrlC case in
	// captureInput below; external `kill -INT`/SIGTERM lands here. Both
	// route through exit(), which tries graceful Stop() (screen.Fini()
	// restores terminal raw mode even if the event loop is parked) and
	// force-exits after a grace window. If a future bug wedges the UI
	// goroutine, typed Ctrl+C can't help — only an external signal does —
	// but at least the terminal is always restored.
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigCh
		a.exit(130)
	}()

	a.app.SetInputCapture(a.captureInput)
	return a.app.Run()
}

// exit attempts graceful Stop then force-exits after a grace window. Safe
// from any goroutine; never returns. Waits for screen.Fini() to restore the
// terminal before os.Exit, since Go has no atexit and os.Exit skips defers.
func (a *App) exit(code int) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		// ponytail: ignore panic if screen already finalised
		defer func() { recover() }()
		a.app.Stop()
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
	os.Exit(code)
}

// build constructs the full widget tree once.
func (a *App) build() {
	a.app = tview.NewApplication()
	a.app.EnableMouse(true)

	newPanel := func(title string) *tview.TextView {
		tv := tview.NewTextView()
		tv.SetDynamicColors(true)
		tv.SetWrap(false)
		tv.SetBorder(true).SetTitle(" " + title + " ").SetTitleAlign(tview.AlignLeft)
		tv.SetBorderPadding(0, 0, 1, 1)
		return tv
	}

	a.header = tview.NewTextView()
	a.header.SetDynamicColors(true)
	a.header.SetWrap(false)

	a.savings = newPanel("TOKEN SAVINGS")
	a.cost = newPanel("COST SAVINGS")
	a.tokenflow = newPanel("TOKEN FLOW")
	a.requests = newPanel("REQUESTS")
	a.latency = newPanel("LATENCY")
	a.compression = newPanel("COMPRESSION")
	a.prefix = newPanel("PREFIX CACHE")
	a.health = newPanel("HEALTH / RUNTIME")
	a.history = newPanel("HISTORY")

	a.recent = tview.NewTable()
	a.recent.SetBorder(true).SetTitle(" RECENT REQUESTS ").SetTitleAlign(tview.AlignLeft)
	a.recent.SetSelectable(true, false)

	a.footer = tview.NewTextView()
	a.footer.SetDynamicColors(true)
	a.footer.SetWrap(false)

	leftCol := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(a.savings, 0, 5, false).
		AddItem(a.tokenflow, 0, 4, false).
		AddItem(a.latency, 0, 4, false).
		AddItem(a.prefix, 0, 4, false).
		AddItem(a.history, 0, 4, false)

	rightCol := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(a.cost, 0, 4, false).
		AddItem(a.requests, 0, 5, false).
		AddItem(a.compression, 0, 5, false).
		AddItem(a.health, 0, 6, false).
		AddItem(a.recent, 0, 6, true)

	body := tview.NewFlex().
		AddItem(leftCol, 0, 1, false).
		AddItem(rightCol, 0, 1, false)

	root := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(a.header, 2, 0, false).
		AddItem(body, 0, 1, false).
		AddItem(a.footer, 1, 0, false)

	a.pages = tview.NewPages().AddPage("main", root, true, true)

	a.help = tview.NewModal().
		SetText(helpText()).
		SetBackgroundColor(tcell.ColorBlack).
		AddButtons([]string{"Close"}).
		SetDoneFunc(func(buttonIndex int, buttonLabel string) {
			a.pages.HidePage(helpModalPage)
			a.helpVisible = false
		})
	// Modal.SetBackgroundColor only sets the inner form+frame; the outer Box
	// keeps Styles.ContrastBackgroundColor (bright blue). Match the app bg.
	a.help.Box.SetBackgroundColor(tcell.ColorBlack)
	a.pages.AddPage("help", a.help, true, false)

	a.app.SetRoot(a.pages, true)

	// initial render before first poll so the screen isn't blank.
	a.renderInitial()
}

const helpModalPage = "help"

func helpText() string {
	rows := []struct{ key, desc string }{
		{"q / Ctrl+C", "quit"},
		{"r", "force refresh now"},
		{"< / >", "decrease / increase interval"},
		{"e", "edit endpoint (then Enter)"},
		{"? / h", "toggle this help"},
		{"Tab", "cycle focus between panels"},
		{"↑↓ / PgUp", "scroll focused panel"},
	}
	// Modal centers each line independently. Pad both columns to fixed
	// widths so every line is the same length — centering then shifts
	// them all equally, preserving column alignment. Equivalent to
	// left-align within the centered block.
	keyW, descW := 0, 0
	for _, r := range rows {
		if kw := len([]rune(r.key)); kw > keyW {
			keyW = kw
		}
		if dw := len([]rune(r.desc)); dw > descW {
			descW = dw
		}
	}
	var b strings.Builder
	b.WriteString("[::b]headroom-dashboard — keys[-::-]\n\n")
	for _, r := range rows {
		kw := len([]rune(r.key))
		dw := len([]rune(r.desc))
		fmt.Fprintf(&b, " [green]%s%s[-]  %s%s\n",
			r.key, strings.Repeat(" ", keyW-kw),
			r.desc, strings.Repeat(" ", descW-dw))
	}
	return b.String()
}

// renderInitial paints placeholder content before the first poll completes.
func (a *App) renderInitial() {
	a.header.SetText(fmt.Sprintf(" [yellow::b]headroom-dashboard[-::-]  connecting to %s …", a.endpoint))
	a.footer.SetText(a.footerText())
}

func (a *App) footerText() string {
	interval := a.loadInterval()
	last := time.Unix(0, a.lastPoll.Load())
	lastStr := "—"
	if !last.IsZero() {
		lastStr = last.Format("15:04:05")
	}
	errN := a.errCount.Load()
	errStr := ""
	if errN > 0 {
		errStr = fmt.Sprintf(" [red]errs:%d[-]", errN)
	}
	return fmt.Sprintf(" [gray]%s[-]  interval [cyan]%s[-]  last [gray]%s[-]%s  [gray]%s[-]",
		a.endpoint, interval, lastStr, errStr,
		"[green]q[-]uit  [green]r[-]efresh  [green]</>[-] interval  [green]e[-] endpoint  [green]?[-]help")
}

// captureInput handles global keys. Returns the event if it should propagate.
func (a *App) captureInput(event *tcell.EventKey) *tcell.EventKey {
	// Help overlay takes priority.
	if a.helpVisible {
		if event.Key() == tcell.KeyESC || event.Rune() == '?' || event.Rune() == 'h' || event.Rune() == 'q' {
			a.pages.HidePage(helpModalPage)
			a.helpVisible = false
			return nil
		}
		return event
	}
	switch event.Key() {
	case tcell.KeyCtrlC:
		a.exit(130)
		return nil
	}
	switch event.Rune() {
	case 'q':
		a.app.Stop()
		return nil
	case 'r':
		// Non-blocking signal to the poll loop. Drops if a refresh is
		// already pending — the cap-1 channel coalesces multiple presses.
		select {
		case a.refresh <- struct{}{}:
		default:
		}
		return nil
	case '.', '>':
		a.adjustInterval(time.Second / 2)
		return nil
	case ',', '<':
		a.adjustInterval(-time.Second / 2)
		return nil
	case '?', 'h':
		a.pages.ShowPage(helpModalPage)
		a.helpVisible = true
		return nil
	case 'e':
		a.promptEndpoint()
		return nil
	}
	return event
}

func (a *App) adjustInterval(delta time.Duration) {
	next := a.loadInterval() + delta
	if next < 500*time.Millisecond {
		next = 500 * time.Millisecond
	}
	if next > 30*time.Second {
		next = 30 * time.Second
	}
	a.setInterval(next)
	// captureInput runs on the UI goroutine; QueueUpdateDraw would deadlock it.
	a.footer.SetText(a.footerText())
}

func (a *App) promptEndpoint() {
	input := tview.NewInputField().
		SetLabel("Endpoint: ").
		SetFieldWidth(40).
		SetText(a.endpoint)
	input.SetBorder(true).SetTitle(" Switch endpoint (Enter=apply, Esc=cancel) ")
	form := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(nil, 0, 1, false).
		AddItem(tview.NewFlex().SetDirection(tview.FlexColumn).
			AddItem(nil, 0, 1, false).
			AddItem(input, 0, 1, true).
			AddItem(nil, 0, 1, false), 3, 0, true).
		AddItem(nil, 0, 1, false)
	a.pages.AddPage("endpoint", form, true, true)
	a.app.SetFocus(input)
	input.SetDoneFunc(func(key tcell.Key) {
		switch key {
		case tcell.KeyEnter:
			v := strings.TrimSpace(input.GetText())
			if v != "" {
				a.endpoint = v
				a.client.Store(headroom.New(v, a.timeout))
			}
			fallthrough
		case tcell.KeyEsc:
			a.pages.RemovePage("endpoint")
			a.app.SetFocus(a.pages)
		}
	})
}

// poll runs the periodic fetch + render loop until ctx is cancelled.
func (a *App) poll(ctx context.Context) {
	// immediate first poll
	a.pollOnce(ctx)
	for {
		// Honour live interval changes by sleeping the current interval.
		// 'r' key signals refresh for an immediate tick.
		interval := a.loadInterval()
		select {
		case <-ctx.Done():
			return
		case <-a.refresh:
			// drain any pending signals, then fall through to pollOnce.
		case <-time.After(interval):
		}
		a.pollOnce(ctx)
	}
}

// loadInterval returns the current poll interval. Lock-free: interval is an
// atomic written only from the UI goroutine and read here from the poll loop.
func (a *App) loadInterval() time.Duration {
	return time.Duration(a.interval.Load())
}

// setInterval stores the poll interval atomically.
func (a *App) setInterval(d time.Duration) { a.interval.Store(int64(d)) }

// pollOnce fetches a snapshot and queues a redraw. The poll goroutine is the
// sole writer to the rolling series; render receives immutable copies via the
// QueueUpdateDraw closure, so no lock is needed anywhere on the UI path.
func (a *App) pollOnce(ctx context.Context) {
	start := time.Now()
	snap := a.client.Load().Fetch(ctx)
	elapsed := time.Since(start)

	if snap.Stats != nil {
		a.lastPoll.Store(time.Now().UnixNano())
		a.errCount.Store(0)
	} else if snap.Err != nil {
		a.errCount.Add(1)
	}
	// Update rolling series (poll goroutine is sole writer).
	if snap.Stats != nil {
		lv := snap.Stats.Latency.AverageMS
		if lv == 0 && snap.Stats.Latency.TotalRequests == 0 {
			// nothing new this tick; append elapsed proxy round-trip instead
			lv = float64(elapsed.Milliseconds())
		}
		a.latencySeries = appendRolling(a.latencySeries, lv, 80)
		savedDelta := float64(snap.Stats.Tokens.Saved)
		a.savedSeries = appendRolling(a.savedSeries, savedDelta, 80)
	}
	// Snapshot the series by value so the UI closure is lock-free.
	latencySnap := append([]float64(nil), a.latencySeries...)
	savedSnap := append([]float64(nil), a.savedSeries...)

	a.app.QueueUpdateDraw(func() {
		a.render(snap, latencySnap, savedSnap)
	})
}

func appendRolling(s []float64, v float64, cap int) []float64 {
	s = append(s, v)
	if len(s) > cap {
		s = s[len(s)-cap:]
	}
	return s
}

// render repaints every panel from an immutable snapshot. Runs on the UI
// goroutine via QueueUpdateDraw; no locks — all data is passed by value.
func (a *App) render(snap headroom.Snapshot, latency, saved []float64) {
	a.renderHeader(snap)
	a.renderSavings(snap)
	a.renderCost(snap)
	a.renderTokenFlow(snap, saved)
	a.renderRequests(snap)
	a.renderLatency(snap, latency)
	a.renderCompression(snap)
	a.renderPrefix(snap)
	a.renderHealth(snap)
	a.renderHistory(snap)
	a.renderRecent(snap)
	a.footer.SetText(a.footerText())
}

// ---------------------------------------------------------------------------
// panel renderers
// ---------------------------------------------------------------------------

func (a *App) renderHeader(snap headroom.Snapshot) {
	var b strings.Builder
	b.WriteString(" [cyan::b]◣ headroom-dashboard[-::-]  ")

	statusCol, statusWord := "gray", "connecting…"
	version := ""
	uptime := ""
	mode := ""
	primary := ""
	switch {
	case snap.Stats == nil && snap.Err != nil:
		statusCol, statusWord = "red", "DOWN"
		if strings.Contains(snap.Err.Error(), "connect") {
			statusWord = "UNREACHABLE"
		}
	case snap.Health != nil:
		statusCol, statusWord = colorForHealth(snap.Health)
		version = snap.Health.Version
		uptime = HumanDuration(snap.Health.UptimeSec)
		mode = firstNonEmpty(snap.Stats.Summary.Mode, "—")
		primary = firstNonEmpty(snap.Stats.Summary.PrimaryModel, "—")
	case snap.Stats != nil:
		statusCol, statusWord = "green", "UP"
		mode = firstNonEmpty(snap.Stats.Summary.Mode, "—")
		primary = firstNonEmpty(snap.Stats.Summary.PrimaryModel, "—")
	}

	fmt.Fprintf(&b, "status [%s::b]%s[-::-]", statusCol, statusWord)
	if version != "" {
		fmt.Fprintf(&b, "  [gray]v%s[-]", version)
	}
	if uptime != "" {
		fmt.Fprintf(&b, "  [gray]up %s[-]", uptime)
	}
	b.WriteString("\n ")
	fmt.Fprintf(&b, "[gray]endpoint[-] %s  ", a.endpoint)
	if mode != "" {
		fmt.Fprintf(&b, "[gray]mode[-] [yellow]%s[-]  ", mode)
	}
	if primary != "" {
		fmt.Fprintf(&b, "[gray]model[-] [white]%s[-]", truncModel(primary))
	}
	// active in-flight requests if available.
	if snap.Stats != nil {
		active := snap.Stats.ProxyIn.Active
		if active > 0 {
			fmt.Fprintf(&b, "  [gray]active[-] [%s]%d[-]", activeColor(active), active)
		}
	}
	a.header.SetText(b.String())
}

func activeColor(n int64) string {
	switch {
	case n >= 8:
		return "red"
	case n >= 3:
		return "yellow"
	default:
		return "green"
	}
}

func (a *App) renderSavings(snap headroom.Snapshot) {
	s := snap.Stats
	width := innerWidth(a.savings, 16)
	var b strings.Builder
	if s == nil {
		b.WriteString(dimLine("awaiting /stats…", width+2))
		a.savings.SetText(b.String())
		return
	}

	tk := s.Tokens
	pct := tk.AllLayersSavingsPercent
	if pct == 0 {
		pct = tk.SavingsPercent
	}
	mainCol := ColorForPct(pct)

	// Headline number.
	b.WriteString("\n")
	fmt.Fprintf(&b, " [gray]saved[-] [%s::b]%s[-::-] [gray]tokens[-]\n",
		mainCol, HumanTokens(tk.AllLayersSaved+tk.Saved))
	fmt.Fprintf(&b, " %s\n", colorBar("green", BarShaded(pct, width)))
	fmt.Fprintf(&b, " [gray]all-layers[-] [%s::b]%s[-::-]\n\n",
		mainCol, HumanPct(pct))

	// Layered breakdown — each is its own bar, normalised to the largest.
	layers := []struct {
		name string
		val  int64
		col  string
	}{
		{"proxy", tk.ProxyCompressionSaved, "green"},
		{"cli flt", tk.CLIFilteringSaved, "cyan"},
		{"rtk", tk.RTKSaved, "blue"},
		{"lean-ctx", tk.LeanCtxSaved, "magenta"},
	}
	maxLayer := int64(1)
	for _, l := range layers {
		if l.val > maxLayer {
			maxLayer = l.val
		}
	}
	for _, l := range layers {
		p := float64(l.val) / float64(maxLayer) * 100
		fmt.Fprintf(&b, " [gray]%s[-] %s [gray]%s[-]\n",
			PadRight(l.name, 8),
			"["+l.col+"]"+BarShaded(p, width-18)+"[-]",
			HumanTokens(l.val))
	}

	b.WriteString("\n")
	// Before/after totals.
	fmt.Fprintf(&b, " [gray]before[-] [white]%s[-]  [gray]after[-] [white]%s[-]\n",
		HumanTokens(tk.TotalBefore), HumanTokens(tk.TotalBefore-tk.AllLayersSaved))
	// Session from history if available.
	if snap.History != nil && snap.History.DisplaySession != (headroom.HistoryBucket{}) {
		ds := snap.History.DisplaySession
		fmt.Fprintf(&b, " [gray]session[-] [cyan]%s[-] reqs  [green]%s[-] saved",
			HumanTokens(ds.Requests), HumanTokens(ds.TokensSaved))
		if ds.SavingsPct > 0 {
			fmt.Fprintf(&b, "  [%s]%s[-]", ColorForPct(ds.SavingsPct), HumanPct(ds.SavingsPct))
		}
	}
	a.savings.SetText(b.String())
}

func (a *App) renderCost(snap headroom.Snapshot) {
	s := snap.Stats
	width := innerWidth(a.cost, 14)
	var b strings.Builder
	if s == nil {
		b.WriteString(dimLine("awaiting /stats…", width+2))
		a.cost.SetText(b.String())
		return
	}
	c := s.Cost
	sc := s.Summary.Cost
	saved := sc.TotalSavedUSD
	if saved == 0 {
		saved = c.SavingsUSD
	}
	total := sc.WithoutHeadroomUSD
	if total == 0 {
		total = c.TotalInputCostUSD
	}
	pct := 0.0
	if total > 0 {
		pct = saved / total * 100
	}
	col := ColorForPct(pct)
	b.WriteString("\n")
	fmt.Fprintf(&b, " [gray]saved[-] [%s::b]%s[-::-] [gray](of %s)[-]\n",
		col, HumanUSD(saved), HumanUSD(total))
	fmt.Fprintf(&b, " %s\n\n", colorBar(col, BarShaded(pct, width)))

	fmt.Fprintf(&b, " [gray]with[-]    [white]%s[-]\n", HumanUSD(sc.WithHeadroomUSD))
	fmt.Fprintf(&b, " [gray]without[-] [white]%s[-]\n\n", HumanUSD(sc.WithoutHeadroomUSD))

	fmt.Fprintf(&b, " [green]compression[-] %s\n", HumanUSD(sc.CompressionSavingsUSD))
	fmt.Fprintf(&b, " [blue]cache[-]         %s\n", HumanUSD(sc.CacheSavingsUSD))

	// savings history sparkline if present
	if snap.History != nil && len(snap.History.RecentHistory) > 0 {
		vals := make([]float64, 0, len(snap.History.RecentHistory))
		for _, p := range snap.History.RecentHistory {
			vals = append(vals, p.SavingsUSD)
		}
		b.WriteString("\n [gray]$ over time[-]\n ")
		b.WriteString("[green]" + Sparkline(vals, width) + "[-]\n")
	}
	a.cost.SetText(b.String())
}

func (a *App) renderTokenFlow(snap headroom.Snapshot, saved []float64) {
	s := snap.Stats
	width := innerWidth(a.tokenflow, 14)
	var b strings.Builder
	if s == nil {
		b.WriteString(dimLine("awaiting /stats…", width+2))
		a.tokenflow.SetText(b.String())
		return
	}
	tk := s.Tokens
	rows := []struct {
		name string
		in   int64
		out  int64
		col  string
	}{
		{"served", tk.Input, tk.Output, "cyan"},
		{"saved", tk.Saved, 0, "green"},
	}
	maxIn := int64(1)
	for _, r := range rows {
		if r.in > maxIn {
			maxIn = r.in
		}
	}
	b.WriteString("\n")
	for _, r := range rows {
		p := float64(r.in) / float64(maxIn) * 100
		fmt.Fprintf(&b, " [gray]%s[-] %s [gray]%s[-]\n",
			PadRight(r.name, 7),
			"["+r.col+"]"+BarShaded(p, width-22)+"[-]",
			HumanTokens(r.in))
	}
	b.WriteString("\n")
	// Save rate sparkline from rolling samples.
	fmt.Fprintf(&b, " [gray]saved / tick[-]\n ")
	if len(saved) > 1 {
		b.WriteString("[green]" + Sparkline(saved, width) + "[-]")
	} else {
		b.WriteString(strings.Repeat(" ", width))
	}
	a.tokenflow.SetText(b.String())
}

func (a *App) renderRequests(snap headroom.Snapshot) {
	s := snap.Stats
	width := innerWidth(a.requests, 14)
	var b strings.Builder
	if s == nil {
		b.WriteString(dimLine("awaiting /stats…", width+2))
		a.requests.SetText(b.String())
		return
	}
	r := s.Requests
	b.WriteString("\n")
	fmt.Fprintf(&b, " [gray]total[-]   [white::b]%s[-::-]   [green]cached[-] %s   [red]fail[-] %s   [yellow]rl[-] %s\n\n",
		HumanTokens(r.Total), HumanTokens(r.Cached), HumanTokens(r.Failed), HumanTokens(r.RateLimited))

	writeDist := func(title string, m map[string]int64, defCol string) {
		if len(m) == 0 {
			return
		}
		type kv struct {
			k string
			v int64
		}
		entries := make([]kv, 0, len(m))
		for k, v := range m {
			entries = append(entries, kv{k, v})
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].v > entries[j].v })
		maxv := entries[0].v
		if maxv == 0 {
			maxv = 1
		}
		fmt.Fprintf(&b, " [gray::b]%s[-::-]\n", strings.ToUpper(title))
		for i, e := range entries {
			if i >= 6 {
				break
			}
			p := float64(e.v) / float64(maxv) * 100
			fmt.Fprintf(&b, " %s %s [gray]%s[-]\n",
				PadRight(truncModel(e.k), 16),
				"["+defCol+"]"+BarShaded(p, width-28)+"[-]",
				HumanTokens(e.v))
		}
		b.WriteString("\n")
	}
	writeDist("by provider", r.ByProvider, "cyan")
	writeDist("by model", r.ByModel, "yellow")
	if len(r.ByStack) > 0 {
		writeDist("by stack", r.ByStack, "magenta")
	}
	a.requests.SetText(b.String())
}

func (a *App) renderLatency(snap headroom.Snapshot, latency []float64) {
	s := snap.Stats
	width := innerWidth(a.latency, 14)
	var b strings.Builder
	if s == nil {
		b.WriteString(dimLine("awaiting /stats…", width+2))
		a.latency.SetText(b.String())
		return
	}
	triad := func(label string, l headroom.Latency, col string) {
		fmt.Fprintf(&b, " [gray]%s[-] [%s]avg[-] %s  [gray]min[-] %s  [gray]max[-] %s\n",
			PadRight(label, 8), col, HumanMS(l.AverageMS), HumanMS(l.MinMS), HumanMS(l.MaxMS))
	}
	b.WriteString("\n")
	triad("e2e", s.Latency, "cyan")
	triad("ttfb", s.TTFB, "yellow")
	triad("overhd", s.Overhead, "magenta")
	b.WriteString("\n")
	// proxy round-trip latency sparkline.
	fmt.Fprintf(&b, " [gray]latency / tick[-]\n ")
	if len(latency) > 1 {
		b.WriteString("[cyan]" + Sparkline(latency, width) + "[-]")
	} else {
		b.WriteString(strings.Repeat(" ", width))
	}
	a.latency.SetText(b.String())
}

func (a *App) renderCompression(snap headroom.Snapshot) {
	s := snap.Stats
	width := innerWidth(a.compression, 14)
	var b strings.Builder
	if s == nil {
		b.WriteString(dimLine("awaiting /stats…", width+2))
		a.compression.SetText(b.String())
		return
	}
	sc := s.Summary.Compression
	b.WriteString("\n")
	avgCol := ColorForPct(sc.AvgCompressionPct)
	bestCol := ColorForPct(sc.BestCompressionPct)
	fmt.Fprintf(&b, " [gray]mode[-] [yellow]%s[-]  [gray]reqs[-] [white]%s[-]\n\n",
		firstNonEmpty(s.CompCache.Mode, s.Summary.Mode), HumanTokens(sc.RequestsCompressed))

	fmt.Fprintf(&b, " [gray]avg crush[-] %s [%s::b]%s[-::-]\n",
		colorBar(avgCol, BarShaded(sc.AvgCompressionPct, width-18)), avgCol, HumanPct(sc.AvgCompressionPct))
	fmt.Fprintf(&b, " [gray]best crush[-] %s [%s::b]%s[-::-]\n\n",
		colorBar(bestCol, BarShaded(sc.BestCompressionPct, width-20)), bestCol, HumanPct(sc.BestCompressionPct))

	if sc.BestDetail != "" {
		fmt.Fprintf(&b, " [gray]best[-] %s\n\n", trunc(sc.BestDetail, width+4))
	}

	// CCR cache.
	cc := s.CompCache
	fmt.Fprintf(&b, " [gray]ccr[-] %s/%s  [gray]hits[-] %s  [gray]cached[-] %s tok\n\n",
		HumanTokens(cc.CCREntries), HumanTokens(cc.CCRMaxEntries),
		HumanTokens(cc.CCRRetrievals), HumanTokens(cc.CompressedTokensCached))

	// MCP / context tool line.
	ct := s.Context
	toolTag := "[gray]off[-]"
	if ct.Available {
		toolTag = "[green]on[-]"
	}
	fmt.Fprintf(&b, " [gray]ctx-tool[-] [%s]%s[-] %s  [gray]mcp[-] [cyan]%s[-] cmp  [green]%s[-] ret\n",
		colorForTool(ct.Tool), ct.Label, toolTag,
		HumanTokens(s.MCP.Compressions), HumanTokens(s.MCP.Retrievals))
	a.compression.SetText(b.String())
}

func (a *App) renderPrefix(snap headroom.Snapshot) {
	s := snap.Stats
	width := innerWidth(a.prefix, 14)
	var b strings.Builder
	if s == nil {
		b.WriteString(dimLine("awaiting /stats…", width+2))
		a.prefix.SetText(b.String())
		return
	}
	p := s.Prefix.Totals
	b.WriteString("\n")
	hitCol := ColorForPct(p.RequestHitRate)
	fmt.Fprintf(&b, " [gray]hit-rate[-] %s [%s::b]%s[-::-]\n",
		colorBar(hitCol, BarShaded(p.RequestHitRate, width-20)), hitCol, HumanPct(p.RequestHitRate))
	if p.Requests > 0 {
		fmt.Fprintf(&b, " [gray]hits[-] %s / %s reqs\n", HumanTokens(p.HitRequests), HumanTokens(p.Requests))
	} else {
		b.WriteString(" [gray]no cache traffic yet[-]\n")
	}
	b.WriteString("\n")

	fmt.Fprintf(&b, " [blue]read[-]   %s tok\n", HumanTokens(p.CacheReadTokens))
	fmt.Fprintf(&b, " [cyan]write5m[-] %s tok  (%s)\n", HumanTokens(p.CacheWrite5MTokens), HumanTokens(p.CacheWrite5MReqs))
	fmt.Fprintf(&b, " [magenta]write1h[-] %s tok  (%s)\n\n", HumanTokens(p.CacheWrite1HTokens), HumanTokens(p.CacheWrite1HReqs))

	fmt.Fprintf(&b, " [green]saved[-]  %s\n", HumanUSD(p.NetSavingsUSD))
	if p.BustCount > 0 {
		fmt.Fprintf(&b, " [red]busts[-]  %s  (%s tok lost)\n", HumanTokens(p.BustCount), HumanTokens(p.BustWriteTokens))
	}
	fz := s.Prefix.Freeze
	if fz.BustsAvoided > 0 || fz.TokensPreserved > 0 {
		fmt.Fprintf(&b, " [yellow]freeze[-] avoided %s busts, %s tok kept\n",
			HumanTokens(fz.BustsAvoided), HumanTokens(fz.TokensPreserved))
	}
	a.prefix.SetText(b.String())
}

func (a *App) renderHealth(snap headroom.Snapshot) {
	width := innerWidth(a.health, 14)
	var b strings.Builder
	if snap.Health == nil {
		b.WriteString(dimLine("awaiting /health…", width+2))
		a.health.SetText(b.String())
		return
	}
	h := snap.Health
	b.WriteString("\n")
	// checks grid
	checks := []string{"startup", "http_client", "cache", "rate_limiter", "memory", "upstream"}
	cols := 3
	for i, name := range checks {
		c, ok := h.Checks[name]
		mark := "[gray]?[-]"
		if ok {
			switch {
			case c.Ready && c.Status == "healthy":
				mark = "[green]●[-]"
			case c.Ready:
				mark = "[yellow]●[-]"
			default:
				mark = "[red]●[-]"
			}
		}
		fmt.Fprintf(&b, " %s [gray]%s[-]", mark, PadRight(name, 12))
		if (i+1)%cols == 0 {
			b.WriteString("\n")
		}
	}
	if len(checks)%cols != 0 {
		b.WriteString("\n")
	}
	b.WriteString("\n")

	// runtime: compression executor + concurrency
	rt := h.Runtime
	exec := rt.CompressionExecutor
	fmt.Fprintf(&b, " [gray]concurrency[-] [white]%d[-] (%s)\n",
		rt.AnthropicPreUpstream.ResolvedConcurrency, rt.AnthropicPreUpstream.Source)
	queueCol := "green"
	if exec.Queued > 0 {
		queueCol = "yellow"
	}
	if exec.Queued >= exec.MaxWorkers/2 {
		queueCol = "red"
	}
	fmt.Fprintf(&b, " [gray]compressor[-] [%s]%d[-] queued / %d running (max %d)\n",
		queueCol, exec.Queued, exec.Running, exec.MaxWorkers)
	if rt.WebSocketSessions.ActiveSessions > 0 {
		fmt.Fprintf(&b, " [gray]ws[-] %d sessions / %d relays\n",
			rt.WebSocketSessions.ActiveSessions, rt.WebSocketSessions.ActiveRelayTasks)
	}
	b.WriteString("\n")

	// config highlights
	cfg := h.Config
	flags := []struct {
		on  bool
		txt string
	}{
		{cfg.Optimize, "optimize"},
		{cfg.Cache, "cache"},
		{cfg.Memory, "memory"},
		{cfg.RateLimit, "rate-limit"},
		{cfg.Learn, "learn"},
		{cfg.CodeGraph, "code-graph"},
	}
	for _, f := range flags {
		if f.on {
			fmt.Fprintf(&b, " [green]●[-][gray]%s[-]  ", f.txt)
		} else {
			fmt.Fprintf(&b, " [red]○[-][gray]%s[-]  ", f.txt)
		}
	}
	b.WriteString("\n")
	fmt.Fprintf(&b, " [gray]backend[-] [white]%s[-]  [gray]crush≥[-] [white]%d[-] tok  [gray]max-items[-] [white]%d[-]\n",
		cfg.Backend, cfg.MinTokensToCrush, cfg.MaxItemsAfterCrush)
	if cfg.TargetSavingsPct != nil {
		fmt.Fprintf(&b, " [gray]target[-] [yellow]%.0f%%[-] savings\n", *cfg.TargetSavingsPct)
	}
	if h.RustCore == "loaded" {
		fmt.Fprintf(&b, " [green]rust core loaded[-]\n")
	}
	a.health.SetText(b.String())
}

func (a *App) renderHistory(snap headroom.Snapshot) {
	width := innerWidth(a.history, 14)
	var b strings.Builder
	if snap.History == nil {
		b.WriteString(dimLine("awaiting /stats-history…", width+2))
		a.history.SetText(b.String())
		return
	}
	h := snap.History
	b.WriteString("\n")
	lt := h.Lifetime
	fmt.Fprintf(&b, " [gray::b]lifetime[-::-]  [green]%s[-] saved  [cyan]%s[-] reqs  [yellow]%s[-]\n",
		HumanTokens(lt.TokensSaved), HumanTokens(lt.Requests), HumanUSD(lt.CompressionSavingsUSD))
	if lt.TotalInputTokens > 0 {
		fmt.Fprintf(&b, " [gray]on %s input tokens ($%s list)[-]\n\n",
			HumanTokens(lt.TotalInputTokens), fmt.Sprintf("%.2f", lt.TotalInputCostUSD))
	} else {
		b.WriteString("\n")
	}

	ds := h.DisplaySession
	fmt.Fprintf(&b, " [gray::b]session[-::-] %s reqs  %s saved",
		HumanTokens(ds.Requests), HumanTokens(ds.TokensSaved))
	if ds.SavingsPct > 0 {
		fmt.Fprintf(&b, "  [%s]%s[-]", ColorForPct(ds.SavingsPct), HumanPct(ds.SavingsPct))
	}
	b.WriteString("\n")
	if ds.LastActivityAt != nil {
		fmt.Fprintf(&b, " [gray]last active[-] %s\n\n", *ds.LastActivityAt)
	} else {
		b.WriteString("\n")
	}

	// sparkline of recent history points (tokens saved).
	if len(h.RecentHistory) > 1 {
		vals := make([]float64, 0, len(h.RecentHistory))
		for _, p := range h.RecentHistory {
			vals = append(vals, float64(p.TokensSaved))
		}
		fmt.Fprintf(&b, " [gray]tokens saved over history[-]\n [green]%s[-]\n",
			Sparkline(vals, width))
	} else {
		fmt.Fprintf(&b, " [gray]no history points yet[-]\n")
	}
	a.history.SetText(b.String())
}

func (a *App) renderRecent(snap headroom.Snapshot) {
	a.recent.Clear()
	header := []string{"time", "method", "status", "model", "provider", "in", "out", "saved", "lat"}
	for i, h := range header {
		cell := tview.NewTableCell(h).
			SetTextColor(tcell.ColorGray).
			SetSelectable(false).
			SetAlign(tview.AlignLeft)
		a.recent.SetCell(0, i, cell)
	}
	var rr []headroom.RecentRequest
	if snap.Stats != nil {
		rr = snap.Stats.Recent
	}
	if len(rr) == 0 {
		cell := tview.NewTableCell("(no recent requests)").SetTextColor(tcell.ColorGray)
		a.recent.SetCell(1, 0, cell)
		return
	}
	max := 12
	if len(rr) > max {
		rr = rr[:max]
	}
	for r, req := range rr {
		row := r + 1
		statusCell := tview.NewTableCell(fmt.Sprintf("%d", req.Status)).
			SetTextColor(statusColor(req.Status))
		cells := []*tview.TableCell{
			tview.NewTableCell(trunc(req.Time, 12)),
			tview.NewTableCell(firstNonEmpty(req.Method, "—")),
			statusCell,
			tview.NewTableCell(truncModel(firstNonEmpty(req.Model, "—"))),
			tview.NewTableCell(firstNonEmpty(req.Provider, "—")),
			tview.NewTableCell(HumanTokens(req.TokensIn)),
			tview.NewTableCell(HumanTokens(req.TokensOut)),
			tview.NewTableCell(HumanTokens(req.Saved)).SetTextColor(tcell.ColorGreen),
			tview.NewTableCell(HumanMS(req.Latency)),
		}
		for c, cell := range cells {
			a.recent.SetCell(row, c, cell)
		}
	}
}

// ---------------------------------------------------------------------------
// small helpers
// ---------------------------------------------------------------------------

// innerWidth returns the writable width inside a bordered TextView, minus the
// border + left/right padding, clamped to >=min.
func innerWidth(tv *tview.TextView, min int) int {
	_, _, w, _ := tv.GetInnerRect()
	// GetInnerRect already excludes the border; we also set left/right padding 1.
	w = w - 2
	if w < min {
		w = min
	}
	return w
}

func colorBar(color, bar string) string { return "[" + color + "]" + bar + "[-]" }

func colorForHealth(h *headroom.Health) (string, string) {
	if !h.Ready {
		return "red", "NOT READY"
	}
	// any unhealthy check degrades status.
	bad := 0
	for _, c := range h.Checks {
		if c.Enabled && (!c.Ready || c.Status == "unhealthy") {
			bad++
		}
	}
	switch {
	case bad == 0:
		return "green", "HEALTHY"
	case bad <= 1:
		return "yellow", "DEGRADED"
	default:
		return "red", "UNHEALTHY"
	}
}

func colorForTool(tool string) string {
	switch strings.ToLower(tool) {
	case "rtk":
		return "blue"
	case "lean-ctx":
		return "magenta"
	default:
		return "cyan"
	}
}

func statusColor(code int) tcell.Color {
	switch {
	case code >= 200 && code < 300:
		return tcell.ColorGreen
	case code >= 300 && code < 400:
		return tcell.ColorAqua
	case code >= 400 && code < 500:
		return tcell.ColorYellow
	case code >= 500:
		return tcell.ColorRed
	default:
		return tcell.ColorGray
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		v = strings.TrimSpace(v)
		if v != "" && v != "unknown" && v != "null" {
			return v
		}
	}
	return "—"
}

func trunc(s string, n int) string {
	if len([]rune(s)) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}

func truncModel(s string) string {
	// strip common vendor prefixes and long hashes.
	s = strings.TrimSpace(s)
	for _, p := range []string{"anthropic/", "claude-", "openai/", "gpt-"} {
		// keep readable short forms; don't strip prefixes to avoid ambiguity.
		_ = p
	}
	return trunc(s, 22)
}

func dimLine(s string, width int) string {
	return "\n [gray]" + PadRight(s, width) + "[-]"
}
