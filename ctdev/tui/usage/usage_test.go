package usage

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/ConnerTechnology/ctdev/ctdev/tui/styles"
	"github.com/ConnerTechnology/ctdev/ctdev/usage"
	"github.com/charmbracelet/x/ansi"
)

func init() {
	// The real tick waits a second; tests send tickMsg themselves.
	tick = func() tea.Cmd { return nil }
}

// fake is a provider whose next reading the test sets.
type fake struct {
	name  string
	ws    []usage.Window
	err   error
	calls int
	ctx   context.Context
}

func (f *fake) provider() usage.Provider {
	return usage.Provider{Product: f.name, Read: func(ctx context.Context) ([]usage.Window, error) {
		f.calls++
		f.ctx = ctx
		return f.ws, f.err
	}}
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

var start = time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)

func newModel(fakes ...*fake) (*Model, *clock) {
	c := &clock{t: start}
	var ps []usage.Provider
	for _, f := range fakes {
		ps = append(ps, f.provider())
	}
	return New(context.Background(), ps, c.now), c
}

// run carries out cmd the way Bubble Tea would, feeding each result back into the model.
func run(m *Model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			run(m, c)
		}
	case nil:
	default:
		_, next := m.Update(msg)
		run(m, next)
	}
}

func send(m *Model, msg tea.Msg) { _, cmd := m.Update(msg); run(m, cmd) }

func key(s string) tea.KeyPressMsg {
	switch s {
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "ctrl+c":
		return tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	}
	return tea.KeyPressMsg{Code: rune(s[0]), Text: s}
}

func view(m *Model) string { return ansi.Strip(m.View().Content) }

func weekly(pct float64, resets time.Time) usage.Window {
	return usage.Window{Period: "weekly", Percent: pct, Resets: resets}
}

func TestFirstReading(t *testing.T) {
	claude := &fake{name: "Claude", ws: []usage.Window{
		weekly(20, start.Add(4*24*time.Hour+4*time.Hour+30*time.Second)),
		{Scope: "Example Model", Period: "weekly", Percent: 3},
	}}
	m, _ := newModel(claude)
	cmd := m.Init()
	if v := view(m); !strings.Contains(v, "reading…") || strings.Contains(v, "%") {
		t.Fatalf("before the first reading, view = %q, want reading… and no percentage", v)
	}
	run(m, cmd)
	v := view(m)
	for _, want := range []string{"Claude  read just now", "weekly", "20%", "4d 4h", "Example Model weekly", "3%"} {
		if !strings.Contains(v, want) {
			t.Errorf("view lacks %q:\n%s", want, v)
		}
	}
}

func TestFailures(t *testing.T) {
	claude := &fake{name: "Claude", err: errors.New("claude is not installed")}
	gemini := &fake{name: "Gemini", ws: []usage.Window{weekly(42, time.Time{})}}
	m, c := newModel(claude, gemini)
	run(m, m.Init())

	v := view(m)
	if !strings.Contains(v, "! claude is not installed") || !strings.Contains(v, "42%") {
		t.Fatalf("a first-read failure should show its reason and leave Gemini drawn:\n%s", v)
	}
	if strings.Contains(v, "Claude  read") || strings.Contains(v, "0%") {
		t.Errorf("a provider never read shows no age and no percentage:\n%s", v)
	}

	// A later failure keeps the last reading, marked stale.
	c.t = c.t.Add(2 * time.Minute)
	gemini.err = errors.New("agy: exit status 1: Example failure\nsecond line")
	send(m, tickMsg{})
	v = view(m)
	for _, want := range []string{"Gemini  stale, read 2m ago", "! agy: exit status 1: Example failure", "42%"} {
		if !strings.Contains(v, want) {
			t.Errorf("view lacks %q:\n%s", want, v)
		}
	}
	if strings.Contains(v, "second line") {
		t.Errorf("the reason is one line:\n%s", v)
	}

	// The next good reading clears it.
	c.t = c.t.Add(time.Minute)
	gemini.err = nil
	send(m, tickMsg{})
	if v := view(m); strings.Contains(v, "stale") || strings.Contains(v, "Example failure") {
		t.Errorf("a good reading should clear the failure:\n%s", v)
	}
}

