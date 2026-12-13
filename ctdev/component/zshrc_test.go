package component

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// sourceZshrc sources the shipped .zshrc in a fresh HOME, with only the given
// environment, and returns what script prints after it.
func sourceZshrc(t *testing.T, env []string, script string) string {
	t.Helper()
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh not installed")
	}
	src, err := Configs.ReadFile("configs/zsh/.zshrc")
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".zshrc"), src, 0o644); err != nil {
		t.Fatal(err)
	}
	// Oh My Zsh and Pure aren't installed in the test HOME, so sourcing prints
	// errors and prompt's usage for them. Only what script prints matters.
	// /etc/zshenv, which zsh always reads, may point SSH_AUTH_SOCK at the
	// system's own agent (NixOS does), so the shell starts without one.
	cmd := exec.Command(zsh, "-c", `unset SSH_AUTH_SOCK SSH_AGENT_PID; source "$HOME/.zshrc" >/dev/null 2>&1; `+script)
	cmd.Env = append([]string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}, env...)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("zsh: %v", err)
	}
	return strings.TrimSpace(string(out))
}

// Ghostty sends TERM=xterm-ghostty over ssh, which older ncurses lacks. Left
// as is, zsh can't drive the screen: backspace doesn't erase and prompt colors
// print as text.
func TestZshrc_UnknownTermFallsBack(t *testing.T) {
	for term, want := range map[string]string{
		"xterm-ctdev-test-unknown": "xterm-256color",
		"xterm":                    "xterm",
	} {
		if got := sourceZshrc(t, []string{"TERM=" + term}, `print -r -- $TERM`); got != want {
			t.Errorf("TERM=%s: got %s, want %s", term, got, want)
		}
	}
}

// Every shell used to start its own ssh-agent, and each kept running after its
// shell exited. Shells now share one agent on a fixed socket.
func TestZshrc_ShellsShareOneSSHAgent(t *testing.T) {
	if _, err := exec.LookPath("ssh-agent"); err != nil {
		t.Skip("ssh-agent not installed")
	}
	// Not t.TempDir: its path includes the test name, and a Unix socket path
	// must stay under about 100 bytes.
	runtime, err := os.MkdirTemp("", "ctdev")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(runtime) })
	env := []string{"TERM=xterm", "XDG_RUNTIME_DIR=" + runtime}
	shell := func() (sock, pid string) {
		sock, pid, _ = strings.Cut(sourceZshrc(t, env, `print -r -- "$SSH_AUTH_SOCK $SSH_AGENT_PID"`), " ")
		return sock, pid
	}

	sock, pid := shell()
	if pid == "" {
		t.Fatal("first shell started no agent")
	}
	t.Cleanup(func() { exec.Command("kill", pid).Run() })
	if want := filepath.Join(runtime, "ssh-agent.socket"); sock != want {
		t.Errorf("SSH_AUTH_SOCK = %s, want %s", sock, want)
	}

	sock2, pid2 := shell()
	if sock2 != sock || pid2 != "" {
		t.Errorf("second shell: SSH_AUTH_SOCK=%s SSH_AGENT_PID=%s, want %s and no new agent", sock2, pid2, sock)
	}
}
