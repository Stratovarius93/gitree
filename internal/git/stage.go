package git

import (
	"context"
	"errors"
	"strings"
)

// ErrEmptyCommitMsg is returned when Commit is called with an empty or
// whitespace-only message.
var ErrEmptyCommitMsg = errors.New("commit message cannot be empty")

func (r *Repo) hasHead() bool {
	_, err := r.run("rev-parse", "--verify", "-q", "HEAD")
	return err == nil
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
