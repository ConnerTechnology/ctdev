package setup

import (
	"encoding/json"
	"reflect"
	"testing"
)

// daemonJSON as ctdev's docker install writes it, plus a key the owner added.
const ownersDaemonJSON = `{
  "log-driver": "json-file",
  "log-opts": {"max-size": "10m", "max-file": "3"},
  "data-root": "/srv/docker"
}`

func decode(t *testing.T, data []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("not valid JSON: %v\n%s", err, data)
	}
	return m
}

func TestKeepForwardingMergesIntoExistingKeys(t *testing.T) {
	got, err := withKeepForwarding([]byte(ownersDaemonJSON), true)
	if err != nil {
		t.Fatal(err)
	}
	want := decode(t, []byte(ownersDaemonJSON))
	want["ip-forward-no-drop"] = true
	if g := decode(t, got); !reflect.DeepEqual(g, want) {
		t.Errorf("got %v, want %v", g, want)
	}
	if v := keepForwardingValue(got); v != "enabled" {
		t.Errorf("detected %q after enabling, want enabled", v)
	}
}

func TestKeepForwardingOffRemovesOnlyItsKey(t *testing.T) {
	on, err := withKeepForwarding([]byte(ownersDaemonJSON), true)
	if err != nil {
		t.Fatal(err)
	}
	off, err := withKeepForwarding(on, false)
	if err != nil {
		t.Fatal(err)
	}
	if g, want := decode(t, off), decode(t, []byte(ownersDaemonJSON)); !reflect.DeepEqual(g, want) {
		t.Errorf("got %v, want the owner's keys unchanged: %v", g, want)
	}
	if v := keepForwardingValue(off); v != "disabled" {
		t.Errorf("detected %q after disabling, want disabled", v)
	}
}

// A missing daemon.json is applied as an empty one.
func TestKeepForwardingOnEmptyConfig(t *testing.T) {
	got, err := withKeepForwarding([]byte("{}"), true)
	if err != nil {
		t.Fatal(err)
	}
	if g := decode(t, got); !reflect.DeepEqual(g, map[string]any{"ip-forward-no-drop": true}) {
		t.Errorf("got %v", g)
	}
}

// A daemon.json ctdev can't parse is the owner's to fix: it is never replaced.
func TestKeepForwardingRefusesUnreadableConfig(t *testing.T) {
	for _, bad := range []string{`{"log-driver": "json-file",}`, `null`, `[]`, ``} {
		if _, err := withKeepForwarding([]byte(bad), true); err == nil {
			t.Errorf("withKeepForwarding(%q) should refuse", bad)
		}
		if v := keepForwardingValue([]byte(bad)); v != ValueUnknown {
			t.Errorf("keepForwardingValue(%q) = %q, want %q", bad, v, ValueUnknown)
		}
	}
}

func TestKeepForwardingValue(t *testing.T) {
	for in, want := range map[string]string{
		`{}`:                             "disabled",
		`{"ip-forward-no-drop": false}`:  "disabled",
		`{"ip-forward-no-drop": "true"}`: "disabled",
		`{"ip-forward-no-drop": true}`:   "enabled",
	} {
		if got := keepForwardingValue([]byte(in)); got != want {
			t.Errorf("keepForwardingValue(%s) = %q, want %q", in, got, want)
		}
	}
}
