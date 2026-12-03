package cmd

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"

	"github.com/ConnerTechnology/ctdev/ctdev/setup"
	"github.com/ConnerTechnology/ctdev/ctdev/sysutil"
	"github.com/ConnerTechnology/ctdev/ctdev/tui/styles"
)

// slugDescriptions maps slugs to human-readable descriptions for the wizard header.
// New slugs don't need an entry — the raw slug is used as a fallback.
var slugDescriptions = map[string]string{
	"gpu":       "GPU & NVIDIA",
	"boot":      "Boot (GRUB)",
	"power":     "Power & Sleep",
	"keyboard":  "Keyboard",
	"mouse":     "Mouse & Pointer",
	"audio":     "Audio",
	"bluetooth": "Bluetooth",
	"desktop":   "Desktop",
	"network":   "Network & WiFi",
	"storage":   "Storage",
	"ssh":       "SSH & Remote Access",
	"pihole":    "Pi-hole DNS",
	"caddy":     "Caddy reverse proxy",
	"docker":    "Docker",
}

// slugOrder is derived from setup.Registry so adding a setting with a brand
// new slug automatically yields a matching `ctdev configure <slug>` subcommand
// and wizard step — no hand-kept list to drift from.
var slugOrder = setup.Slugs(setup.Registry)

// slugDescription returns a human-readable label for a slug, falling back to
// the slug itself when no mapping exists.
func slugDescription(slug string) string {
	if d := slugDescriptions[slug]; d != "" {
		return d
	}
	return slug
}

// wizardLabelWidth is the narrowest --show label column; a category with a
// longer setting name widens it so plain names never wrap.
const wizardLabelWidth = 26

var wizardValueStyle = styles.Value
var wizardHeaderStyle = styles.Header

// runCategoryWizard runs the interactive wizard for a single category slug.
func runCategoryWizard(ctx context.Context, slug string, showOnly bool) error {
	return runCategoryWizardOn(ctx, setup.Registry, slug, showOnly)
}

// runCategoryBatch applies a category's settings non-interactively at their
// recommended defaults. Used by bootstrap (`ctdev configure <slug> --batch`).
// Idempotent: applySettings skips settings already at their desired value.
func runCategoryBatch(ctx context.Context, slug string) error {
	return runCategoryBatchAdjusted(ctx, slug, nil)
}

// runCategoryBatchAdjusted is runCategoryBatch with adjust, when not nil,
// changing the desired values before they're applied, for flags that name a
// value (`configure storage --swapfile-size`).
func runCategoryBatchAdjusted(ctx context.Context, slug string, adjust func([]setup.SettingState) error) error {
	settings := setup.FilterBySlug(setup.Registry, slug)
	settings = setup.FilterByHardware(settings)
	if len(settings) == 0 {
		fmt.Printf("  %s\n", styles.Dimmed.Render(fmt.Sprintf("No applicable %s settings on this hardware.", slugDescription(slug))))
		return nil
	}
	fmt.Println(wizardHeaderStyle.Render(slugDescription(slug) + " (batch — applying recommended values)"))
	states := setup.InitStates(ctx, settings)
	if adjust != nil {
		if err := adjust(states); err != nil {
			return err
		}
	}
	retireRemovedSettings(ctx, slug)
	return applySettings(ctx, states, flagForce, flagDryRun, flagVerbose)
}

// retireRemovedSettings turns off the settings slug's category no longer
// offers wherever ctdev turned them on (CTD-178). Every run of a category
// that can change the machine calls it, whether or not a setting changes.
func retireRemovedSettings(ctx context.Context, slug string) {
	if slug != "ssh" {
		return
	}
	o := sysutil.Opts{Stdout: os.Stdout, DryRun: flagDryRun}
	if err := setup.RetireRemovedSSHSettings(ctx, o); err != nil {
		fmt.Printf("  ✗ %v\n", err)
	}
}

