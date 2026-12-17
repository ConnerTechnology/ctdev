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
	company, product string
	ws               []usage.Window
	err              error
	calls            int
	ctx              context.Context
}

func (f *fake) provider() usage.Provider {
	return usage.Provider{Company: f.company, Product: f.product, Read: func(ctx context.Context) ([]usage.Window, error) {
		f.calls++
		f.ctx = ctx
		return f.ws, f.err
	}}
}

func claude(ws ...usage.Window) *fake  { return &fake{company: "Anthropic", product: "Claude", ws: ws} }
func chatGPT(ws ...usage.Window) *fake { return &fake{company: "OpenAI", product: "ChatGPT", ws: ws} }
func agy(ws ...usage.Window) *fake {
	return &fake{company: "Antigravity", product: "Antigravity", ws: ws}
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

var start = time.Date(2030, 1, 1, 14, 41, 0, 0, time.UTC)

func newModel(fakes ...*fake) (*Model, *clock) {
	c := &clock{t: start}
	var ps []usage.Provider
	for _, f := range fakes {
		ps = append(ps, f.provider())
	}
	m := New(context.Background(), ps, c.now)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	return m, c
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

// line is the first line of v that contains s.
func line(v, s string) string {
	for l := range strings.Lines(v) {
		if strings.Contains(l, s) {
			return strings.TrimRight(l, "\n")
		}
	}
	return ""
}

func win(scope, period string, pct float64, left time.Duration) usage.Window {
	w := usage.Window{Scope: scope, Period: period, Percent: pct}
	if left > 0 {
		w.Resets = start.Add(left)
	}
	return w
}

const (
	day    = 24 * time.Hour
	hour   = time.Hour
	minute = time.Minute
)

// everyone is the operator's usual screen: two Claude limits, ChatGPT's two windows, and
// Antigravity's two groups.
func everyone() []*fake {
	return []*fake{
		claude(
			win("", "5h", 0, 0),
			win("", "weekly", 74, 3*day+17*hour+30*time.Second),
			win("Fable", "weekly", 3, 3*day+17*hour+30*time.Second),
		),
		chatGPT(
			win("", "5h", 92, 38*minute+30*time.Second),
			win("", "weekly", 38, 4*day+2*hour+30*time.Second),
		),
		agy(
			win("Gemini", "5h", 0.4, 4*hour+52*minute+30*time.Second),
			win("Gemini", "weekly", 1, 4*day+1*hour+30*time.Second),
			win("Claude and GPT", "5h", 0, 0),
			win("Claude and GPT", "weekly", 0, 0),
		),
	}
}

func TestMainView(t *testing.T) {
	m, _ := newModel(everyone()...)
	run(m, m.Init())
	want := strings.Join([]string{
		"ctdev usage                                                     updated 2:41 PM",
		"",
		"                  5-HOUR                          WEEKLY",
		"Anthropic",
		"  Claude          ━━━━━━━━━━━━   0%               ━━━━━━━━━━━━  74% in 3d 17h",
		"  Fable           ━━━━━━━━━━━━                    ━━━━━━━━━━━━   3% in 3d 17h",
		"OpenAI",
		"  ChatGPT         ━━━━━━━━━━━━  92% in 38m        ━━━━━━━━━━━━  38% in 4d 2h",
		"Antigravity",
		"  Gemini          ━━━━━━━━━━━━  <1% in 4h 52m     ━━━━━━━━━━━━   1% in 4d 1h",
		"  Claude and GPT  ━━━━━━━━━━━━   0%               ━━━━━━━━━━━━   0%",
		"",
		"r refresh · q quit",
	}, "\n")
	if got := view(m); got != want {
		t.Errorf("view:\n%s\nwant:\n%s", got, want)
	}
}

func TestGhostRail(t *testing.T) {
	styles.Enable()
	t.Cleanup(styles.Enable)
	m, _ := newModel(everyone()...)
	run(m, m.Init())
	fable := line(m.View().Content, "Fable")
	rail := strings.Repeat("━", barW)
	if got := strings.Fields(ansi.Strip(fable)); len(got) < 4 || got[1] != rail || got[2] != rail || got[3] != "3%" {
		t.Errorf("Fable has no 5-hour window: that cell should hold a bare rail, got %q", got)
	}
	ghost := "38;2;33;38;45" // #21262d
	if strings.Count(fable, ghost) != 1 {
		t.Errorf("the rail should be drawn once, in the ghost color: %q", fable)
	}

	// Plain text can't tell a rail from a full bar by color, so it leaves the rail out.
	plain := ansi.Strip(RenderOnce(readings(everyone()...), start, 100))
	if got := line(plain, "Fable"); strings.Count(got, "━")+strings.Count(got, "─") != barW {
		t.Errorf("plain Fable row should draw only its weekly meter: %q", got)
	}
}

func readings(fs ...*fake) []Reading {
	rs := make([]Reading, len(fs))
	for i, f := range fs {
		rs[i] = Reading{Provider: f.provider(), Windows: f.ws, Err: f.err}
	}
	return rs
}

func TestPassedResetStartsOver(t *testing.T) {
	m, c := newModel(claude(win("", "weekly", 64, minute)))
	run(m, m.Init())
	if got := line(view(m), "Claude"); !strings.Contains(got, "64% in 1m") {
		t.Fatalf("before the reset: %q", got)
	}
	c.t = start.Add(minute)
	if got := line(view(m), "Claude"); !strings.HasSuffix(got, " 0%") {
		t.Errorf("after the reset the window starts over at 0%% with no countdown: %q", got)
	}
}

func TestLoading(t *testing.T) {
	m, _ := newModel(claude(win("", "weekly", 20, 0)), chatGPT(win("", "weekly", 30, 0)))
	m.Init() // started, not answered
	v := view(m)
	for _, want := range []string{
		"Anthropic       ⠋ loading…",
		"OpenAI          ⠋ loading…",
	} {
		if !strings.Contains(v, want) {
			t.Errorf("view lacks %q:\n%s", want, v)
		}
	}
	if !strings.HasPrefix(v, "ctdev usage\n\n                5-HOUR                          WEEKLY\nAnthropic") {
		t.Errorf("before any answer the title stands alone over both column heads:\n%s", v)
	}
	m.Update(tickMsg{})
	if v := view(m); !strings.Contains(v, "⠙ loading…") {
		t.Errorf("a tick turns the spinner:\n%s", v)
	}
}

func TestOneProviderAnswersFirst(t *testing.T) {
	cl, gpt := claude(win("", "weekly", 20, 0)), chatGPT(win("", "weekly", 30, 0))
	m, _ := newModel(cl, gpt)
	m.Update(readMsg{i: 0, windows: cl.ws})
	v := view(m)
	if !strings.Contains(v, "20%") || !strings.Contains(v, "OpenAI          ⠋ loading…") {
		t.Errorf("Claude's answer should show while ChatGPT still loads:\n%s", v)
	}
}

func TestSignedOut(t *testing.T) {
	gpt := chatGPT()
	gpt.err = &usage.SignInError{Command: "codex login"}
	m, _ := newModel(claude(win("", "weekly", 20, 0)), gpt)
	run(m, m.Init())
	v := view(m)
	if got, want := line(v, "ChatGPT"), "  ChatGPT       run codex login, then press r"; got != want {
		t.Errorf("signed out row = %q, want %q", got, want)
	}
	if line(v, "OpenAI") != "OpenAI" {
		t.Errorf("the heading carries nothing else:\n%s", v)
	}
}

func TestOtherFailure(t *testing.T) {
	gpt := chatGPT()
	gpt.err = errors.New("codex is not installed\nsecond line")
	m, _ := newModel(claude(win("", "weekly", 20, 0)), gpt)
	run(m, m.Init())
	v := view(m)
	if got, want := line(v, "ChatGPT"), "  ChatGPT       codex is not installed"; got != want {
		t.Errorf("failed row = %q, want %q", got, want)
	}
	if strings.Contains(v, "second line") {
		t.Errorf("the reason is one line:\n%s", v)
	}
}

func TestOffline(t *testing.T) {
	cl, gpt := claude(win("", "weekly", 20, 0)), chatGPT(win("", "weekly", 95, 0))
	m, c := newModel(cl, gpt)
	run(m, m.Init())

	c.t = start.Add(2 * minute)
	cl.err, gpt.err = errors.New("claude: Example failure"), errors.New("codex: Example failure")
	send(m, tickMsg{})
	v := view(m)
	if got := line(v, "ctdev usage"); !strings.HasSuffix(got, "offline · updated 2:41 PM") {
		t.Errorf("every read failed: title = %q", got)
	}
	if !strings.Contains(v, "20%") || !strings.Contains(v, "95%") || strings.Contains(v, "Example failure") {
		t.Errorf("a failed read keeps its last bars and says nothing more:\n%s", v)
	}

	c.t = start.Add(4 * minute)
	cl.err = nil
	send(m, tickMsg{})
	if got := line(view(m), "ctdev usage"); strings.Contains(got, "offline") || !strings.HasSuffix(got, "updated 2:45 PM") {
		t.Errorf("one good read is not offline: title = %q", got)
	}
}

func TestNarrowLayout(t *testing.T) {
	m, _ := newModel(everyone()...)
	run(m, m.Init())
	m.Update(tea.WindowSizeMsg{Width: 60})
	want := strings.Join([]string{
		"ctdev usage             updated 2:41 PM",
		"",
		"Anthropic",
		"  Claude  5h ━━━━━━━━━━━━   0%",
		"          wk ━━━━━━━━━━━━  74%  3d 17h",
		"  Fable   5h ━━━━━━━━━━━━",
		"          wk ━━━━━━━━━━━━   3%  3d 17h",
		"OpenAI",
		"  ChatGPT 5h ━━━━━━━━━━━━  92%  38m",
		"          wk ━━━━━━━━━━━━  38%  4d 2h",
		"Antigravity",
		"  Gemini  5h ━━━━━━━━━━━━  <1%  4h 52m",
		"          wk ━━━━━━━━━━━━   1%  4d 1h",
		"  Claude… 5h ━━━━━━━━━━━━   0%",
		"          wk ━━━━━━━━━━━━   0%",
		"",
		"r refresh · q quit",
	}, "\n")
	if got := view(m); got != want {
		t.Errorf("view:\n%s\nwant:\n%s", got, want)
	}
}

func TestNeverWraps(t *testing.T) {
	fs := everyone()
	fs[1].ws, fs[1].err = nil, errors.New("codex: "+strings.Repeat("a very long reason ", 10))
	signedOut := &fake{company: "Example Company", product: "Example Product With A Long Name", err: &usage.SignInError{Command: "example login"}}
	loading := &fake{company: "Example Loading Company", product: "Example"}
	fs = append(fs, signedOut, loading)
	m, _ := newModel(fs...)
	m.Init() // every read started; all but the last answer
	for i, f := range fs[:len(fs)-1] {
		m.Update(readMsg{i: i, windows: f.ws, err: f.err})
	}
	for width := 30; width <= 120; width++ {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 40})
		for l := range strings.Lines(view(m)) {
			if w := ansi.StringWidth(strings.TrimRight(l, "\n")); w > width {
				t.Errorf("at %d columns a line is %d wide: %q", width, w, l)
			}
		}
	}
	for _, width := range []int{40, 60, 100} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 40})
		if v := view(m); !strings.Contains(v, "r refresh · q quit") || !strings.Contains(v, "Antigravity") {
			t.Errorf("at %d columns the view lost a part:\n%s", width, v)
		}
	}
}

