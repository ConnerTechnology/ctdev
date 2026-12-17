package usage

import (
	"fmt"
	"math"
	"strings"
	"time"

	"charm.land/bubbles/v2/progress"
	"charm.land/lipgloss/v2"
	"github.com/ConnerTechnology/ctdev/ctdev/tui/styles"
	"github.com/ConnerTechnology/ctdev/ctdev/usage"
	"github.com/charmbracelet/x/ansi"
)

// layouts are the ways to draw the screen; v cycles them. Each is a pure function of the
// providers, the time and the terminal width.
var layouts = []struct {
	name   string
	render func(ps []provider, now time.Time, width int) string
}{
	{"grouped", grouped},
	{"cards", cards},
	{"compact", compact},
}

// grouped is a heading per provider with its age, then a row per limit.
func grouped(ps []provider, now time.Time, width int) string {
	labelW := labelWidth(ps)
	var lines []string
	for i, p := range ps {
		if i > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, heading(p, now, width)...)
		lines = append(lines, prefixed("  ", p.problem())...)
		lines = append(lines, prefixed("  ", rows(p.windows, now, width-2, labelW))...)
	}
	return fit(lines, width)
}

// cards is a bordered box per provider.
func cards(ps []provider, now time.Time, width int) string {
	const frame = 4 // the border and one space of padding on each side
	inner := min(width, 80) - frame
	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(styles.Dimmed.GetForeground()).
		Padding(0, 1)
	labelW := labelWidth(ps)
	var out []string
	for _, p := range ps {
		lines := append(heading(p, now, inner), p.problem()...)
		lines = append(lines, rows(p.windows, now, inner, labelW)...)
		out = append(out, box.Render(fit(lines, inner)))
	}
	return strings.Join(out, "\n")
}

// compact is one line per limit, led by the provider's name, with no headings. The reading's
// age follows the provider's first limit, in a column the bars leave free where the terminal
// is wide enough; on a narrower one it gets its own line.
func compact(ps []provider, now time.Time, width int) string {
	nameW := 0
	for _, p := range ps {
		nameW = max(nameW, ansi.StringWidth(p.Product))
	}
	rowW, labelW := width-nameW-2, labelWidth(ps)
	barsW := rowW
	if rowW >= compactMin+statusW {
		barsW -= statusW
	}
	var lines []string
	for _, p := range ps {
		rs := rows(p.windows, now, barsW, labelW)
		st := status(p, now)
		switch {
		case st == "":
		case len(rs) > 0 && ansi.StringWidth(rs[0])+2+ansi.StringWidth(st) <= rowW:
			rs[0] += "  " + st
		default:
			rs = append([]string{st}, rs...)
		}
		name := styles.Bold.Render(pad(p.Product, nameW)) + "  "
		lines = append(lines, prefixed(name, append(p.problem(), rs...))...)
	}
	return fit(lines, width)
}

// statusW holds the widest usual status and the gap before it; compactMin is the narrowest
// row worth sharing with it.
const (
	statusW    = 24
	compactMin = 50
)

// heading is the provider's name and its reading's status, on two lines when one can't hold both.
func heading(p provider, now time.Time, width int) []string {
	name, s := styles.Header.Render(p.Product), status(p, now)
	switch {
	case s == "":
		return []string{name}
	case ansi.StringWidth(name)+2+ansi.StringWidth(s) <= width:
		return []string{name + "  " + s}
	}
	return []string{name, s}
}

// status says how old the reading is, that it is stale, or that the first one is under way.
func status(p provider, now time.Time) string {
	switch {
	case p.at.IsZero() && p.busy:
		return styles.Dimmed.Render("reading…")
	case p.at.IsZero():
		return ""
	case p.err != nil:
		return styles.Warning.Render("stale, read " + ago(now.Sub(p.at)))
	default:
		return styles.Dimmed.Render("read " + ago(now.Sub(p.at)))
	}
}