// runCategoryWizardOn is the testable core of runCategoryWizard — it takes an
// explicit registry so tests can supply a fixture without mutating global
// state.
func runCategoryWizardOn(ctx context.Context, registry []setup.Setting, slug string, showOnly bool) error {
	settings := setup.FilterBySlug(registry, slug)
	settings = setup.FilterByHardware(settings)
	if len(settings) == 0 {
		fmt.Printf("  %s\n\n",
			styles.Dimmed.Render(fmt.Sprintf("No applicable %s settings on this hardware.", slugDescription(slug))))
		return nil
	}

	states := setup.InitStates(ctx, settings)

	fmt.Println(wizardHeaderStyle.Render(slugDescription(slug)))
	fmt.Println()

	if showOnly {
		width := wizardLabelWidth
		for i := range states {
			width = max(width, len(states[i].Setting.Name)+1)
		}
		for i := range states {
			showSetting(&states[i], width)
		}
		fmt.Println()
		return nil
	}

	retireRemovedSettings(ctx, slug)

	var changed []int
	for i := range states {
		wasChanged, err := promptSetting(ctx, &states[i])
		if err != nil {
			return err
		}
		if wasChanged {
			changed = append(changed, i)
		}
	}

	if len(changed) == 0 {
		fmt.Println(styles.Dimmed.Render("  No changes."))
		fmt.Println()
		return nil
	}

	// Show summary and confirm
	fmt.Println()
	fmt.Println(styles.Dimmed.Render("  Changes:"))
	for _, idx := range changed {
		s := &states[idx]
		fmt.Printf("    %s: %s → %s\n", s.Setting.Name,
			styles.Dimmed.Render(s.CurrentValue),
			wizardValueStyle.Render(s.DesiredValue))
	}
	fmt.Println()

	if !flagDryRun {
		yes, err := promptYesNoCtx(ctx, "Apply?", true)
		if err != nil {
			return err
		}
		if !yes {
			fmt.Println(styles.Dimmed.Render("  Skipped."))
			fmt.Println()
			return nil
		}
	}

	return applySettings(ctx, states, flagForce, flagDryRun, flagVerbose)
}

// showSetting displays the current value of a setting (read-only), with its
// name in a label column width wide.
func showSetting(state *setup.SettingState, width int) {
	s := state.Setting
	label := styles.Label(width).Render(s.Name)
	value := wizardValueStyle.Render(setup.DisplayValue(s, state.CurrentValue))

	marker := ""
	if state.NotNeeded != "" {
		marker = styles.Dimmed.Render(fmt.Sprintf(" (not needed: %s)", state.NotNeeded))
	} else if s.Default != "" && state.CurrentValue != s.Default {
		marker = styles.Dimmed.Render(fmt.Sprintf(" (recommended: %s)", setup.DisplayValue(s, s.Default)))
	}
	fmt.Printf("  %s %s%s\n", label, value, marker)
	if s.Description != "" {
		fmt.Printf("  %s\n", styles.Dimmed.Render(s.Description))
	}
}

// promptSetting interactively prompts the user for a setting value.
// Returns true if the value was changed from the current value.
func promptSetting(ctx context.Context, state *setup.SettingState) (bool, error) {
	s := state.Setting

	fmt.Printf("  %s\n", wizardValueStyle.Render(s.Name))
	fmt.Printf("  %s\n", styles.Dimmed.Render(s.Description))
	current := state.CurrentValue
	if state.NotNeeded == "" && s.Default != "" && s.Default != current {
		// Default is documented as "our recommended value" — say so; --batch
		// applies exactly these.
		fmt.Printf("  %s %s %s\n", styles.Dimmed.Render("Current:"), setup.DisplayValue(s, current),
			styles.Dimmed.Render(fmt.Sprintf("(recommended: %s)", setup.DisplayValue(s, s.Default))))
	} else {
		fmt.Printf("  %s %s\n", styles.Dimmed.Render("Current:"), setup.DisplayValue(s, current))
	}

	// One-way settings (install/enable actions with no off path) get a single
	// honest question instead of an enable/disable choice the apply layer
	// can't deliver on.
	if s.OneWay {
		if s.NoOffSwitch != "" {
			fmt.Printf("  %s\n", styles.Dimmed.Render("No off switch: "+s.NoOffSwitch))
		}
		if current == s.Default {
			fmt.Printf("  %s\n\n", styles.Dimmed.Render("Already "+current+" — nothing to do."))
			state.Enabled = false
			return false, nil
		}
		question := fmt.Sprintf("Apply now (→ %s)?", s.Default)
		if state.NotNeeded != "" {
			fmt.Printf("  %s\n", styles.Dimmed.Render("Not needed on this machine: "+state.NotNeeded+"."))
			question = fmt.Sprintf("Apply anyway (→ %s)?", s.Default)
		}
		yes, err := promptYesNoCtx(ctx, question, false)
		if err != nil {
			return false, err
		}
		fmt.Println()
		if !yes {
			state.Enabled = false
			return false, nil
		}
		state.DesiredValue = s.Default
		state.Enabled = true
		return true, nil
	}

	// A setting this machine doesn't need stays out of the apply set unless
	// asked for.
	if state.NotNeeded != "" {
		fmt.Printf("  %s\n", styles.Dimmed.Render("Not needed on this machine: "+state.NotNeeded+"."))
		yes, err := promptYesNoCtx(ctx, "Change it anyway?", false)
		if err != nil {
			return false, err
		}
		if !yes {
			fmt.Println()
			state.Enabled = false
			return false, nil
		}
	}

	var newValue string
	var err error

	switch s.Control {
	case setup.ControlToggle:
		newValue, err = promptToggle(ctx, state)
	case setup.ControlPicker:
		newValue, err = promptPicker(ctx, state)
	case setup.ControlSlider:
		newValue, err = promptSlider(ctx, state)
	case setup.ControlMultiPick:
		newValue, err = promptMultiPick(ctx, state)
	}
	if err != nil {
		return false, err
	}

	fmt.Println()

	if newValue == "" || newValue == state.CurrentValue {
		state.Enabled = false
		return false, nil
	}

	state.DesiredValue = newValue
	state.Enabled = true
	return true, nil
}