func TestPercentEdges(t *testing.T) {
	tests := []struct {
		pct        float64
		want       string
		used, left int // meter cells
	}{
		{0, "0%", 0, barW},
		{0.4, "<1%", 1, barW - 1},
		{1, "1%", 1, barW - 1},
		{50, "50%", barW / 2, barW / 2},
		{98.6, "99%", barW - 1, 1},
		{99.6, "99%", barW - 1, 1},
		{100, "100%", barW, 0},
	}
	for _, tt := range tests {
		f := claude(win("", "weekly", tt.pct, 0))
		row := line(ansi.Strip(RenderOnce(readings(f), start, 100)), "Claude")
		if got := strings.Fields(row); len(got) < 3 || got[2] != tt.want {
			t.Errorf("%v%%: row %q, want %q after the meter", tt.pct, row, tt.want)
		}
		if used, left := strings.Count(row, "━"), strings.Count(row, "─"); used != tt.used || left != tt.left {
			t.Errorf("%v%%: row %q has %d used and %d unused cells, want %d and %d", tt.pct, row, used, left, tt.used, tt.left)
		}
	}
}

func TestColorByLevel(t *testing.T) {
	styles.Enable()
	t.Cleanup(styles.Enable)
	m, _ := newModel(claude(
		win("a", "weekly", 69, 0),
		win("b", "weekly", 70, 0),
		win("c", "weekly", 90, 0),
		win("d", "weekly", 0, 0),
	))
	run(m, m.Init())
	green, yellow, red, dim := "38;2;63;185;80", "38;2;210;153;34", "38;2;248;81;73", "38;2;139;148;158"
	v := m.View().Content
	for name, want := range map[string]string{"a": green, "b": yellow, "c": red} {
		if !strings.Contains(line(v, "  "+name+" "), want) {
			t.Errorf("row %s should be drawn in %s: %q", name, want, line(v, "  "+name+" "))
		}
	}
	if zero := line(v, "  d "); strings.Contains(zero, green) || !strings.Contains(zero, dim+"m  0%") {
		t.Errorf("0%% is dimmed, not green: %q", zero)
	}

	styles.Disable()
	if v := m.View().Content; strings.Contains(v, "\x1b[38") || strings.Contains(v, "\x1b[48") {
		t.Errorf("styles.Disable should leave no color: %q", v)
	}
}

