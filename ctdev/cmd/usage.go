package cmd

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	tuiusage "github.com/ConnerTechnology/ctdev/ctdev/tui/usage"
	"github.com/ConnerTechnology/ctdev/ctdev/usage"
	"github.com/charmbracelet/x/ansi"
	"github.com/spf13/cobra"
)

var usageCmd = &cobra.Command{
	Use:   "usage",
	Short: "Show how much of your Claude, ChatGPT and Antigravity limits you have used",
	Long: `Show how much of each AI subscription limit you have used, and when it resets.

The screen reads the claude, codex and agy CLIs once a minute; r reads them now, v changes the
layout and q quits. With --batch, or when output is not a terminal, it reads them once, prints
the result and exits non-zero only if none could be read.`,
	Args: cobra.NoArgs,
	RunE: runUsage,
}

func init() {
	rootCmd.AddCommand(usageCmd)
}

func runUsage(cmd *cobra.Command, _ []string) error {
	if isBatchMode() {
		return printUsage(cmd.Context(), usage.Providers())
	}
	ctx, cancel := context.WithCancel(cmd.Context())
	defer cancel()
	// Wait for every read to end after the screen closes: cancelling kills their children, and
	// waiting makes sure that happened before ctdev exits and leaves none running.
	var reads sync.WaitGroup
	providers := usage.Providers()
	for i, p := range providers {
		providers[i].Read = func(ctx context.Context) ([]usage.Window, error) {
			reads.Add(1)
			defer reads.Done()
			return p.Read(ctx)
		}
	}
	_, err := tea.NewProgram(tuiusage.New(ctx, providers, time.Now), tea.WithContext(ctx)).Run()
	cancel()
	reads.Wait()
	return err
}

// printUsage reads every provider at once and prints one plain screen.
func printUsage(ctx context.Context, providers []usage.Provider) error {
	readings := make([]tuiusage.Reading, len(providers))
	var wg sync.WaitGroup
	for i, p := range providers {
		wg.Go(func() {
			ws, err := p.Read(ctx)
			readings[i] = tuiusage.Reading{Name: p.Product, Windows: ws, Err: err}
		})
	}
	wg.Wait()
	width, _ := infoTerminalSize()
	fmt.Println(ansi.Strip(tuiusage.RenderOnce(readings, time.Now(), width)))
	for _, r := range readings {
		if r.Err == nil {
			return nil
		}
	}
	return errors.New("no provider's usage could be read")
}
