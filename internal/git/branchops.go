package git

import (
	"errors"
	"fmt"
	"strings"
)

// ErrNotMerged is returned by DeleteBranch when a safe delete (-d) is refused
// because the branch has commits that are not merged.
var ErrNotMerged = errors.New("branch is not fully merged")

// RenameBranch renames the local branch old to new. It never overwrites an
// existing branch.
func (r *Repo) RenameBranch(old, new string) error {
	if !r.ValidBranchName(new) {
		return fmt.Errorf("invalid branch name: %q", new)
	}
	if old == "" || strings.HasPrefix(old, "-") {
		return fmt.Errorf("invalid branch name: %q", old)
	}
	return r.mutate("rename "+old, "branch", "-m", "--", old, new)
}

// DeleteBranch deletes the local branch name. Without force, a branch with
// unmerged commits is refused with ErrNotMerged.
func (r *Repo) DeleteBranch(name string, force bool) error {
	if name == "" || strings.HasPrefix(name, "-") {
		return fmt.Errorf("invalid branch name: %q", name)
	}
	flag := "-d"
	if force {
		flag = "-D"
	}
	err := r.mutate("delete "+name, "branch", flag, "--", name)
	var ae *ActionError
	if !force && errors.As(err, &ae) && strings.Contains(ae.Output, "not fully merged") {
		return fmt.Errorf("%w: %s", ErrNotMerged, name)
	}
	return err
}

// SetUpstream makes branch track upstream ("origin/x"), which must be an
// existing remote-tracking branch.
func (r *Repo) SetUpstream(branch, upstream string) error {
	if branch == "" || strings.HasPrefix(branch, "-") {
		return fmt.Errorf("invalid branch name: %q", branch)
	}
	if upstream == "" || strings.HasPrefix(upstream, "-") {
		return fmt.Errorf("no remote branch %s", upstream)
	}
	if _, err := r.run("rev-parse", "--verify", "-q", "refs/remotes/"+upstream); err != nil {
		return fmt.Errorf("no remote branch %s", upstream)
	}
	return r.mutate("set upstream "+branch, "branch", "--set-upstream-to="+upstream, "--", branch)
}

// ValidTagName reports whether name is acceptable as a tag name.
func (r *Repo) ValidTagName(name string) bool {
	if name == "" || strings.HasPrefix(name, "-") {
		return false
	}
	_, err := r.run("check-ref-format", "refs/tags/"+name)
	return err == nil
}

// TagExists reports whether the tag name exists.
func (r *Repo) TagExists(name string) bool {
	if name == "" || strings.HasPrefix(name, "-") {
		return false
	}
	_, err := r.run("rev-parse", "--verify", "-q", "refs/tags/"+name)
	return err == nil
}

// CreateTag tags the commit/ref at: lightweight when message is empty,
// annotated otherwise.
func (r *Repo) CreateTag(name, at, message string) error {
	if !r.ValidTagName(name) {
		return fmt.Errorf("invalid tag name: %q", name)
	}
	if at == "" || strings.HasPrefix(at, "-") {
		return fmt.Errorf("invalid start point: %q", at)
	}
	if message == "" {
		return r.mutate("tag "+name, "tag", "--", name, at)
	}
	return r.mutate("tag "+name, "tag", "-a", "-m", message, "--", name, at)
}

// RemoteBranchExists reports whether remoteRef ("origin/feature") exists under
// refs/remotes/.
func (r *Repo) RemoteBranchExists(remoteRef string) bool {
	if remoteRef == "" || strings.HasPrefix(remoteRef, "-") || !strings.Contains(remoteRef, "/") {
		return false
	}
	_, err := r.run("rev-parse", "--verify", "-q", "refs/remotes/"+remoteRef)
	return err == nil
}

// IsBranchMergedToHead reports whether local branch name is an ancestor of HEAD.
func (r *Repo) IsBranchMergedToHead(name string) bool {
	if name == "" || strings.HasPrefix(name, "-") {
		return false
	}
	_, err := r.run("merge-base", "--is-ancestor", "refs/heads/"+name, "HEAD")
	return err == nil
}
