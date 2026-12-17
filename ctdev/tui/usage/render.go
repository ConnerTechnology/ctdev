package usage

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/ConnerTechnology/ctdev/ctdev/tui/styles"
	"github.com/ConnerTechnology/ctdev/ctdev/usage"
	"github.com/charmbracelet/x/ansi"
)

// table is what the screen shows, decided before anything is drawn: a column per window
// length, and a group of rows per provider under its company.
type table struct {
	periods []string
	groups  []group
	updated time.Time // when the newest good reading was taken; zero before any
	offline bool      // every provider's last read failed, so what is shown may be out of date
}

type state int

const (
	loading   state = iota // not read yet
	signedOut              // the read failed because the CLI is signed out
	failed                 // the read failed for another reason, with nothing to show
	ok                     // there is a reading, maybe older than the last read
)

type group struct {
	company string
	product string
	state   state
	rows    []row
	err     error // why the read failed, for signedOut and failed
}

// row is one limit's name and its window of each length.
type row struct {
	name  string
	cells map[string]cell // by period; a period it lacks is drawn as a ghost rail
}

type cell struct {
	percent float64
	left    time.Duration // until the window resets; 0 when the vendor gave no reset time
}

func buildTable(ps []provider, now time.Time) table {
	// Every provider has a 5-hour and a weekly window, so both columns stand from the first
	// frame and the table keeps its shape while the readings come in.
	t := table{periods: []string{"5h", "weekly"}}
	var held, current bool
	for _, p := range ps {
		g := group{company: p.Company, product: p.Product, err: p.err}
		var signIn *usage.SignInError
		switch {
		case len(p.windows) > 0:
			g.state = ok
		case p.err == nil:
			g.state = loading
		case errors.As(p.err, &signIn):
			g.state = signedOut
		default:
			g.state = failed
		}
		for _, w := range p.windows {
			name := cmp.Or(w.Scope, p.Product)
			i := slices.IndexFunc(g.rows, func(r row) bool { return r.name == name })
			if i < 0 {
				g.rows = append(g.rows, row{name: name, cells: map[string]cell{}})
				i = len(g.rows) - 1
			}
			c := cell{percent: w.Percent}
			switch {
			case w.Resets.IsZero():
			case now.Before(w.Resets):
				c.left = w.Resets.Sub(now)
			default:
				// The window started over after this reading, so nothing of it is used yet.
				c.percent = 0
			}
			g.rows[i].cells[w.Period] = c
			if !slices.Contains(t.periods, w.Period) {
				t.periods = append(t.periods, w.Period)
			}
		}
		if p.at.After(t.updated) {
			t.updated = p.at
		}
		held = held || len(p.windows) > 0
		current = current || (!p.at.IsZero() && p.err == nil)
		t.groups = append(t.groups, g)
	}
	slices.SortStableFunc(t.periods, func(a, b string) int {
		return cmp.Or(cmp.Compare(periodRank(a), periodRank(b)), cmp.Compare(a, b))
	})
	t.offline = held && !current
	return t
}

func periodRank(p string) int {
	switch p {
	case "5h":
		return 0
	case "weekly":
		return 1
	}
	return 2
}

// The wide layout's columns. A cell is a meter, its percent and "in 30d 23h".
const (
	barW     = 12
	percentW = 4
	resetW   = 11
	cellW    = barW + 1 + percentW + 1 + resetW
	cellGap  = 3
	minNameW = 16
)

// The narrow layout's columns: a name, then a period label, before the meter.
const (
	narrowNameW  = 10
	narrowLabelW = 3
	narrowW      = narrowNameW + narrowLabelW + barW + 1 + percentW + 2 + len("30d 23h")
)

var spinner = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// rails are a meter's glyphs. On screen, color alone tells used cells from unused ones and a
// ghost rail from a meter; in plain text the track is drawn light and the ghost left out.
type rails struct{ track, ghost string }

