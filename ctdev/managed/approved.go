package managed

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/ConnerTechnology/ctdev/ctdev/profile"
)

// Approved is the selection at a single origin/main commit. Assignment
// sources use slash-separated paths relative to the catalog directory.
type Approved struct {
	Revision   string
	Target     string
	Components []profile.Entry
}

// RenderNixOS renders the fetched selection even after its scratch repo is gone.
func (a Approved) RenderNixOS(username string) (string, error) {
	return (profile.Result{Target: a.Target, Components: a.Components}).RenderNixOS(username)
}

type gitRepo struct {
	dir, origin string
}

// Keep origin URLs (which may include credentials) out of argv and errors.
// Ignore inherited repository selectors so the scratch fetch cannot update
// the caller's refs, object store or index, even when run from a Git hook.
func (r gitRepo) git(ctx context.Context, args ...string) (string, error) {
	flags := []string{"--no-optional-locks", "--no-replace-objects", "--literal-pathspecs", "-c", "core.hooksPath=/dev/null"}
	if r.origin != "" {
		flags = append(flags, "--config-env=remote.origin.url=CTDEV_FETCH_ORIGIN",
			"-c", "remote.origin.promisor=true", "-c", "remote.origin.partialclonefilter=blob:none")
	}
	cmd := exec.CommandContext(ctx, "git", append(flags, args...)...)
	cmd.Dir = r.dir
	// A transport child may still hold Git's output pipes after cancellation.
	cmd.WaitDelay = 2 * time.Second
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "GIT_") || strings.HasPrefix(v, "GIT_CONFIG_GLOBAL=") || strings.HasPrefix(v, "GIT_CONFIG_NOSYSTEM=") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	cmd.Env = append(cmd.Env, "CTDEV_FETCH_ORIGIN="+r.origin, "GIT_TERMINAL_PROMPT=0",
		"GIT_ASKPASS=/bin/false", "GCM_INTERACTIVE=never", "GIT_SSH_COMMAND=ssh -o BatchMode=yes",
		"GIT_ALLOW_PROTOCOL=file:https:ssh")
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		return "", fmt.Errorf("git %s failed: %v", args[0], err)
	}
	return string(out), nil
}

// LatestRevision checks origin/main directly without refreshing the checkout.
func LatestRevision(ctx context.Context, catalogPath string) (string, error) {
	r := gitRepo{dir: filepath.Dir(catalogPath)}
	// Without this check Git can treat "origin" as a relative directory.
	if _, err := r.git(ctx, "remote", "get-url", "origin"); err != nil {
		return "", fmt.Errorf("locate catalog origin: %w", err)
	}
	out, err := r.git(ctx, "ls-remote", "--exit-code", "origin", "refs/heads/main")
	if err != nil {
		return "", fmt.Errorf("check origin/main: %w", err)
	}
	hash, ref, ok := strings.Cut(strings.TrimSuffix(out, "\n"), "\t")
	if !ok || !revisionPattern.MatchString(hash) || ref != "refs/heads/main" {
		return "", fmt.Errorf("unexpected Git response for origin/main")
	}
	return hash, nil
}

