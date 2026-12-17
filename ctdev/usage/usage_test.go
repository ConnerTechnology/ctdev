package usage

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseClaude(t *testing.T) {
	reset := time.Date(2030, 1, 5, 12, 0, 0, 500000000, time.UTC)
	tests := []struct {
		name    string
		out     string
		want    []Window
		wantErr string
	}{
		{
			name: "all-models and scoped limits",
			out: `{"type":"system","subtype":"init"}
{"type":"assistant","usage_report":{"rate_limits":{"limits":[` +
				`{"kind":"session_all","group":"session","percent":42.5,"resets_at":"2030-01-05T12:00:00.5+00:00","scope":null},` +
				`{"kind":"weekly_scoped","group":"weekly","percent":7,"resets_at":null,"scope":{"model":{"display_name":"Example Model"},"surface":null}}` +
				`]}}}
{"type":"result","is_error":false,"result":""}`,
			want: []Window{
				{Period: "5h", Percent: 42.5, Resets: reset},
				{Scope: "Example Model", Period: "weekly", Percent: 7},
			},
		},
		{
			name: "absent optional fields",
			out:  `{"usage_report":{"rate_limits":{"limits":[{"kind":"weekly_all","group":"weekly","percent":0}]}}}`,
			want: []Window{{Period: "weekly", Percent: 0}},
		},
		{
			name: "scope without a model is still scoped",
			out:  `{"usage_report":{"rate_limits":{"limits":[{"kind":"weekly_surface","group":"weekly","percent":3,"scope":{"model":null}}]}}}`,
			want: []Window{{Scope: "weekly_surface", Period: "weekly", Percent: 3}},
		},
		{
			name:    "no subscription limits",
			out:     `{"usage_report":{"rate_limits":null}}`,
			wantErr: "no subscription limits",
		},
		{
			name:    "empty limits",
			out:     `{"usage_report":{"rate_limits":{"limits":[]}}}`,
			wantErr: "named no limits",
		},
		{
			name:    "missing percentage",
			out:     `{"usage_report":{"rate_limits":{"limits":[{"kind":"weekly_all","group":"weekly","percent":null}]}}}`,
			wantErr: "no percentage for weekly_all",
		},
		{
			name:    "error result",
			out:     `{"type":"result","is_error":true,"result":"Example failure"}`,
			wantErr: "claude: Example failure",
		},
		{
			name:    "not JSON",
			out:     "Error: something went wrong\n",
			wantErr: "no usage report",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseClaude([]byte(tt.out))
			checkParse(t, got, err, tt.want, tt.wantErr)
		})
	}
}

func TestParseCodex(t *testing.T) {
	tests := []struct {
		name    string
		line    string
		want    []Window
		wantErr string
	}{
		{
			name: "limits by id, all-models first",
			line: `{"id":2,"result":{"rateLimitsByLimitId":{` +
				`"zz_model":{"limitId":"zz_model","limitName":"Example Model","primary":{"usedPercent":12,"windowDurationMins":300,"resetsAt":1893456000},"secondary":null},` +
				`"codex":{"limitId":"codex","limitName":null,"primary":{"usedPercent":0.4,"windowDurationMins":10080,"resetsAt":1893456000},"secondary":{"usedPercent":55,"windowDurationMins":300,"resetsAt":null}}` +
				`}}}`,
			want: []Window{
				{Period: "5h", Percent: 55},
				{Period: "weekly", Percent: 0.4, Resets: time.Unix(1893456000, 0)},
				{Scope: "Example Model", Period: "5h", Percent: 12, Resets: time.Unix(1893456000, 0)},
			},
		},
		{
			name: "null map falls back to rateLimits, null duration and reset",
			line: `{"id":2,"result":{"rateLimits":{"limitId":"codex","primary":{"usedPercent":20,"windowDurationMins":null,"resetsAt":null}},"rateLimitsByLimitId":null}}`,
			want: []Window{{Percent: 20}},
		},
		{
			name: "unnamed model limit uses its id",
			line: `{"id":2,"result":{"rateLimitsByLimitId":{"other":{"limitId":"other","primary":{"usedPercent":1,"windowDurationMins":1440}}}}}`,
			want: []Window{{Scope: "other", Period: "daily", Percent: 1}},
		},
		{
			name:    "error reply",
			line:    `{"id":2,"error":{"code":-32600,"message":"Example error"}}`,
			wantErr: "codex: Example error",
		},
		{
			name:    "empty limits",
			line:    `{"id":2,"result":{"rateLimits":null,"rateLimitsByLimitId":{}}}`,
			wantErr: "named no limits",
		},
		{
			name:    "missing percentage",
			line:    `{"id":2,"result":{"rateLimitsByLimitId":{"codex":{"limitId":"codex","primary":{"windowDurationMins":10080}}}}}`,
			wantErr: "no percentage for codex",
		},
		{
			name:    "not JSON",
			line:    `not json`,
			wantErr: "not JSON",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseCodex([]byte(tt.line))
			checkParse(t, got, err, tt.want, tt.wantErr)
		})
	}
}