func TestColorFollowsThePrintedFigure(t *testing.T) {
	for _, pair := range [][2]float64{{69.6, 70}, {89.6, 90}} {
		if a, b := levelStyle(pair[0]).Render("x"), levelStyle(pair[1]).Render("x"); a != b {
			t.Errorf("%v prints as %v but is colored differently", pair[0], pair[1])
		}
	}
}

func TestRenderOnce(t *testing.T) {
	gpt := chatGPT()
	gpt.err = errors.New("codex is not installed")
	v := ansi.Strip(RenderOnce(readings(claude(win("", "weekly", 20, 8*minute)), gpt), start, 80))
	for _, want := range []string{"updated 2:41 PM", "WEEKLY", "Anthropic", "20% in 8m", "  ChatGPT       codex is not installed"} {
		if !strings.Contains(v, want) {
			t.Errorf("view lacks %q:\n%s", want, v)
		}
	}
	if strings.Contains(v, "q quit") {
		t.Errorf("printed once, there are no keys to name:\n%s", v)
	}
}

func TestSchedule(t *testing.T) {
	cl := claude(win("", "weekly", 20, 0))
	m, c := newModel(cl)
	run(m, m.Init())

	c.t = start.Add(59 * time.Second)
	send(m, tickMsg{})
	if cl.calls != 1 {
		t.Fatalf("read again before a minute passed: %d reads", cl.calls)
	}
	send(m, key("r"))
	if cl.calls != 2 {
		t.Fatalf("r should read now: %d reads", cl.calls)
	}

	// The Mac sleeps for ten minutes: the monotonic clock stops, so the first tick after waking
	// is the only one, and only the wall clock says how long it has been.
	c.t = start.Add(59*time.Second + 10*minute)
	send(m, tickMsg{})
	if cl.calls != 3 {
		t.Errorf("the first tick after waking should read: %d reads", cl.calls)
	}
	if got := line(view(m), "ctdev usage"); !strings.HasSuffix(got, "updated 2:51 PM") {
		t.Errorf("after the read, title = %q", got)
	}
}