func TestResetPassed(t *testing.T) {
	claude := &fake{name: "Claude", ws: []usage.Window{weekly(64, start.Add(time.Minute))}}
	m, c := newModel(claude)
	run(m, m.Init())
	if v := view(m); !strings.Contains(v, "64%") || !strings.Contains(v, "1m") {
		t.Fatalf("before the reset, view = %q", v)
	}
	c.t = start.Add(time.Minute)
	v := view(m)
	if strings.Contains(v, "64%") || !strings.Contains(v, "reset passed, new reading pending") {
		t.Errorf("after the reset, view = %q, want the old percentage gone", v)
	}
}

func TestPercentEdges(t *testing.T) {
	tests := []struct {
		pct        float64
		want       string
		full, none bool // the bar is all used, or all empty
	}{
		{0, "0%", false, true},
		{0.4, "<1%", false, false},
		{1, "1%", false, false},
		{98.6, "99%", false, false},
		{99.6, "99%", false, false},
		{100, "100%", true, false},
	}
	for _, tt := range tests {
		m, _ := newModel(&fake{name: "Claude", ws: []usage.Window{weekly(tt.pct, time.Time{})}})
		run(m, m.Init())
		var row string
		for l := range strings.Lines(view(m)) {
			if strings.Contains(l, "weekly") {
				row = l
			}
		}
		afterBar := row[strings.LastIndexAny(row, "█░")+len("█"):]
		if got := strings.Fields(afterBar); len(got) == 0 || got[0] != tt.want {
			t.Errorf("%v%%: row %q, want %q after the bar", tt.pct, row, tt.want)
		}
		if got := strings.Contains(row, "░"); got == tt.full {
			t.Errorf("%v%%: row %q, empty cells = %v", tt.pct, row, got)
		}
		if got := strings.Contains(row, "█"); got == tt.none {
			t.Errorf("%v%%: row %q, used cells = %v", tt.pct, row, got)
		}
	}
}

func TestColorByLevel(t *testing.T) {
	styles.Enable()
	t.Cleanup(styles.Enable)
	m, _ := newModel(&fake{name: "Claude", ws: []usage.Window{
		{Scope: "a", Period: "weekly", Percent: 69},
		{Scope: "b", Period: "weekly", Percent: 70},
		{Scope: "c", Period: "weekly", Percent: 90},
	}})
	run(m, m.Init())
	green, yellow, red := "38;2;63;185;80", "38;2;210;153;34", "38;2;248;81;73"
	var rows []string
	for l := range strings.Lines(m.View().Content) {
		if strings.Contains(l, "weekly") {
			rows = append(rows, l)
		}
	}
	for i, want := range []string{green, yellow, red} {
		if i >= len(rows) || !strings.Contains(rows[i], want) {
			t.Errorf("row %d should be drawn in %s: %q", i, want, rows)
		}
	}

	styles.Disable()
	if v := m.View().Content; strings.Contains(v, "\x1b[38") || strings.Contains(v, "\x1b[48") {
		t.Errorf("styles.Disable should leave no color: %q", v)
	}
}