// promptToggle prompts for a toggle setting (true/false, enabled/disabled, etc).
func promptToggle(ctx context.Context, state *setup.SettingState) (string, error) {
	s := state.Setting

	// Determine the toggle pair from the default value.
	pairs := [][]string{
		{"true", "false"},
		{"false", "true"},
		{"enabled", "disabled"},
		{"disabled", "enabled"},
		{"installed", "not installed"},
		{"not installed", "installed"},
		{"signed", "unsigned"},
		{"unsigned", "signed"},
		{"active", "inactive"},
		{"inactive", "active"},
	}

	var onVal, offVal string
	for _, pair := range pairs {
		if s.Default == pair[0] || state.CurrentValue == pair[0] {
			onVal, offVal = pair[0], pair[1]
			break
		}
	}
	if onVal == "" {
		onVal, offVal = s.Default, "other"
	}

	currentIsOn := state.CurrentValue == onVal
	defaultChoice := "1"
	if !currentIsOn {
		defaultChoice = "2"
	}

	fmt.Printf("    1) %s\n", onVal)
	fmt.Printf("    2) %s\n", offVal)
	fmt.Printf("  Select [%s]: ", defaultChoice)

	input, ok := readLineCtx(ctx)
	if !ok {
		return "", errPromptCancelled
	}
	if input == "" {
		return state.CurrentValue, nil // keep current
	}

	switch input {
	case "1":
		return onVal, nil
	case "2":
		return offVal, nil
	default:
		fmt.Println(styles.Dimmed.Render("  Invalid choice, keeping current value."))
		return state.CurrentValue, nil
	}
}

// promptPicker prompts for a picker setting with multiple choices.
func promptPicker(ctx context.Context, state *setup.SettingState) (string, error) {
	s := state.Setting

	defaultIdx := 1
	matched := false
	for i, c := range s.Choices {
		marker := " "
		if c.Value == state.CurrentValue {
			marker = "*"
			defaultIdx = i + 1
			matched = true
		}
		fmt.Printf("   %s%d) %s — %s\n", marker, i+1, c.Value, styles.Dimmed.Render(c.Description))
	}
	// Enter keeps the current value, so when it matches no choice the prompt
	// names that value rather than a choice number.
	enterLabel := strconv.Itoa(defaultIdx)
	if !matched && state.CurrentValue != "" {
		enterLabel = state.CurrentValue
	}
	fmt.Printf("  Select [%s]: ", enterLabel)

	input, ok := readLineCtx(ctx)
	if !ok {
		return "", errPromptCancelled
	}
	if input == "" {
		return state.CurrentValue, nil
	}

	n, err := strconv.Atoi(input)
	if err != nil || n < 1 || n > len(s.Choices) {
		fmt.Println(styles.Dimmed.Render("  Invalid choice, keeping current value."))
		return state.CurrentValue, nil
	}
	return s.Choices[n-1].Value, nil
}