// LoadApproved uses the configured checkout only to locate the catalog in
// the repository and get its trusted origin. Never fall back to a local ref.
func LoadApproved(ctx context.Context, catalogPath, machineName string) (Approved, error) {
	local := gitRepo{dir: filepath.Dir(catalogPath)}
	prefix, err := local.git(ctx, "rev-parse", "--show-prefix")
	if err != nil {
		return Approved{}, fmt.Errorf("locate catalog checkout: %w", err)
	}
	origin, err := local.git(ctx, "remote", "get-url", "origin")
	if err != nil {
		return Approved{}, fmt.Errorf("locate catalog origin: %w", err)
	}
	origin = strings.TrimSuffix(origin, "\n")
	if origin == "" || strings.IndexFunc(origin, unicode.IsControl) >= 0 {
		return Approved{}, fmt.Errorf("invalid catalog origin")
	}
	if !filepath.IsAbs(origin) && !strings.Contains(origin, ":") {
		root, err := local.git(ctx, "rev-parse", "--show-toplevel")
		if err != nil {
			return Approved{}, err
		}
		origin = filepath.Join(strings.TrimSuffix(root, "\n"), origin)
	}

	tmp, err := os.MkdirTemp("", "ctdev-approved-*")
	if err != nil {
		return Approved{}, err
	}
	defer os.RemoveAll(tmp)
	repo := gitRepo{dir: tmp}
	if _, err := repo.git(ctx, "init", "--bare", "--template="); err != nil {
		return Approved{}, err
	}
	// Servers supporting partial clones send only the referenced blobs on
	// demand. No checkout, filters, archive substitutions or submodules.
	repo.origin = origin
	if _, err := repo.git(ctx, "fetch", "--depth=1", "--filter=blob:none", "--no-tags",
		"--no-recurse-submodules", "origin", "refs/heads/main:refs/remotes/origin/main"); err != nil {
		return Approved{}, fmt.Errorf("fetch origin/main: %w", err)
	}
	head, err := repo.git(ctx, "rev-parse", "--verify", "refs/remotes/origin/main^{commit}")
	if err != nil {
		return Approved{}, err
	}
	rev := strings.TrimSuffix(head, "\n")
	if !revisionPattern.MatchString(rev) {
		return Approved{}, fmt.Errorf("unexpected Git revision for origin/main")
	}
	base := filepath.Base(catalogPath)
	snapshot := filepath.Join(tmp, "snapshot")
	if err := repo.materialize(ctx, rev, strings.TrimSuffix(prefix, "\n"), base, snapshot); err != nil {
		return Approved{}, err
	}
	c, err := Open(filepath.Join(snapshot, base), machineName)
	if err != nil {
		return Approved{}, err
	}
	m := c.machines[machineName]
	rel, err := filepath.Rel(c.directory(), m.Assignment)
	if err != nil {
		return Approved{}, err
	}
	for _, entry := range m.current.Components {
		for i, src := range entry.Sources {
			if strings.HasPrefix(src, "assignment:") {
				entry.Sources[i] = "assignment:" + filepath.ToSlash(rel)
			}
		}
	}
	return Approved{Revision: rev, Target: m.Target, Components: m.current.Components}, nil
}

// Materialize only the catalog and the assignments and profiles it references.
// Open then performs the same full validation as for a local managed edit.
func (r gitRepo) materialize(ctx context.Context, rev, prefix, base, dst string) error {
	files := map[string]string{}
	read := func(name string) (string, error) {
		if strings.IndexFunc(name, unicode.IsControl) >= 0 || !filepath.IsLocal(name) || filepath.Clean(name) != name || !strings.HasSuffix(name, ".toml") {
			return "", fmt.Errorf("invalid approved TOML path %q", name)
		}
		if content, ok := files[name]; ok {
			return content, nil
		}
		meta, err := r.git(ctx, "ls-tree", "--format=%(objectmode) %(objectname)", rev, "--", prefix+filepath.ToSlash(name))
		if err != nil {
			return "", err
		}
		mode, object, ok := strings.Cut(strings.TrimSuffix(meta, "\n"), " ")
		if !ok || (mode != "100644" && mode != "100755") {
			return "", fmt.Errorf("expected a regular file at %q on origin/main", name)
		}
		content, err := r.git(ctx, "cat-file", "blob", object)
		if err != nil {
			return "", err
		}
		path := filepath.Join(dst, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return "", err
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			return "", err
		}
		files[name] = content
		return content, nil
	}
	catalog, err := read(base)
	if err != nil {
		return err
	}
	profiles, machines, err := parseCatalog(catalog)
	if err != nil {
		return fmt.Errorf("approved catalog: %w", err)
	}
	for _, m := range machines {
		assignment, err := read(m.Assignment)
		if err != nil {
			return err
		}
		names, err := profile.References([]byte(assignment))
		if err != nil {
			return fmt.Errorf("%s: %w", m.Assignment, err)
		}
		for _, name := range names {
			if _, err := read(filepath.Join(profiles, name+".toml")); err != nil {
				return err
			}
		}
	}
	return nil
}
