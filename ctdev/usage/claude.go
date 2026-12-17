package usage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// readClaude runs Claude Code's /usage command, which reads the limits without a model turn.
func readClaude(ctx context.Context) ([]Window, error) {
	out, err := output(ctx, "claude", "-p", "/usage",
		"--output-format", "stream-json", "--verbose",
		"--no-session-persistence", "--safe-mode", "--strict-mcp-config", "--no-chrome")
	if err != nil {
		return nil, err
	}
	return parseClaude(out)
}

// claudeSignIn is how Claude Code says to sign in: "Not logged in · Please run /login".
var claudeSignIn = &SignInError{Command: "claude then /login"}

type claudeLine struct {
	UsageReport *struct {
		RateLimits *struct {
			Limits []claudeLimit `json:"limits"`
		} `json:"rate_limits"`
	} `json:"usage_report"`
	IsError bool   `json:"is_error"`
	Result  string `json:"result"`
}

type claudeLimit struct {
	Kind     string     `json:"kind"`
	Group    string     `json:"group"`
	Percent  *float64   `json:"percent"`
	ResetsAt *time.Time `json:"resets_at"`
	Scope    *struct {
		Model *struct {
			DisplayName string `json:"display_name"`
		} `json:"model"`
	} `json:"scope"`
}

// parseClaude reads the stream-json lines /usage prints; the one with usage_report holds the limits.
// Claude Code sometimes sends that list as null, for minutes at a time, while the text it prints
// still has them, so the text is read then.
func parseClaude(out []byte) ([]Window, error) {
	var failure, text string
	var limits []claudeLimit
	var reported bool
	for line := range bytes.Lines(out) {
		var l claudeLine
		if json.Unmarshal(line, &l) != nil {
			continue
		}
		if l.IsError {
			failure = l.Result
		} else if l.Result != "" {
			text = l.Result
		}
		if l.UsageReport == nil {
			continue
		}
		if l.UsageReport.RateLimits == nil {
			return nil, errors.New("claude reported no subscription limits (is it signed in with an API key?)")
		}
		limits, reported = l.UsageReport.RateLimits.Limits, true
	}
	if len(limits) > 0 {
		return claudeWindows(limits)
	}
	if ws := claudeTextWindows(text, time.Now()); len(ws) > 0 {
		return ws, nil
	}
	if strings.Contains(failure, "Not logged in") {
		return nil, claudeSignIn
	}
	if failure != "" {
		return nil, fmt.Errorf("claude: %s", lastLine(failure))
	}
	// Signed out, /usage still succeeds but prints only the session's cost, with no report.
	if !reported && text != "" {
		return nil, claudeSignIn
	}
	if !reported {
		return nil, errors.New("claude printed no usage report")
	}
	return nil, fmt.Errorf("claude: %w", errNoWindows)
}

// claudeTextLimit matches a line such as
// "Current week (all models): 12% used · day 1 of 7 · resets Jan 3 at 6am (Asia/Tokyo)".
var claudeTextLimit = regexp.MustCompile(
	`(?m)^Current (week|session)(?: \(([^)]+)\))?: (\d+(?:\.\d+)?)% used(?:.*?resets (.+?) \(([^)]+)\))?`)

func claudeTextWindows(text string, now time.Time) []Window {
	var ws []Window
	for _, m := range claudeTextLimit.FindAllStringSubmatch(text, -1) {
		pct, err := strconv.ParseFloat(m[3], 64)
		if err != nil {
			continue
		}
		w := Window{Period: "weekly", Percent: pct, Resets: claudeTextReset(m[4], m[5], now)}
		if m[1] == "session" {
			w.Period = "5h"
		}
		if m[2] != "all models" {
			w.Scope = strings.TrimSuffix(m[2], " only")
		}
		ws = append(ws, w)
	}
	return ws
}

// claudeTextReset reads "Jan 3 at 6am" or "3:30pm" in zone as the such time nearest to now, so
// a reset that just passed stays in the past and the screen says so. It returns zero, which shows
// no countdown, for anything else.
func claudeTextReset(when, zone string, now time.Time) time.Time {
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return time.Time{}
	}
	now = now.In(loc)
	for _, layout := range []string{"Jan 2 at 3pm", "Jan 2 at 3:04pm", "3pm", "3:04pm"} {
		t, err := time.ParseInLocation(layout, when, loc)
		if err != nil {
			continue
		}
		if !strings.HasPrefix(layout, "Jan") {
			day := time.Date(now.Year(), now.Month(), now.Day(), t.Hour(), t.Minute(), 0, 0, loc)
			switch ahead := day.Sub(now); {
			case ahead < -12*time.Hour:
				day = day.AddDate(0, 0, 1)
			case ahead > 12*time.Hour:
				day = day.AddDate(0, 0, -1)
			}
			return day
		}
		date := time.Date(now.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, loc)
		// The text has no year, so take the one that puts the date nearest.
		switch {
		case date.Before(now.AddDate(0, -6, 0)):
			date = date.AddDate(1, 0, 0)
		case date.After(now.AddDate(0, 6, 0)):
			date = date.AddDate(-1, 0, 0)
		}
		return date
	}
	return time.Time{}
}

func claudeWindows(limits []claudeLimit) ([]Window, error) {
	var ws []Window
	for _, l := range limits {
		if l.Percent == nil {
			return nil, fmt.Errorf("claude reported no percentage for %s", l.Kind)
		}
		w := Window{Period: l.Group, Percent: *l.Percent}
		// The session group is Claude's 5-hour window.
		if l.Group == "session" {
			w.Period = "5h"
		}
		if l.Scope != nil {
			// A scoped limit without a model still isn't the all-models one.
			w.Scope = l.Kind
			if l.Scope.Model != nil {
				w.Scope = l.Scope.Model.DisplayName
			}
		}
		if l.ResetsAt != nil {
			w.Resets = *l.ResetsAt
		}
		ws = append(ws, w)
	}
	if len(ws) == 0 {
		return nil, fmt.Errorf("claude: %w", errNoWindows)
	}
	return ws, nil
}
