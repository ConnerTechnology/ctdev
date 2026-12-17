// Package usage is the live `ctdev usage` screen: a table of AI limits, a row per limit under
// its company and a column per window length, refreshed every minute. Bubble Tea owns all the
// state; each read runs in its own tea.Cmd.
package usage

import (
	"context"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/ConnerTechnology/ctdev/ctdev/tui/styles"
	"github.com/ConnerTechnology/ctdev/ctdev/usage"
)

const every = time.Minute

// provider is one provider and what the screen knows about it.
type provider struct {
	usage.Provider
	windows []usage.Window // what is shown: the last good reading, settled
	accept  bool           // r started this read: show it even where it is lower
	at      time.Time      // when windows were read
	started time.Time      // when the last read began, for the schedule
	err     error          // why the last read failed; nil after a good one
	busy    bool
}

// Model is the screen. Create it with New.
type Model struct {
	ctx       context.Context
	cancel    context.CancelFunc
	clock     func() time.Time
	providers []provider
	width     int
	frame     int // which frame the loading spinner shows
}

// New returns the screen for providers. Quitting cancels ctx's child, which kills every read in
// flight. clock is time.Now outside tests.
func New(ctx context.Context, providers []usage.Provider, clock func() time.Time) *Model {
	ctx, cancel := context.WithCancel(ctx)
	m := &Model{ctx: ctx, cancel: cancel, clock: clock, width: 80}
	for _, p := range providers {
		m.providers = append(m.providers, provider{Provider: p})
	}
	return m
}

type tickMsg struct{}

type readMsg struct {
	i       int
	windows []usage.Window
	err     error
}

// now is the wall-clock time. Go's monotonic clock stops while a Mac sleeps, so a time that
// kept it would make ages and the schedule ignore the sleep; Round(0) drops it.
func (m *Model) now() time.Time { return m.clock().Round(0) }

func (m *Model) Init() tea.Cmd { return tea.Batch(m.refresh(false), tick()) }

// tick wakes the screen every second, to turn the spinner, redraw countdowns and start due
// reads. The schedule itself is in wall-clock time, so a tick that comes late after a sleep
// catches up. Tests replace it.
var tick = func() tea.Cmd {
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return tickMsg{} })
}

// refresh starts a read of every provider that is due, or of every idle one when now is set.
func (m *Model) refresh(now bool) tea.Cmd {
	t := m.now()
	var cmds []tea.Cmd
	for i := range m.providers {
		p := &m.providers[i]
		if p.busy || (!now && !p.started.IsZero() && t.Sub(p.started) < every) {
			continue
		}
		p.busy, p.started, p.accept = true, t, now
		read, ctx := p.Read, m.ctx
		cmds = append(cmds, func() tea.Msg {
			ws, err := read(ctx)
			return readMsg{i: i, windows: ws, err: err}
		})
	}
	return tea.Batch(cmds...)
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tickMsg:
		m.frame++
		return m, tea.Batch(m.refresh(false), tick())
	case readMsg:
		p := &m.providers[msg.i]
		held := p.windows
		if p.accept {
			held = nil
		}
		p.busy, p.accept, p.err = false, false, msg.err
		if msg.err == nil {
			p.windows, p.at = settle(held, msg.windows), m.now()
		}
	case tea.WindowSizeMsg:
		m.width = msg.Width
	case tea.KeyPressMsg:
		switch msg.String() {
		case "r":
			return m, m.refresh(true)
		case "q", "esc", "ctrl+c":
			m.cancel()
			return m, tea.Quit
		}
	}
	return m, nil
}

// settle returns next with no limit lower than shown had it in the same window. agy answers
// some calls from an older count, sometimes several in a row, and usage only rises until the
// window resets. A real drop within a window shows after r. A limit with no reset time is shown
// as read, since nothing would end the hold.
func settle(shown, next []usage.Window) []usage.Window {
	out := slices.Clone(next)
	for i, w := range out {
		for _, p := range shown {
			// A vendor's reset time can wobble by a fraction of a second between calls.
			if !p.Resets.IsZero() && p.Scope == w.Scope && p.Period == w.Period && p.Resets.Sub(w.Resets).Abs() < time.Minute {
				out[i].Percent = max(w.Percent, p.Percent)
			}
		}
	}
	return out
}

func (m *Model) View() tea.View {
	r := plainRails
	if styles.Colored() {
		r = colorRails
	}
	body := draw(buildTable(m.providers, m.now()), m.width, m.frame, r)
	v := tea.NewView(body + "\n\n" + fit([]string{styles.Help.Render("r refresh · q quit")}, m.width))
	v.AltScreen = true
	return v
}

// Reading is one provider's result, for RenderOnce.
type Reading struct {
	usage.Provider
	Windows []usage.Window
	Err     error
}

// RenderOnce draws readings taken at now, for `ctdev usage --batch`, which prints plain text.
func RenderOnce(readings []Reading, now time.Time, width int) string {
	now = now.Round(0)
	ps := make([]provider, len(readings))
	for i, r := range readings {
		ps[i] = provider{Provider: r.Provider, windows: r.Windows, err: r.Err}
		if r.Err == nil {
			ps[i].at = now
		}
	}
	return draw(buildTable(ps, now), width, 0, plainRails)
}