// problem is the reason the last read failed, on one line.
func (p provider) problem() []string {
	if p.err == nil {
		return nil
	}
	first, _, _ := strings.Cut(p.err.Error(), "\n")
	return []string{styles.Error.Render("! " + first)}
}

// The columns of a limit's row after its label: bar, percent, reset countdown.
const (
	percentW = 4 // "100%"
	resetW   = 7 // "30d 23h"
	minBar   = 5
	maxBar   = 40
	gaps     = 3
)

// labelWidth is the widest label of any provider's limits, so every bar starts in one column.
func labelWidth(ps []provider) int {
	w := 0
	for _, p := range ps {
		for _, win := range p.windows {
			w = max(w, ansi.StringWidth(label(win)))
		}
	}
	return w
}

// rows draws one line per window in width columns, its label labelW wide or less when the
// terminal is narrow.
func rows(ws []usage.Window, now time.Time, width, labelW int) []string {
	labelW = max(0, min(labelW, width-gaps-percentW-resetW-minBar))
	barW := min(maxBar, width-labelW-gaps-percentW-resetW)
	var lines []string
	for _, w := range ws {
		l := pad(shortLabel(w, labelW), labelW) + " "
		if !w.Resets.IsZero() && !now.Before(w.Resets) {
			lines = append(lines, l+styles.Dimmed.Render("reset passed, new reading pending"))
			continue
		}
		row := l + bar(w.Percent, barW) + " " +
			levelStyle(w.Percent).Render(fmt.Sprintf("%*s", percentW, percent(w.Percent)))
		if !w.Resets.IsZero() {
			row += " " + styles.Dimmed.Render(until(w.Resets.Sub(now)))
		}
		lines = append(lines, row)
	}
	return lines
}

func label(w usage.Window) string {
	switch {
	case w.Scope == "" && w.Period == "":
		return "limit"
	case w.Scope == "":
		return w.Period
	case w.Period == "":
		return w.Scope
	}
	return w.Scope + " " + w.Period
}

// shortLabel fits a label in width, shortening the scope before the period so that two limits
// of one scope stay told apart.
func shortLabel(w usage.Window, width int) string {
	l := label(w)
	scopeW := width - ansi.StringWidth(w.Period) - 1
	if ansi.StringWidth(l) <= width || w.Scope == "" || w.Period == "" || scopeW < 2 {
		return ansi.Truncate(l, width, "…")
	}
	return ansi.Truncate(w.Scope, scopeW, "…") + " " + w.Period
}

// bar fills with what is used. A limit used at all shows at least one cell, and one not used
// up shows at least one empty cell, so the bar never reads as 0% or 100% when it isn't.
func bar(pct float64, width int) string {
	if width <= 0 {
		return ""
	}
	b := progress.New(progress.WithoutPercentage(), progress.WithWidth(width), progress.WithFillCharacters('█', '░'))
	b.FullColor = levelStyle(pct).GetForeground()
	b.EmptyColor = styles.Dimmed.GetForeground()
	cell := 1 / float64(width)
	f := pct / 100
	if pct > 0 {
		f = max(f, cell)
	}
	if pct < 100 {
		f = min(f, 1-cell)
	}
	return b.ViewAs(f)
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

func ago(d time.Duration) string {
	switch {
	case d < time.Second:
		return "just now"
	case d < time.Minute:
		return fmt.Sprintf("%ds ago", int(d/time.Second))
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d/time.Minute))
	}
	return fmt.Sprintf("%dh %dm ago", int(d/time.Hour), int(d%time.Hour/time.Minute))
}

func footer(layout string, width int) string {
	return fit([]string{styles.Help.Render("r refresh · v layout: " + layout + " · q quit")}, width)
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

func prefixed(prefix string, lines []string) []string {
	for i, l := range lines {
		lines[i] = prefix + l
	}
	return lines
}
