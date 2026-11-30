package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// ErrEmptyCommitMsg is returned when Commit is called with an empty or
// whitespace-only message.
var ErrEmptyCommitMsg = errors.New("commit message cannot be empty")

func (r *Repo) hasHead() bool {
	_, err := r.run("rev-parse", "--verify", "-q", "HEAD")
	return err == nil
}

func (r *Repo) inHead(path string) bool {
	if path == "" {
		return false
	}
	_, err := r.run("cat-file", "-e", "HEAD:"+filepath.ToSlash(path))
	return err == nil
}

func (r *Repo) safeWorktreePath(rel string) (string, error) {
	if rel == "" {
		return "", errors.New("empty file path")
	}
	clean := filepath.Clean(filepath.FromSlash(rel))
	if filepath.IsAbs(clean) || clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", errors.New("invalid relative file path")
	}
	return filepath.Join(r.root, clean), nil
}

// StageFile stages changes for path (and oldPath when staging a rename).
func (r *Repo) StageFile(path, oldPath string) error {
	if path == "" {
		return errors.New("empty file path")
	}
	args := []string{"add", "-A", "--", path}
	if oldPath != "" && oldPath != path {
		args = append(args, oldPath)
	}
	return r.mutate("add "+path, args...)
}

// UnstageFile removes path (and oldPath for a staged rename) from the index,
// keeping the working tree intact.
func (r *Repo) UnstageFile(path, oldPath string) error {
	if path == "" {
		return errors.New("empty file path")
	}
	if r.hasHead() {
		args := []string{"reset", "-q", "HEAD", "--", path}
		if oldPath != "" && oldPath != path {
			args = append(args, oldPath)
		}
		return r.mutate("reset "+path, args...)
	}
	args := []string{"rm", "-q", "--cached", "-f", "--", path}
	if oldPath != "" && oldPath != path {
		args = append(args, oldPath)
	}
	return r.mutate("rm --cached "+path, args...)
}

// StageAll stages all tracked and untracked changes (`git add -A`).
func (r *Repo) StageAll() error {
	return r.mutate("add -A", "add", "-A")
}

// UnstageAll unstages everything in the index while keeping working tree edits.
func (r *Repo) UnstageAll() error {
	if r.hasHead() {
		return r.mutate("reset", "reset", "-q", "HEAD")
	}
	return r.mutate("rm --cached", "rm", "-q", "-r", "--cached", "--ignore-unmatch", ".")
}

// DiscardUnstaged discards unstaged changes for f: removes untracked ('?')
// files from the working tree, or checks out the index version for tracked
// files (preserving any staged hunks on the same file).
func (r *Repo) DiscardUnstaged(f FileChange) error {
	if f.Path == "" {
		return errors.New("empty file path")
	}
	if f.Status == '?' {
		abs, err := r.safeWorktreePath(f.Path)
		if err != nil {
			return err
		}
		return os.RemoveAll(abs)
	}
	return r.mutate("checkout "+f.Path, "checkout", "--", f.Path)
}

// DiscardStaged discards staged changes for f, restoring both index and
// working tree to HEAD (or removing newly added files).
func (r *Repo) DiscardStaged(f FileChange) error {
	if f.Path == "" {
		return errors.New("empty file path")
	}
	if !r.hasHead() {
		return r.mutate("rm -f "+f.Path, "rm", "-q", "-f", "--", f.Path)
	}
	if f.Status == 'R' && f.OldPath != "" && f.OldPath != f.Path {
		if err := r.mutate("reset "+f.Path, "reset", "-q", "HEAD", "--", f.Path, f.OldPath); err != nil {
			return err
		}
		if r.inHead(f.Path) {
			if err := r.mutate("checkout "+f.Path, "checkout", "HEAD", "--", f.Path); err != nil {
				return err
			}
		} else if abs, err := r.safeWorktreePath(f.Path); err == nil {
			_ = os.RemoveAll(abs)
		}
		return r.mutate("checkout "+f.OldPath, "checkout", "HEAD", "--", f.OldPath)
	}
	if !r.inHead(f.Path) {
		return r.mutate("rm -f "+f.Path, "rm", "-q", "-f", "--", f.Path)
	}
	return r.mutate("checkout HEAD "+f.Path, "checkout", "HEAD", "--", f.Path)
}

// DiscardAll discards all staged, unstaged, and untracked changes in the
// working tree.
func (r *Repo) DiscardAll() error {
	if r.hasHead() {
		if err := r.mutate("reset --hard", "reset", "--hard", "HEAD"); err != nil {
			return err
		}
		return r.mutate("clean -fd", "clean", "-fd")
	}
	_ = r.mutate("rm -rf", "rm", "-q", "-rf", "--ignore-unmatch", "--", ".")
	return r.mutate("clean -fd", "clean", "-fd")
}

// Commit creates a commit from the staged index with message and returns the
// new HEAD hash along with git's sanitized output.
func (r *Repo) Commit(message string) (hash, output string, err error) {
	msg := strings.TrimSpace(message)
	if msg == "" {
		return "", "", ErrEmptyCommitMsg
	}
	stdout, stderr, err := r.runBothCtx(context.Background(), actionEnv, nil, "", "commit", "-m", msg)
	logOut := SanitizeMultiline(joinOutput(stdout, stderr))
	if err != nil {
		if logOut == "" {
			logOut = err.Error()
		}
		return "", logOut, &ActionError{Op: "commit", Output: logOut}
	}
	h, herr := r.HeadHash()
	if herr != nil {
		return "", logOut, herr
	}
	return h, logOut, nil
}

// SanitizeMultiline sanitizes each line of s with SanitizeLine and drops
// carriage-return progress overwrites.
func SanitizeMultiline(s string) string {
	if s == "" {
		return ""
	}
	var lines []string
	for _, raw := range strings.Split(s, "\n") {
		if idx := strings.LastIndexByte(raw, '\r'); idx >= 0 {
			raw = raw[idx+1:]
		}
		clean := strings.TrimRight(SanitizeLine(raw), " ")
		if clean == "" && len(lines) == 0 {
			continue
		}
		lines = append(lines, clean)
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}