var (
	colorRails = rails{track: "━", ghost: "━"}
	plainRails = rails{track: "─", ghost: " "}
)

// draw lays the table out wide when that fits in width, else one line per period, and never
// lets a line wrap. frame is the spinner's frame.
func draw(t table, width, frame int, r rails) string {
	layoutW, body := wide(t, frame, r)
	if layoutW > width {
		layoutW, body = narrow(t, frame, r)
	}
	return fit(append([]string{title(t, min(layoutW, width)), ""}, body...), width)
}

func title(t table, width int) string {
	left := styles.Bold.Render("ctdev usage")
	if t.updated.IsZero() {
		return left
	}
	right := styles.Dimmed.Render("updated " + t.updated.Format("3:04 PM"))
	if t.offline {
		right = styles.Warning.Render("offline") + styles.Dimmed.Render(" · updated "+t.updated.Format("3:04 PM"))
	}
	gap := width - ansi.StringWidth(left) - ansi.StringWidth(right)
	return left + strings.Repeat(" ", max(1, gap)) + right
}

// wide is a column per period, its head over the meters, and a line per row.
func wide(t table, frame int, r rails) (int, []string) {
	nameW := minNameW
	for _, g := range t.groups {
		for _, n := range g.names() {
			nameW = max(nameW, 2+ansi.StringWidth(n)+2)
		}
	}
	n := len(t.periods)
	tableW := nameW + n*cellW + (n-1)*cellGap

	heads := make([]string, n)
	for i, p := range t.periods {
		heads[i] = styles.Dimmed.Render(head(p))
	}
	lines := []string{cells(strings.Repeat(" ", nameW), heads)}
	for _, g := range t.groups {
		lines = append(lines, g.lines(nameW, frame, func(rw row) []string {
			ms := make([]string, len(t.periods))
			for i, p := range t.periods {
				ms[i] = meter(rw.cells, p, " in ", r)
			}
			return []string{cells(lead(rw.name, nameW), ms)}
		})...)
	}
	return tableW, lines
}

// narrow is a line per period under each row's name, for a terminal too narrow for the table.
func narrow(t table, frame int, r rails) (int, []string) {
	var lines []string
	for _, g := range t.groups {
		lines = append(lines, g.lines(narrowNameW+narrowLabelW, frame, func(rw row) []string {
			var out []string
			for i, p := range t.periods {
				name := strings.Repeat(" ", narrowNameW)
				if i == 0 {
					name = lead(rw.name, narrowNameW)
				}
				out = append(out, strings.TrimRight(name+styles.Dimmed.Render(pad(label(p), narrowLabelW))+meter(rw.cells, p, "  ", r), " "))
			}
			return out
		})...)
	}
	return narrowW, lines
}

// names are the row names g shows, for sizing the name column.
func (g group) names() []string {
	switch g.state {
	case ok:
		names := make([]string, len(g.rows))
		for i, rw := range g.rows {
			names[i] = rw.name
		}
		return names
	case signedOut, failed:
		return []string{g.product}
	}
	return nil
}

// lines is the company's heading and what is under it. Anything but a row of meters starts in
// column at, where the meters do.
func (g group) lines(at, frame int, rows func(row) []string) []string {
	heading := styles.Header.Render(g.company)
	note := func(lead, text string) string {
		return pad(lead, at-1) + " " + text
	}
	product := ansi.Truncate("  "+g.product, at-1, "…")
	switch g.state {
	case loading:
		return []string{note(heading, styles.Spinner.Render(spinner[frame%len(spinner)])+styles.Dimmed.Render(" loading…"))}
	case signedOut:
		var signIn *usage.SignInError
		errors.As(g.err, &signIn)
		how := styles.Dimmed.Render("run ") + styles.Bold.Render(signIn.Command) + styles.Dimmed.Render(", then press r")
		return []string{heading, note(product, how)}
	case failed:
		reason, _, _ := strings.Cut(g.err.Error(), "\n")
		return []string{heading, note(product, styles.Dimmed.Render(reason))}
	}
	lines := []string{heading}
	for _, rw := range g.rows {
		lines = append(lines, rows(rw)...)
	}
	return lines
}

