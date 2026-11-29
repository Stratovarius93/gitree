package git

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// ResetMode is how far `git reset` rewinds: the branch only (soft), the
// index too (mixed) or the working tree as well (hard).
type ResetMode string

const (
	ResetSoft  ResetMode = "soft"
	ResetMixed ResetMode = "mixed"
	ResetHard  ResetMode = "hard"
)

// InHistory reports whether commit hash is reachable from HEAD.
func (r *Repo) InHistory(hash string) (bool, error) {
	if !hashRe.MatchString(hash) {
		return false, fmt.Errorf("invalid commit hash: %q", hash)
	}
	_, err := r.run("merge-base", "--is-ancestor", hash, "HEAD")
	var ce *CmdError
	if errors.As(err, &ce) && ce.ExitCode == 1 {
		return false, nil
	}
	return err == nil, err
}

// Revert creates a commit undoing hash on the current branch. merge selects
// the first parent as mainline, for reverting a merge commit.
func (r *Repo) Revert(hash string, merge bool) error {
	if !hashRe.MatchString(hash) {
		return fmt.Errorf("invalid commit hash: %q", hash)
	}
	cur, err := r.safeCurrentBranch()
	if err != nil {
		return err
	}
	if cur == "" {
		return fmt.Errorf("cannot revert: %w", ErrDetached)
	}
	if err := r.ensureReady(); err != nil {
		return err
	}
	args := []string{"revert", "--no-edit"}
	if merge {
		args = append(args, "-m", "1")
	}
	return r.mutateMerging("revert "+hash, append(args, hash)...)
}

// Reset moves the current branch to hash. Uncommitted changes are allowed
// (hard discards them; ResetImpact says which).
func (r *Repo) Reset(mode ResetMode, hash string) error {
	switch mode {
	case ResetSoft, ResetMixed, ResetHard:
	default:
		return fmt.Errorf("invalid reset mode: %q", mode)
	}
	if !hashRe.MatchString(hash) {
		return fmt.Errorf("invalid commit hash: %q", hash)
	}
	cur, err := r.safeCurrentBranch()
	if err != nil {
		return err
	}
	if cur == "" {
		return fmt.Errorf("cannot reset: %w", ErrDetached)
	}
	busy, err := r.InProgress()
	if err != nil {
		return err
	}
	if busy {
		return ErrInProgress
	}
	return r.mutate("reset "+hash, "reset", "--"+string(mode), hash)
}

// ResetImpact is what resetting the current branch to a commit would affect.
type ResetImpact struct {
	Leaving    int      // commits that would leave the branch
	OnUpstream int      // of those, commits already on Upstream
	Upstream   string   // short upstream name; "" when none, gone or local
	Lost       []string // paths a hard reset discards or overwrites
}

// ResetImpact reports the facts a reset confirmation needs.
func (r *Repo) ResetImpact(hash string) (ResetImpact, error) {
	var imp ResetImpact
	if !hashRe.MatchString(hash) {
		return imp, fmt.Errorf("invalid commit hash: %q", hash)
	}
	count := func(args ...string) (int, error) {
		out, err := r.run(append([]string{"rev-list", "--count"}, args...)...)
		if err != nil {
			return 0, err
		}
		return strconv.Atoi(strings.TrimSpace(out))
	}
	var err error
	if imp.Leaving, err = count(hash + "..HEAD"); err != nil {
		return imp, err
	}
	cur, err := r.safeCurrentBranch()
	if err != nil {
		return imp, err
	}
	if cur != "" {
		tr, err := r.Tracking()
		if err != nil {
			return imp, err
		}
		// a local upstream (remote ".") is not where pushes go
		if t, ok := tr[cur]; ok && !t.Gone && t.Remote != "." {
			unpushed, err := count("HEAD", "^"+hash, "^"+t.Upstream)
			if err != nil {
				return imp, err
			}
			imp.Upstream = t.Upstream
			imp.OnUpstream = imp.Leaving - unpushed
		}
	}
	changes, err := r.TrackedChanges()
	if err != nil {
		return imp, err
	}
	seen := make(map[string]bool, len(changes))
	for _, c := range changes {
		imp.Lost = append(imp.Lost, c.Path)
		seen[c.Path] = true
	}
	// Paths the target tracks but HEAD doesn't: a hard reset writes them
	// over whatever untracked or ignored file sits there now.
	out, err := r.run("diff", "--name-only", "-z", "--no-renames", "--diff-filter=A", "HEAD", hash, "--")
	if err != nil {
		return imp, err
	}
	for _, p := range strings.Split(out, "\x00") {
		if p == "" || seen[p] {
			continue
		}
		if _, err := os.Lstat(filepath.Join(r.root, filepath.FromSlash(p))); err == nil {
			imp.Lost = append(imp.Lost, p)
			seen[p] = true
		}
	}
	return imp, nil
}
