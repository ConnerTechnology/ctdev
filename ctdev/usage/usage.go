// Package usage reads how much of each AI subscription limit the operator has used, by asking
// the vendors' own CLIs (claude, codex, agy). They do all the authentication: nothing here reads
// a token or a credential file.
package usage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/ConnerTechnology/ctdev/ctdev/sysutil"
)

// Window is one limit and how much of it is used.
type Window struct {
	// Scope is "" for the limit on all models, else the model or group the limit covers.
	Scope string
	// Period is the window's length as the vendor names it, such as "5h" or "weekly".
	Period string
	// Percent is how much of the limit is used, 0 to 100.
	Percent float64
	// Resets is when the window starts over; zero when the vendor reported none.
	Resets time.Time
}

// Provider is one vendor whose limits can be read.
type Provider struct {
	// Company is who sells the subscription, the heading its limits are shown under.
	Company string
	// Product names the limits whose Window has no Scope.
	Product string
	Read    func(context.Context) ([]Window, error)
}

// Providers returns every provider, in the order they are shown.
func Providers() []Provider {
	return []Provider{
		{Company: "Anthropic", Product: "Claude", Read: limited(readClaude)},
		{Company: "OpenAI", Product: "ChatGPT", Read: limited(readCodex)},
		{Company: "Antigravity", Product: "Antigravity", Read: limited(readGemini)},
	}
}

// SignInError is a read that failed because the CLI is signed out, so no retry helps until
// the operator runs Command.
type SignInError struct {
	Command string
}

func (e *SignInError) Error() string { return "signed out: run " + e.Command }

const timeout = 30 * time.Second

func limited(read func(context.Context) ([]Window, error)) func(context.Context) ([]Window, error) {
	return func(ctx context.Context) ([]Window, error) {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		return read(ctx)
	}
}

// command builds a child that runs in the home directory, so no project's settings or hooks
// apply, with stdin empty and its whole process group killed when ctx ends.
func command(ctx context.Context, name string, args ...string) (*exec.Cmd, error) {
	if _, err := exec.LookPath(name); err != nil {
		return nil, fmt.Errorf("%s is not installed", name)
	}
	cmd := exec.CommandContext(ctx, name, args...)
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Dir = home
	}
	sysutil.ConfigureProcessGroup(cmd)
	return cmd, nil
}

func output(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd, err := command(ctx, name, args...)
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, runError(ctx, name, err, stderr.String())
	}
	return out, nil
}

// runError says why a child failed in one line: a timeout, or its exit and last stderr line.
func runError(ctx context.Context, name string, err error, stderr string) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("%s did not answer within %s", name, timeout)
	}
	if line := lastLine(stderr); line != "" {
		return fmt.Errorf("%s: %w: %s", name, err, line)
	}
	return fmt.Errorf("%s: %w", name, err)
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// errNoWindows is a reply that parsed but named no limit, which is never a reading of 0%.
var errNoWindows = errors.New("the reply named no limits")
