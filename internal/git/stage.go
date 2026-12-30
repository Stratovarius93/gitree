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

func (r *Repo) pruneEmptyParents(rel string) {
	abs, err := r.safeWorktreePath(rel)
	if err != nil {
		return
	}
	rootClean := filepath.Clean(r.root)
	for dir := filepath.Dir(abs); dir != rootClean && strings.HasPrefix(dir, rootClean+string(filepath.Separator)); dir = filepath.Dir(dir) {
		if os.Remove(dir) != nil {
			break
		}
	}
}

const gitPathBatchSize = 200

func collectFilePaths(files []FileChange) []string {
	seen := make(map[string]struct{}, len(files)*2)
	var paths []string
	add := func(p string) {
		if p == "" {
			return
		}
		if _, ok := seen[p]; !ok {
			seen[p] = struct{}{}
			paths = append(paths, p)
		}
	}
	for _, f := range files {
		add(f.Path)
		if f.OldPath != "" && f.OldPath != f.Path {
			add(f.OldPath)
		}
	}
	return paths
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

// StageFiles stages all provided file changes (and rename sources) in batches.
func (r *Repo) StageFiles(files []FileChange) error {
	paths := collectFilePaths(files)
	for i := 0; i < len(paths); i += gitPathBatchSize {
		chunk := paths[i:min(i+gitPathBatchSize, len(paths))]
		args := append([]string{"add", "-A", "--"}, chunk...)
		if err := r.mutate("add files", args...); err != nil {
			return err
		}
	}
	return nil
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
	args := []string{"rm", "-q", "-r", "--cached", "-f", "--", path}
	if oldPath != "" && oldPath != path {
		args = append(args, oldPath)
	}
	return r.mutate("rm --cached "+path, args...)
}

// UnstageFiles removes all provided file changes from the index in batches,
// keeping working tree files intact.
func (r *Repo) UnstageFiles(files []FileChange) error {
	paths := collectFilePaths(files)
	if len(paths) == 0 {
		return nil
	}
	hasHead := r.hasHead()
	for i := 0; i < len(paths); i += gitPathBatchSize {
		chunk := paths[i:min(i+gitPathBatchSize, len(paths))]
		if hasHead {
			args := append([]string{"reset", "-q", "HEAD", "--"}, chunk...)
			if err := r.mutate("reset files", args...); err != nil {
				return err
			}
		} else {
			args := append([]string{"rm", "-q", "-r", "--cached", "-f", "--ignore-unmatch", "--"}, chunk...)
			if err := r.mutate("rm --cached files", args...); err != nil {
				return err
			}
		}
	}
	return nil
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
		if err := os.RemoveAll(abs); err != nil {
			return err
		}
		r.pruneEmptyParents(f.Path)
		return nil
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
		if err := r.mutate("rm -f "+f.Path, "rm", "-q", "-f", "--", f.Path); err != nil {
			return err
		}
		r.pruneEmptyParents(f.Path)
		return nil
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
			r.pruneEmptyParents(f.Path)
		}
		return r.mutate("checkout "+f.OldPath, "checkout", "HEAD", "--", f.OldPath)
	}
	if !r.inHead(f.Path) {
		if err := r.mutate("rm -f "+f.Path, "rm", "-q", "-f", "--", f.Path); err != nil {
			return err
		}
		r.pruneEmptyParents(f.Path)
		return nil
	}
	return r.mutate("checkout HEAD "+f.Path, "checkout", "HEAD", "--", f.Path)
}

// DiscardFiles discards a slice of either unstaged (!staged) or staged changes
// (such as all changed files under a folder node).
func (r *Repo) DiscardFiles(files []FileChange, staged bool) error {
	if len(files) == 0 {
		return nil
	}
	if !staged {
		var tracked []string
		seen := make(map[string]struct{}, len(files))
		for _, f := range files {
			if f.Path == "" {
				continue
			}
			if f.Status == '?' {
				if err := r.DiscardUnstaged(f); err != nil {
					return err
				}
				continue
			}
			if _, ok := seen[f.Path]; !ok {
				seen[f.Path] = struct{}{}
				tracked = append(tracked, f.Path)
			}
		}
		for i := 0; i < len(tracked); i += gitPathBatchSize {
			chunk := tracked[i:min(i+gitPathBatchSize, len(tracked))]
			args := append([]string{"checkout", "--"}, chunk...)
			if err := r.mutate("checkout files", args...); err != nil {
				return err
			}
		}
		return nil
	}
	if !r.hasHead() {
		var paths []string
		for _, f := range files {
			if f.Path != "" {
				paths = append(paths, f.Path)
			}
		}
		for i := 0; i < len(paths); i += gitPathBatchSize {
			chunk := paths[i:min(i+gitPathBatchSize, len(paths))]
			args := append([]string{"rm", "-q", "-f", "--ignore-unmatch", "--"}, chunk...)
			if err := r.mutate("rm -f files", args...); err != nil {
				return err
			}
		}
		for _, p := range paths {
			r.pruneEmptyParents(p)
		}
		return nil
	}
	var checkoutPaths, rmPaths []string
	for _, f := range files {
		if f.Path == "" {
			continue
		}
		switch {
		case f.Status == 'R' && f.OldPath != "" && f.OldPath != f.Path:
			if err := r.DiscardStaged(f); err != nil {
				return err
			}
		case f.Status == 'M' || f.Status == 'D':
			checkoutPaths = append(checkoutPaths, f.Path)
		case f.Status == 'A':
			rmPaths = append(rmPaths, f.Path)
		default:
			if err := r.DiscardStaged(f); err != nil {
				return err
			}
		}
	}
	for i := 0; i < len(rmPaths); i += gitPathBatchSize {
		chunk := rmPaths[i:min(i+gitPathBatchSize, len(rmPaths))]
		args := append([]string{"rm", "-q", "-f", "--"}, chunk...)
		if err := r.mutate("rm -f files", args...); err != nil {
			return err
		}
	}
	for _, p := range rmPaths {
		r.pruneEmptyParents(p)
	}
	for i := 0; i < len(checkoutPaths); i += gitPathBatchSize {
		chunk := checkoutPaths[i:min(i+gitPathBatchSize, len(checkoutPaths))]
		args := append([]string{"checkout", "HEAD", "--"}, chunk...)
		if err := r.mutate("checkout HEAD files", args...); err != nil {
			return err
		}
	}
	return nil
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