// lead is a row's name, indented under its company and cut so a space follows it in w columns.
func lead(name string, w int) string {
	return pad(ansi.Truncate("  "+name, w-1, "…"), w)
}

// cells joins a line's cells into their columns after lead, and drops the padding at its end.
func cells(lead string, cs []string) string {
	padded := make([]string, len(cs))
	for i, c := range cs {
		padded[i] = pad(c, cellW)
	}
	return strings.TrimRight(lead+strings.Join(padded, strings.Repeat(" ", cellGap)), " ")
}

// meter draws the period's cell, or a ghost rail when the row has no window that long. before
// goes between the percent and the time left before the reset.
func meter(cs map[string]cell, period, before string, r rails) string {
	c, ok := cs[period]
	if !ok {
		return styles.Ghost.Render(strings.Repeat(r.ghost, barW))
	}
	figure := fmt.Sprintf("%*s", percentW, percent(c.percent))
	s := bar(c.percent, r) + " " + percentStyle(c.percent).Render(figure)
	if c.left > 0 {
		s += styles.Dimmed.Render(before + until(c.left))
	}
	return s
}

func head(period string) string {
	switch period {
	case "5h":
		return "5-HOUR"
	}
	return strings.ToUpper(period)
}

func label(period string) string {
	switch period {
	case "weekly":
		return "wk"
	}
	return ansi.Truncate(period, narrowLabelW-1, "")
}

// bar fills with what is used. A limit used at all shows at least one cell, and one not used
// up shows at least one unused cell, so the bar never reads as 0% or 100% when it isn't.
func bar(pct float64, r rails) string {
	used := int(math.Round(pct / 100 * barW))
	if pct > 0 {
		used = max(used, 1)
	}
	if pct < 100 {
		used = min(used, barW-1)
	}
	var s string
	if used > 0 {
		s = levelStyle(pct).Render(strings.Repeat("━", used))
	}
	if used < barW {
		s += styles.Track.Render(strings.Repeat(r.track, barW-used))
	}
	return s
}

// percent never rounds a limit used a little to 0%, or one nearly used up to 100%.
func percent(p float64) string {
	switch {
	case p > 0 && p < 1:
		return "<1%"
	case p > 99 && p < 100:
		return "99%"
	}
	return fmt.Sprintf("%.0f%%", p)
}

func percentStyle(p float64) lipgloss.Style {
	if p == 0 {
		return styles.Dimmed
	}
	return levelStyle(p)
}

// levelStyle colors by the figure percent prints, not the one behind it.
func levelStyle(p float64) lipgloss.Style {
	switch p = math.RoundToEven(p); {
	case p < 70:
		return styles.Success
	case p < 90:
		return styles.Warning
	}
	return styles.Error
}

// until is the time left before a reset: 4d 7h, 3h 12m, 8m.
func until(d time.Duration) string {
	switch {
	case d >= 24*time.Hour:
		return fmt.Sprintf("%dd %dh", int(d/(24*time.Hour)), int(d%(24*time.Hour)/time.Hour))
	case d >= time.Hour:
		return fmt.Sprintf("%dh %dm", int(d/time.Hour), int(d%time.Hour/time.Minute))
	case d >= time.Minute:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	}
	return "<1m"
}

// fit joins lines, cutting any wider than width so the terminal never wraps one.
func fit(lines []string, width int) string {
	for i, l := range lines {
		lines[i] = ansi.Truncate(l, max(width, 0), "…")
	}
	return strings.Join(lines, "\n")
}

func pad(s string, width int) string {
	return s + strings.Repeat(" ", max(0, width-ansi.StringWidth(s)))
}