// promptMultiPick lists this machine's choices with the checked ones marked
// and reads the numbers to check. The answer replaces the whole selection;
// Enter keeps it, and 0 or "none" checks nothing.
func promptMultiPick(ctx context.Context, state *setup.SettingState) (string, error) {
	s := state.Setting
	var choices []setup.PickerChoice
	if s.ChoicesFunc != nil {
		choices = s.ChoicesFunc(ctx)
	}
	if len(choices) == 0 {
		fmt.Println(styles.Dimmed.Render("  Nothing to choose from on this machine."))
		return state.CurrentValue, nil
	}

	checked := make(map[string]bool)
	for _, v := range setup.SplitPicks(state.CurrentValue) {
		checked[v] = true
	}
	for i, c := range choices {
		box := "[ ]"
		if checked[c.Value] {
			box = "[x]"
		}
		fmt.Printf("    %s %d) %s %s\n", box, i+1, c.Value, styles.Dimmed.Render("— "+c.Description))
	}
	fmt.Printf("  %s ", styles.Dimmed.Render("Numbers to check, e.g. 1 3 (0 for none) [keep]:"))

	input, ok := readLineCtx(ctx)
	if !ok {
		return "", errPromptCancelled
	}
	if input == "" {
		return state.CurrentValue, nil
	}
	if input == "0" || strings.EqualFold(input, "none") {
		return setup.PicksNone, nil
	}

	nums, ok := parsePicks(input, len(choices))
	if !ok {
		fmt.Println(styles.Dimmed.Render("  Invalid choice, keeping current value."))
		return state.CurrentValue, nil
	}
	var picks []string
	for _, n := range nums {
		picks = append(picks, choices[n-1].Value)
	}
	return setup.JoinPicks(picks), nil
}

// promptSlider prompts for a numeric slider setting.
func promptSlider(ctx context.Context, state *setup.SettingState) (string, error) {
	s := state.Setting
	r := s.Slider
	if r == nil {
		return state.CurrentValue, nil
	}

	fmt.Printf("  %s range: %s (step %s)\n",
		styles.Dimmed.Render("Valid"), setup.SliderRangeLabel(r),
		setup.FormatSliderVal(r.Step, r.Step))
	// Enter keeps the current value; when nothing is set yet there is nothing
	// to keep, so Enter takes the recommended value instead.
	enterValue := state.CurrentValue
	if enterValue == "" {
		enterValue = state.DesiredValue
		if enterValue == "" {
			enterValue = s.Default
		}
	}
	fmt.Printf("  %s [%s]: ", styles.Dimmed.Render("Value"), enterValue)

	input, ok := readLineCtx(ctx)
	if !ok {
		return "", errPromptCancelled
	}
	if input == "" {
		return enterValue, nil
	}

	if r.Never && strings.EqualFold(input, setup.SliderNever) {
		return setup.SliderNever, nil
	}
	val, err := strconv.ParseFloat(input, 64)
	if r.Never && err == nil && val == 0 {
		return setup.SliderNever, nil
	}
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) {
		fmt.Printf("  %s\n", styles.Dimmed.Render("Invalid number, keeping current value."))
		return state.CurrentValue, nil
	}

	// Clamp to range
	if val < r.Min {
		val = r.Min
	}
	if val > r.Max {
		val = r.Max
	}
	// Snap to nearest step
	val = math.Round(val/r.Step) * r.Step

	return setup.FormatSliderVal(val, r.Step), nil
}

// applySettings applies changed settings, running post-apply hooks for groups.
func applySettings(ctx context.Context, states []setup.SettingState, force, dryRun, verbose bool) error {
	o := sysutil.Opts{Stdout: os.Stdout, DryRun: dryRun}
	appliedGroups := make(map[string]bool)
	var applied int
	var failures []error

	for i := range states {
		if !states[i].NeedsApply(force) {
			continue
		}
		s := states[i].Setting

		if dryRun {
			fmt.Printf("  [dry-run] %s: %s → %s\n", s.Name, states[i].CurrentValue, states[i].DesiredValue)
			applied++
			continue
		}

		if verbose {
			fmt.Printf("  Applying: %s (%s → %s)\n", s.Name, states[i].CurrentValue, states[i].DesiredValue)
		} else {
			fmt.Printf("  Applying: %s\n", s.Name)
		}

		if s.ApplyFunc != nil {
			if err := s.ApplyFunc(ctx, o, states[i].DesiredValue); err != nil {
				fmt.Printf("  ✗ %s: %v\n", s.Name, err)
				failures = append(failures, fmt.Errorf("%s: %w", s.Name, err))
				continue
			}
		}
		applied++

		if s.ApplyGroup != "" {
			appliedGroups[s.ApplyGroup] = true
		}
	}

	// Run post-apply hooks
	if !dryRun {
		for group := range appliedGroups {
			if hook, ok := setup.PostApplyHooks[group]; ok {
				if err := hook(ctx, o); err != nil {
					fmt.Printf("  ✗ post-apply hook %s: %v\n", group, err)
					failures = append(failures, fmt.Errorf("post-apply hook %s: %w", group, err))
				}
			}
		}
	}

	fmt.Printf("\n  %d applied", applied)
	if len(failures) > 0 {
		fmt.Printf(" · %d failed", len(failures))
	}
	fmt.Println()
	return errors.Join(failures...)
}