func TestBusyProviderIsNotReadTwice(t *testing.T) {
	cl := claude(win("", "weekly", 20, 0))
	m, c := newModel(cl)
	first := m.Init() // started, not finished
	c.t = start.Add(5 * minute)
	send(m, tickMsg{})
	send(m, key("r"))
	if cl.calls != 0 {
		t.Fatalf("a busy provider was read again: %d reads", cl.calls)
	}
	run(m, first)
	if cl.calls != 1 {
		t.Errorf("reads = %d, want 1", cl.calls)
	}
}

func TestQuitCancelsReads(t *testing.T) {
	for _, k := range []string{"q", "esc", "ctrl+c"} {
		cl := claude(win("", "weekly", 20, 0))
		m, _ := newModel(cl)
		run(m, m.Init())
		_, cmd := m.Update(key(k))
		if cmd == nil {
			t.Fatalf("%s: no command", k)
		}
		if _, ok := cmd().(tea.QuitMsg); !ok {
			t.Errorf("%s should quit", k)
		}
		if cl.ctx.Err() == nil {
			t.Errorf("%s should cancel the reads' context", k)
		}
	}
}

func TestOlderReadingsDoNotLowerTheBar(t *testing.T) {
	reset := 96 * hour
	gemini := agy(win("", "weekly", 40, reset))
	m, c := newModel(gemini)
	run(m, m.Init())
	read := func(w usage.Window) string {
		gemini.ws = []usage.Window{w}
		c.t = c.t.Add(minute)
		send(m, tickMsg{})
		return view(m)
	}
	for _, step := range []struct {
		name string
		in   usage.Window
		want string
	}{
		{"one lower reply", win("", "weekly", 15, reset+time.Second), "40%"},
		{"back to normal", win("", "weekly", 41, reset), "41%"},
		{"first of several older replies", win("", "weekly", 5, reset), "41%"},
		{"second", win("", "weekly", 5, reset), "41%"},
		{"third", win("", "weekly", 5, reset), "41%"},
		{"a new window", win("", "weekly", 1, reset+7*day), " 1%"},
	} {
		if v := read(step.in); !strings.Contains(v, step.want) {
			t.Errorf("%s: view lacks %q:\n%s", step.name, step.want, v)
		}
	}

	// r accepts a real drop within the window, such as a redeemed reset.
	gemini.ws = []usage.Window{win("", "weekly", 0, reset+7*day)}
	send(m, key("r"))
	if v := view(m); !strings.Contains(v, " 0%") {
		t.Errorf("after r the lower reading should show:\n%s", v)
	}
}

func TestNothingToHoldUntilAndAFailedRefresh(t *testing.T) {
	reset := 96 * hour
	f := agy(win("", "weekly", 50, 0))
	m, c := newModel(f)
	run(m, m.Init())
	next := func(w usage.Window, err error, msg tea.Msg) string {
		f.ws, f.err = []usage.Window{w}, err
		c.t = c.t.Add(minute)
		send(m, msg)
		return view(m)
	}
	if v := next(win("", "weekly", 10, 0), nil, tickMsg{}); !strings.Contains(v, "10%") {
		t.Errorf("a limit with no reset time shows as read:\n%s", v)
	}
	next(win("", "weekly", 40, reset), nil, tickMsg{})
	next(win("", "weekly", 40, reset), errors.New("agy: Example failure"), key("r"))
	if v := next(win("", "weekly", 5, reset), nil, tickMsg{}); !strings.Contains(v, "40%") {
		t.Errorf("a failed r read must not let a later lower reading through:\n%s", v)
	}
}
