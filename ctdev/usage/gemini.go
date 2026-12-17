package usage

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// readGemini runs Antigravity's usage command. --log-file stops agy writing a new log each run.
func readGemini(ctx context.Context) ([]Window, error) {
	out, err := output(ctx, "agy", "--log-file", "/dev/null", "usage", "--json")
	if err != nil {
		return nil, geminiFailure(err)
	}
	return parseGemini(out)
}

// geminiFailure tells a signed-out agy from other failures. It exits 1 and prints "Error:
// Please sign in to view account usage. Launch the CLI without arguments to sign in."
func geminiFailure(err error) error {
	if strings.Contains(err.Error(), "Please sign in") {
		return &SignInError{Command: "agy"}
	}
	return err
}

type geminiReply struct {
	Status  string `json:"status"`
	Command struct {
		Data struct {
			Groups []struct {
				Name    string `json:"name"`
				Buckets []struct {
					ID                string     `json:"id"`
					Window            string     `json:"window"`
					RemainingFraction *float64   `json:"remaining_fraction"`
					ResetTime         *time.Time `json:"reset_time"`
				} `json:"buckets"`
			} `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}

// parseGemini reads `agy usage --json`. agy reports what is left; Window holds what is used.
func parseGemini(out []byte) ([]Window, error) {
	var r geminiReply
	if err := json.Unmarshal(out, &r); err != nil {
		return nil, fmt.Errorf("agy printed something that is not JSON: %w", err)
	}
	if r.Status != "SUCCESS" {
		return nil, fmt.Errorf("agy usage reported status %q", r.Status)
	}
	var ws []Window
	for _, g := range r.Command.Data.Groups {
		// agy names its groups "Gemini Models"; the suffix only takes room from the bars.
		scope := strings.TrimSuffix(strings.TrimSuffix(g.Name, " Models"), " models")
		for _, b := range g.Buckets {
			if b.RemainingFraction == nil {
				return nil, fmt.Errorf("agy reported no remaining fraction for %s", b.ID)
			}
			w := Window{Scope: scope, Period: b.Window, Percent: (1 - *b.RemainingFraction) * 100}
			if b.ResetTime != nil {
				w.Resets = *b.ResetTime
			}
			ws = append(ws, w)
		}
	}
	if len(ws) == 0 {
		return nil, fmt.Errorf("agy: %w", errNoWindows)
	}
	return ws, nil
}
