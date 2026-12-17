package usage

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"
)

// readCodex asks a short-lived `codex app-server` for the account's rate limits over its
// newline-delimited JSON-RPC, then kills it: the server does not exit on its own.
func readCodex(ctx context.Context) ([]Window, error) {
	run, kill := context.WithCancel(ctx)
	defer kill()
	cmd, err := command(run, "codex", "app-server")
	if err != nil {
		return nil, err
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("codex: %w", err)
	}
	reply, talkErr := codexConverse(stdin, stdout)
	kill()
	_ = cmd.Wait()
	if talkErr != nil {
		return nil, runError(ctx, "codex", talkErr, stderr.String())
	}
	return parseCodex(reply)
}

// codexConverse initializes the session and returns the reply line to the rate-limit read.
func codexConverse(stdin io.Writer, stdout io.Reader) ([]byte, error) {
	lines := bufio.NewScanner(stdout)
	lines.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	send := func(msgs ...string) error {
		for _, m := range msgs {
			if _, err := io.WriteString(stdin, m+"\n"); err != nil {
				return err
			}
		}
		return nil
	}
	if err := send(`{"id":1,"method":"initialize","params":{"clientInfo":{"name":"ctdev","version":"1"}}}`); err != nil {
		return nil, err
	}
	init, err := awaitReply(lines, 1)
	if err != nil {
		return nil, err
	}
	if _, err := decodeReply(init); err != nil {
		return nil, err
	}
	if err := send(`{"method":"initialized"}`, `{"id":2,"method":"account/rateLimits/read"}`); err != nil {
		return nil, err
	}
	return awaitReply(lines, 2)
}

// awaitReply skips notifications and server requests until the reply to request id.
func awaitReply(lines *bufio.Scanner, id int) ([]byte, error) {
	for lines.Scan() {
		var r rpcReply
		if json.Unmarshal(lines.Bytes(), &r) == nil && r.ID != nil && *r.ID == id && r.Method == "" {
			return bytes.Clone(lines.Bytes()), nil
		}
	}
	if err := lines.Err(); err != nil {
		return nil, err
	}
	return nil, errors.New("exited before answering")
}

type rpcReply struct {
	ID     *int            `json:"id"`
	Method string          `json:"method"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func decodeReply(line []byte) (json.RawMessage, error) {
	var r rpcReply
	if err := json.Unmarshal(line, &r); err != nil {
		return nil, fmt.Errorf("codex replied with something that is not JSON: %w", err)
	}
	if r.Error != nil {
		// Signed out, codex says "codex account authentication required to read rate limits".
		if strings.Contains(r.Error.Message, "authentication required") {
			return nil, &SignInError{Command: "codex login"}
		}
		return nil, fmt.Errorf("codex: %s", r.Error.Message)
	}
	return r.Result, nil
}

type codexLimits struct {
	RateLimits *codexSnapshot           `json:"rateLimits"`
	ByLimitID  map[string]codexSnapshot `json:"rateLimitsByLimitId"`
}

type codexSnapshot struct {
	LimitID   string       `json:"limitId"`
	LimitName *string      `json:"limitName"`
	Primary   *codexWindow `json:"primary"`
	Secondary *codexWindow `json:"secondary"`
}

type codexWindow struct {
	UsedPercent        *float64 `json:"usedPercent"`
	WindowDurationMins *int     `json:"windowDurationMins"`
	ResetsAt           *int64   `json:"resetsAt"`
}

// codexAllModels is the limit id of the limit on every model; any other id is a model's own.
const codexAllModels = "codex"

// parseCodex reads the reply line to account/rateLimits/read.
func parseCodex(line []byte) ([]Window, error) {
	result, err := decodeReply(line)
	if err != nil {
		return nil, err
	}
	var r codexLimits
	if err := json.Unmarshal(result, &r); err != nil {
		return nil, fmt.Errorf("codex: unexpected rate limits: %w", err)
	}
	snapshots := slices.Collect(maps.Values(r.ByLimitID))
	if r.ByLimitID == nil && r.RateLimits != nil {
		snapshots = []codexSnapshot{*r.RateLimits}
	}
	var ws []Window
	for _, s := range snapshots {
		scope := ""
		if s.LimitID != codexAllModels {
			scope = s.LimitID
			if s.LimitName != nil && *s.LimitName != "" {
				scope = *s.LimitName
			}
		}
		for _, cw := range []*codexWindow{s.Primary, s.Secondary} {
			if cw == nil {
				continue
			}
			if cw.UsedPercent == nil {
				return nil, fmt.Errorf("codex reported no percentage for %s", s.LimitID)
			}
			w := Window{Scope: scope, Period: codexPeriod(cw.WindowDurationMins), Percent: *cw.UsedPercent}
			if cw.ResetsAt != nil {
				w.Resets = time.Unix(*cw.ResetsAt, 0)
			}
			ws = append(ws, w)
		}
	}
	if len(ws) == 0 {
		return nil, fmt.Errorf("codex: %w", errNoWindows)
	}
	// The map has no order: put the all-models limit first, then the rest by name.
	slices.SortStableFunc(ws, func(a, b Window) int {
		return cmp.Or(cmp.Compare(a.Scope, b.Scope), cmp.Compare(a.Period, b.Period))
	})
	return ws, nil
}

func codexPeriod(mins *int) string {
	switch {
	case mins == nil:
		return ""
	case *mins == 7*24*60:
		return "weekly"
	case *mins == 24*60:
		return "daily"
	case *mins%60 == 0:
		return fmt.Sprintf("%dh", *mins/60)
	default:
		return fmt.Sprintf("%dm", *mins)
	}
}
