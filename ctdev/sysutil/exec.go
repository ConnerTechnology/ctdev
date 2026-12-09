package sysutil

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Run executes a command, routing output to opts.Stdout and respecting
// ctx for cancellation. If opts.DryRun, prints the command without executing.
func Run(ctx context.Context, o Opts, name string, args ...string) error {
	return RunEnv(ctx, o, nil, name, args...)
}

// RunEnv is Run with extra KEY=VALUE entries added to the environment.
func RunEnv(ctx context.Context, o Opts, env []string, name string, args ...string) error {
	if o.DryRun {
		prefix := ""
		if len(env) > 0 {
			prefix = strings.Join(env, " ") + " "
		}
		fmt.Fprintf(o.Stdout, "[dry-run] %s%s %s\n", prefix, name, strings.Join(args, " "))
		return nil
	}
	cmd := exec.CommandContext(ctx, name, args...)
	// A separate process group would background an interactive terminal reader.
	if o.Stdin == nil {
		configureProcessGroup(cmd)
	}
	cmd.Stdin = o.Stdin
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	cmd.Stdout = o.Stdout
	cmd.Stderr = o.Stdout
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w", commandLabel(name, args), err)
	}
	return nil
}

// commandLabel names the command for an error message. A bare "exit status 1"
// is useless by the time it reaches a summary screen, and for a sudo invocation
// the interesting name is the wrapped command, not "sudo" — so skip past sudo's
// own flags (`-n`) to find it, and past an `env VAR=value` prefix (APTGet's).
func commandLabel(name string, args []string) string {
	prefix, rest := "", append([]string{name}, args...)
	if name == "sudo" {
		prefix, rest = "sudo ", args
		for len(rest) > 0 && strings.HasPrefix(rest[0], "-") {
			rest = rest[1:]
		}
	}
	if len(rest) > 0 && rest[0] == "env" {
		rest = rest[1:]
		for len(rest) > 0 && strings.Contains(rest[0], "=") {
			rest = rest[1:]
		}
	}
	if len(rest) == 0 {
		return name
	}
	return prefix + rest[0]
}

// SudoRun executes a command with root privileges — through sudo as a normal
// user, directly when we already are root. Containers routinely run as root
// with no sudo installed at all, where wrapping unconditionally would fail on
// "sudo: executable file not found".
func SudoRun(ctx context.Context, o Opts, name string, args ...string) error {
	if IsRoot() {
		return Run(ctx, o, name, args...)
	}
	// Say what's missing rather than letting exec report `"sudo": executable
	// file not found` — a container image without sudo is the common cause.
	if !o.DryRun && !CommandExists("sudo") {
		return fmt.Errorf("%s needs root, but there is no sudo to run it with", name)
	}
	argv := sudoArgv(o.NoSudoPrompt, name, args)
	return Run(ctx, o, argv[0], argv[1:]...)
}
