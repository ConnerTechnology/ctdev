package cmd

import "testing"

// The scanner offers the pinned TLA+ tools only over an older installed jar.
func TestTLAPlusUpdate(t *testing.T) {
	for _, tc := range []struct {
		name, installed, pinned string
		want                    bool
	}{
		{"not installed", "", "1.7.4", false},
		{"older jar", "1.7.3", "1.7.4", true},
		{"pinned jar", "1.7.4", "1.7.4", false},
		{"newer jar than the pin", "1.8.0", "1.7.4", false},
	} {
		items := tlaplusUpdate(tc.installed, tc.pinned)
		if got := len(items) == 1; got != tc.want {
			t.Errorf("%s: got %v, want an update %v", tc.name, items, tc.want)
			continue
		}
		if tc.want {
			if it := items[0]; it.Name != "tlaplus" || it.Source != "cli" || it.CurrentVer != tc.installed || it.NewVer != tc.pinned {
				t.Errorf("%s: got %+v", tc.name, it)
			}
			if _, ok := cliUpdateStep(items[0]); !ok {
				t.Errorf("%s: no update step applies the tlaplus item", tc.name)
			}
		}
	}
}
