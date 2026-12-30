package checklist

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestChecklistManagedProfileIsOneOptInAction(t *testing.T) {
	profile := UpdateItem{
		Source: "profile", Name: "Record local request", NewVer: "example @ 1234567",
		Details: "Add gh\nRemove zed",
	}
	newModel := func() Model { return New([]UpdateItem{profile, {Name: "ordinary", Source: "npm"}}) }
	m := newModel()
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	for _, want := range []string{profile.Name, profile.NewVer, "Add gh", "Remove zed"} {
		if !strings.Contains(m.View().Content, want) {
			t.Errorf("missing %q in %q", want, m.View().Content)
		}
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := m.GetResult().Selected; len(got) != 1 || got[0].Name != "ordinary" {
		t.Fatalf("preselected %v", got)
	}
	m = newModel()
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m.Update(tea.KeyPressMsg{Code: tea.KeySpace})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := m.GetResult().Selected; len(got) != 2 || got[0] != profile {
		t.Fatalf("expected one profile action and one ordinary item, got %v", got)
	}
}

func testItems() []UpdateItem {
	return []UpdateItem{
		{Name: "curl", Source: "apt", CurrentVer: "7.88", NewVer: "8.0", IsMajor: true},
		{Name: "git", Source: "apt", CurrentVer: "2.39", NewVer: "2.40"},
		{Name: "zsh-plugins", Source: "git", CurrentVer: "", NewVer: "3 commits behind"},
	}
}

func TestChecklistPreselectsNonRiskyByDefault(t *testing.T) {
	// curl is a major bump, so it must NOT be pre-selected; the other two are.
	m := New(testItems())
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}) // confirm
	result := m.GetResult()
	if result.Quit {
		t.Fatal("expected confirm, not quit")
	}
	if len(result.Selected) != 2 {
		t.Errorf("expected 2 non-risky updates selected by default, got %d (%v)", len(result.Selected), result.Selected)
	}
	for _, it := range result.Selected {
		if it.Name == "curl" {
			t.Error("major update curl should not be pre-selected")
		}
	}
}

func TestChecklistOptInToMajor(t *testing.T) {
	m := New(testItems())
	// Cursor starts on the apt header; down lands on the first item (curl).
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m.Update(tea.KeyPressMsg{Code: tea.KeySpace}) // opt in to the major curl bump
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}) // confirm

	result := m.GetResult()
	if len(result.Selected) != 3 {
		t.Fatalf("expected 3 selected after opting into curl, got %d (%v)", len(result.Selected), result.Selected)
	}
	var hasCurl bool
	for _, it := range result.Selected {
		if it.Name == "curl" {
			hasCurl = true
		}
	}
	if !hasCurl {
		t.Error("curl should have been selected after toggling it on")
	}
}

func TestChecklistSelectNone(t *testing.T) {
	m := New(testItems())
	m.Update(tea.KeyPressMsg{Code: 'A', Text: "A"}) // none
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})   // confirm
	if got := len(m.GetResult().Selected); got != 0 {
		t.Errorf("expected 0 selected after 'A', got %d", got)
	}
}

func TestChecklistQuit(t *testing.T) {
	m := New(testItems())
	m.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
	if !m.GetResult().Quit {
		t.Error("expected quit result")
	}
}

func TestSourceLabelFallback(t *testing.T) {
	if got := sourceLabel("custom-source"); got != "custom-source" {
		t.Errorf("sourceLabel(unknown) = %q, want raw key fallback", got)
	}
	if got := sourceLabel("apt"); got == "" || got == "apt" {
		t.Errorf("sourceLabel(apt) = %q, want descriptive label", got)
	}
}