func TestEveryLayoutFitsTheTerminal(t *testing.T) {
	m, c := newModel(
		&fake{name: "Claude", ws: []usage.Window{
			weekly(20, start.Add(6*24*time.Hour+23*time.Hour)),
			{Scope: "Example Model With A Long Name", Period: "weekly", Percent: 99.5, Resets: start.Add(3 * time.Hour)},
			{Period: "5h", Percent: 3, Resets: start.Add(-time.Minute)},
		}},
		&fake{name: "ChatGPT", err: errors.New("codex: " + strings.Repeat("a very long reason ", 10))},
		&fake{name: "Gemini", ws: []usage.Window{{Scope: "Example Models", Period: "5h", Percent: 0.2}}},
	)
	run(m, m.Init())
	c.t = c.t.Add(2 * time.Minute)
	for i := range layouts {
		for width := 30; width <= 120; width++ {
			m.Update(tea.WindowSizeMsg{Width: width, Height: 40})
			v := view(m)
			if !strings.Contains(v, "layout: "+layouts[i].name) {
				t.Fatalf("footer should name layout %q:\n%s", layouts[i].name, v)
			}
			for l := range strings.Lines(v) {
				if w := ansi.StringWidth(strings.TrimRight(l, "\n")); w > width {
					t.Errorf("%s at %d columns: line is %d wide: %q", layouts[i].name, width, w, l)
				}
			}
		}
		send(m, key("v"))
	}
	if v := view(m); !strings.Contains(v, "layout: grouped") {
		t.Errorf("v should cycle back to grouped:\n%s", v)
	}
}

func TestNarrowLabelsKeepTheirPeriod(t *testing.T) {
	m, _ := newModel(&fake{name: "Gemini", ws: []usage.Window{
		{Scope: "Example Models", Period: "weekly", Percent: 1},
		{Scope: "Example Models", Period: "5h", Percent: 2},
	}})
	run(m, m.Init())
	m.Update(tea.WindowSizeMsg{Width: 30, Height: 20})
	v := view(m)
	for _, want := range []string{"… weekly", "… 5h"} {
		if !strings.Contains(v, want) {
			t.Errorf("view lacks %q:\n%s", want, v)
		}
	}
}

func TestSchedule(t *testing.T) {
	claude := &fake{name: "Claude", ws: []usage.Window{weekly(20, time.Time{})}}
	m, c := newModel(claude)
	run(m, m.Init())

	c.t = start.Add(59 * time.Second)
	send(m, tickMsg{})
	if claude.calls != 1 {
		t.Fatalf("read again before a minute passed: %d reads", claude.calls)
	}
	send(m, key("r"))
	if claude.calls != 2 {
		t.Fatalf("r should read now: %d reads", claude.calls)
	}

	// The Mac sleeps for ten minutes: the monotonic clock stops, so the first tick after waking
	// is the only one, and only the wall clock says how long it has been.
	c.t = start.Add(59*time.Second + 10*time.Minute)
	if v := view(m); !strings.Contains(v, "read 10m ago") {
		t.Errorf("age after the sleep, view = %q", v)
	}
	send(m, tickMsg{})
	if claude.calls != 3 {
		t.Errorf("the first tick after waking should read: %d reads", claude.calls)
	}
	if v := view(m); !strings.Contains(v, "read just now") {
		t.Errorf("after the read, view = %q", v)
	}
}

func TestBusyProviderIsNotReadTwice(t *testing.T) {
	claude := &fake{name: "Claude", ws: []usage.Window{weekly(20, time.Time{})}}
	m, c := newModel(claude)
	first := m.Init() // started, not finished
	c.t = start.Add(5 * time.Minute)
	send(m, tickMsg{})
	send(m, key("r"))
	if claude.calls != 0 {
		t.Fatalf("a busy provider was read again: %d reads", claude.calls)
	}
	run(m, first)
	if claude.calls != 1 {
		t.Errorf("reads = %d, want 1", claude.calls)
	}
}

func TestQuitCancelsReads(t *testing.T) {
	for _, k := range []string{"q", "esc", "ctrl+c"} {
		claude := &fake{name: "Claude", ws: []usage.Window{weekly(20, time.Time{})}}
		m, _ := newModel(claude)
		run(m, m.Init())
		_, cmd := m.Update(key(k))
		if cmd == nil {
			t.Fatalf("%s: no command", k)
		}
		if _, ok := cmd().(tea.QuitMsg); !ok {
			t.Errorf("%s should quit", k)
		}
		if claude.ctx.Err() == nil {
			t.Errorf("%s should cancel the reads' context", k)
		}
	}
}