func TestCodexConverse(t *testing.T) {
	server := strings.Join([]string{
		`{"id":1,"result":{}}`,
		`{"method":"account/updated","params":{}}`,
		`{"id":2,"method":"example/serverRequest","params":{}}`,
		`{"id":2,"result":{"rateLimitsByLimitId":{}}}`,
	}, "\n")
	var sent strings.Builder
	got, err := codexConverse(&sent, strings.NewReader(server))
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"id":2,"result":{"rateLimitsByLimitId":{}}}`; string(got) != want {
		t.Errorf("reply = %s, want %s", got, want)
	}
	if !strings.Contains(sent.String(), `"method":"initialized"`) || !strings.Contains(sent.String(), `"account/rateLimits/read"`) {
		t.Errorf("sent %q, want initialize, initialized and the rate-limit read", sent.String())
	}

	_, err = codexConverse(&sent, strings.NewReader(`{"id":1,"error":{"message":"Example sign-in error"}}`))
	if err == nil || !strings.Contains(err.Error(), "Example sign-in error") {
		t.Errorf("failed initialize: err = %v", err)
	}
	_, err = codexConverse(&sent, strings.NewReader(`{"id":1,"result":{}}`))
	if err == nil || !strings.Contains(err.Error(), "before answering") {
		t.Errorf("server exits early: err = %v", err)
	}
}

func TestParseGemini(t *testing.T) {
	reset := time.Date(2030, 1, 5, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		name    string
		out     string
		want    []Window
		wantErr string
	}{
		{
			name: "groups and buckets, used from remaining",
			out: `{"status":"SUCCESS","command":{"data":{"groups":[` +
				`{"name":"Example Models","buckets":[{"id":"ex-weekly","window":"weekly","remaining_fraction":0.75,"reset_time":"2030-01-05T10:00:00Z"}]},` +
				`{"name":"Other Models","buckets":[{"id":"other-5h","window":"5h","remaining_fraction":1}]}` +
				`]}}}`,
			want: []Window{
				{Scope: "Example", Period: "weekly", Percent: 25, Resets: reset},
				{Scope: "Other", Period: "5h", Percent: 0},
			},
		},
		{
			name:    "error status",
			out:     `{"status":"ERROR"}`,
			wantErr: `status "ERROR"`,
		},
		{
			name:    "empty groups",
			out:     `{"status":"SUCCESS","command":{"data":{"groups":[]}}}`,
			wantErr: "named no limits",
		},
		{
			name:    "missing remaining fraction",
			out:     `{"status":"SUCCESS","command":{"data":{"groups":[{"name":"Example Models","buckets":[{"id":"ex-weekly","window":"weekly"}]}]}}}`,
			wantErr: "no remaining fraction for ex-weekly",
		},
		{
			name:    "not JSON",
			out:     "Please sign in\n",
			wantErr: "not JSON",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseGemini([]byte(tt.out))
			checkParse(t, got, err, tt.want, tt.wantErr)
		})
	}
}

// The fixtures are what each CLI printed, signed out, run as its reader runs it with an empty
// home directory.
func TestSignedOut(t *testing.T) {
	fixture := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	agyExit := errors.New("exit status 1")
	for _, tt := range []struct {
		name    string
		read    func() ([]Window, error)
		command string
	}{
		{"claude /usage", func() ([]Window, error) { return parseClaude(fixture("claude-signed-out.jsonl")) }, "claude then /login"},
		{"claude model turn", func() ([]Window, error) { return parseClaude(fixture("claude-not-logged-in.jsonl")) }, "claude then /login"},
		{"codex", func() ([]Window, error) { return parseCodex(bytes.TrimSpace(fixture("codex-signed-out.jsonl"))) }, "codex login"},
		{"agy", func() ([]Window, error) {
			return nil, geminiFailure(runError(context.Background(), "agy", agyExit, string(fixture("agy-signed-out.stderr"))))
		}, "agy"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ws, err := tt.read()
			var signIn *SignInError
			if !errors.As(err, &signIn) || ws != nil {
				t.Fatalf("got %+v, %v; want a SignInError", ws, err)
			}
			if signIn.Command != tt.command {
				t.Errorf("command = %q, want %q", signIn.Command, tt.command)
			}
		})
	}

	// Other failures are not a sign-in.
	for _, err := range []error{
		mustFail(parseClaude([]byte("Error: something went wrong\n"))),
		mustFail(parseCodex([]byte(`{"id":2,"error":{"code":-32600,"message":"Example error"}}`))),
		geminiFailure(runError(context.Background(), "agy", agyExit, "Error: Example failure")),
	} {
		var signIn *SignInError
		if errors.As(err, &signIn) {
			t.Errorf("%v should not be a SignInError", err)
		}
	}
}

func mustFail(_ []Window, err error) error { return err }

func checkParse(t *testing.T, got []Window, err error, want []Window, wantErr string) {
	t.Helper()
	if wantErr != "" {
		if err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Fatalf("err = %v, want one containing %q", err, wantErr)
		}
		if got != nil {
			t.Errorf("windows = %+v alongside an error", got)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Fatalf("got %d windows %+v, want %d %+v", len(got), got, len(want), want)
	}
	for i := range want {
		g, w := got[i], want[i]
		if g.Scope != w.Scope || g.Period != w.Period || g.Percent != w.Percent || !g.Resets.Equal(w.Resets) {
			t.Errorf("window %d = %+v, want %+v", i, g, w)
		}
	}
}

func TestClaudeTextFallback(t *testing.T) {
	text := "Current session: 7% used · resets 3:30pm (Asia/Tokyo)\n" +
		"Current week (all models): 12% used · day 1 of 7 · resets Jan 3 at 6am (Asia/Tokyo)\n" +
		"Current week (Example only): 0% used\nLast 24h · 5 requests\n  89%  of something"
	loc, err := time.LoadLocation("Asia/Tokyo")
	if err != nil {
		t.Skip("no time zone data:", err)
	}
	got := claudeTextWindows(text, time.Date(2030, 12, 30, 16, 0, 0, 0, loc))
	want := []Window{
		{Period: "5h", Percent: 7, Resets: time.Date(2030, 12, 30, 15, 30, 0, 0, loc)},
		{Period: "weekly", Percent: 12, Resets: time.Date(2031, 1, 3, 6, 0, 0, 0, loc)},
		{Scope: "Example", Period: "weekly"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d windows, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		g := got[i]
		if g.Scope != w.Scope || g.Period != w.Period || g.Percent != w.Percent || !g.Resets.Equal(w.Resets) {
			t.Errorf("window %d = %+v, want %+v", i, g, w)
		}
	}

	out := `{"type":"assistant","usage_report":{"rate_limits":{"limits":null}}}` + "\n" +
		`{"type":"result","result":"Current week (all models): 12% used"}` + "\n"
	ws, err := parseClaude([]byte(out))
	if err != nil || len(ws) != 1 || ws[0].Percent != 12 {
		t.Errorf("an empty list with text limits = %+v, %v; want 12%% weekly", ws, err)
	}
}

func TestClaudeTextResetIsTheNearestOne(t *testing.T) {
	at := func(y int, mo time.Month, d, h, m int) time.Time { return time.Date(y, mo, d, h, m, 0, 0, time.UTC) }
	for _, tt := range []struct {
		when      string
		now, want time.Time
	}{
		{"3:30pm", at(2030, 1, 5, 15, 45), at(2030, 1, 5, 15, 30)},
		{"2am", at(2030, 1, 5, 23, 0), at(2030, 1, 6, 2, 0)},
		{"11pm", at(2030, 1, 6, 1, 0), at(2030, 1, 5, 23, 0)},
		{"Dec 31 at 11pm", at(2031, 1, 1, 0, 30), at(2030, 12, 31, 23, 0)},
		{"Jan 3 at 6am", at(2030, 12, 30, 0, 0), at(2031, 1, 3, 6, 0)},
	} {
		if got := claudeTextReset(tt.when, "UTC", tt.now); !got.Equal(tt.want) {
			t.Errorf("%q at %v = %v, want %v", tt.when, tt.now, got, tt.want)
		}
	}
}