func TestRenderOnce(t *testing.T) {
	v := ansi.Strip(RenderOnce([]Reading{
		{Name: "Claude", Windows: []usage.Window{weekly(20, start.Add(8*time.Minute))}},
		{Name: "ChatGPT", Err: errors.New("codex is not installed")},
	}, start, 80))
	for _, want := range []string{"Claude  read just now", "20%", "8m", "ChatGPT", "! codex is not installed"} {
		if !strings.Contains(v, want) {
			t.Errorf("view lacks %q:\n%s", want, v)
		}
	}
}

func TestEveryLayoutShowsTheReadingsAge(t *testing.T) {
	for _, width := range []int{30, 40, 80, 120} {
		claude := &fake{name: "Claude", ws: []usage.Window{weekly(20, start.Add(96*time.Hour))}}
		m, c := newModel(claude)
		run(m, m.Init())
		send(m, tea.WindowSizeMsg{Width: width})
		c.t = c.t.Add(75 * time.Minute)
		claude.err = errors.New("claude: Example failure")
		send(m, tickMsg{})
		for range layouts {
			if v := view(m); !strings.Contains(v, "stale, read 1h 15m ago") {
				t.Errorf("width %d, layout %s: stale age missing:\n%s", width, layouts[m.layout].name, v)
			}
			send(m, key("v"))
		}
	}
}

func TestOlderReadingsDoNotLowerTheBar(t *testing.T) {
	reset := start.Add(96 * time.Hour)
	gemini := &fake{name: "Gemini", ws: []usage.Window{weekly(40, reset)}}
	m, c := newModel(gemini)
	run(m, m.Init())
	read := func(w usage.Window) string {
		gemini.ws = []usage.Window{w}
		c.t = c.t.Add(time.Minute)
		send(m, tickMsg{})
		return view(m)
	}
	for _, step := range []struct {
		name string
		in   usage.Window
		want string
	}{
		{"one lower reply", weekly(15, reset.Add(time.Second)), "40%"},
		{"back to normal", weekly(41, reset), "41%"},
		{"first of several older replies", weekly(5, reset), "41%"},
		{"second", weekly(5, reset), "41%"},
		{"third", weekly(5, reset), "41%"},
		{"a new window", weekly(1, reset.Add(7*24*time.Hour)), " 1%"},
	} {
		if v := read(step.in); !strings.Contains(v, step.want) {
			t.Errorf("%s: view lacks %q:\n%s", step.name, step.want, v)
		}
	}

	// r accepts a real drop within the window, such as a redeemed reset.
	gemini.ws = []usage.Window{weekly(0, reset.Add(7*24*time.Hour))}
	send(m, key("r"))
	if v := view(m); !strings.Contains(v, " 0%") {
		t.Errorf("after r the lower reading should show:\n%s", v)
	}
}

func TestNothingToHoldUntilAndAFailedRefresh(t *testing.T) {
	reset := start.Add(96 * time.Hour)
	f := &fake{name: "Gemini", ws: []usage.Window{weekly(50, time.Time{})}}
	m, c := newModel(f)
	run(m, m.Init())
	next := func(w usage.Window, err error, msg tea.Msg) string {
		f.ws, f.err = []usage.Window{w}, err
		c.t = c.t.Add(time.Minute)
		send(m, msg)
		return view(m)
	}
	if v := next(weekly(10, time.Time{}), nil, tickMsg{}); !strings.Contains(v, "10%") {
		t.Errorf("a limit with no reset time shows as read:\n%s", v)
	}
	next(weekly(40, reset), nil, tickMsg{})
	next(weekly(40, reset), errors.New("agy: Example failure"), key("r"))
	if v := next(weekly(5, reset), nil, tickMsg{}); !strings.Contains(v, "40%") {
		t.Errorf("a failed r read must not let a later lower reading through:\n%s", v)
	}
}

func TestColorFollowsThePrintedFigure(t *testing.T) {
	for _, pair := range [][2]float64{{69.6, 70}, {89.6, 90}} {
		if a, b := levelStyle(pair[0]).Render("x"), levelStyle(pair[1]).Render("x"); a != b {
			t.Errorf("%v prints as %v but is colored differently", pair[0], pair[1])
		}
	}
}
