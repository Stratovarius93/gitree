package git

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"
)

// Host is a web forge gitree knows how to link to.
type Host int

const (
	HostGitHub Host = iota
	HostGitLab
	HostBitbucket
)

// WebRemote is a remote's repository page: Base is
// https://<host>/<owner>/<repo>, without ".git".
type WebRemote struct {
	Host Host
	Base string
}

// ParseWebRemote turns a remote URL (https://, ssh://git@ or git@host:path)
// of a known forge into its web address; ok is false for anything else.
func ParseWebRemote(remoteURL string) (WebRemote, bool) {
	s := strings.TrimSpace(remoteURL)
	var host, path string
	switch {
	case strings.Contains(s, "://"):
		u, err := url.Parse(s)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http" && u.Scheme != "ssh") {
			return WebRemote{}, false
		}
		host, path = u.Hostname(), u.Path
	default:
		// scp-like: [user@]host:path
		hostPart, p, ok := strings.Cut(s, ":")
		if !ok || strings.Contains(hostPart, "/") {
			return WebRemote{}, false
		}
		if _, h, found := strings.Cut(hostPart, "@"); found {
			hostPart = h
		}
		host, path = hostPart, p
	}
	path = strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	if host == "" || path == "" {
		return WebRemote{}, false
	}
	host = strings.ToLower(host)
	var kind Host
	switch {
	case strings.Contains(host, "github.com"):
		kind = HostGitHub
	case strings.Contains(host, "gitlab.com"):
		kind = HostGitLab
	case strings.Contains(host, "bitbucket.org"):
		kind = HostBitbucket
	default:
		return WebRemote{}, false
	}
	return WebRemote{Host: kind, Base: "https://" + host + "/" + path}, true
}

// CommitURL is the web page of the commit with the given hash.
func (w WebRemote) CommitURL(hash string) string {
	switch w.Host {
	case HostGitLab:
		return w.Base + "/-/commit/" + hash
	case HostBitbucket:
		return w.Base + "/commits/" + hash
	}
	return w.Base + "/commit/" + hash
}

// CompareURL is GitHub's "open a pull request" page for branch.
func (w WebRemote) CompareURL(branch string) string {
	segs := strings.Split(branch, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return w.Base + "/compare/" + strings.Join(segs, "/") + "?expand=1"
}

// Web is the web address of remote, from its configured URL as written (not
// `remote get-url`, which applies insteadOf rewrites).
func (r *Repo) Web(remote string) (WebRemote, bool) {
	if remote == "" || strings.HasPrefix(remote, "-") {
		return WebRemote{}, false
	}
	out, err := r.runAllow([]int{1}, "config", "--get", "remote."+remote+".url")
	if err != nil {
		return WebRemote{}, false
	}
	return ParseWebRemote(strings.TrimSpace(out))
}

// SplitRemoteRef splits a remote-tracking name ("origin/feature/x") into its
// remote and branch; the longest matching remote name wins.
func (r *Repo) SplitRemoteRef(name string) (remote, branch string, ok bool) {
	remotes, err := r.remotes()
	if err != nil {
		return "", "", false
	}
	for _, rem := range remotes {
		if rest, found := strings.CutPrefix(name, rem+"/"); found && rest != "" && len(rem) > len(remote) {
			remote, branch, ok = rem, rest, true
		}
	}
	return remote, branch, ok
}

// DeleteRemoteBranch deletes branch on remote (`git push --delete`).
func (r *Repo) DeleteRemoteBranch(ctx context.Context, remote, branch string) error {
	if remote == "" || strings.HasPrefix(remote, "-") {
		return errors.New("invalid remote name")
	}
	if branch == "" || strings.HasPrefix(branch, "-") {
		return errors.New("invalid branch name")
	}
	remotes, err := r.remotes()
	if err != nil {
		return err
	}
	if !slices.Contains(remotes, remote) {
		return errors.New("no remote '" + remote + "'")
	}
	args := append(slices.Clone(netArgs), "push", "--porcelain", remote, "--delete", "refs/heads/"+branch)
	ctx, cancel := context.WithTimeout(ctx, NetworkTimeout)
	defer cancel()
	if _, err := r.runCtx(ctx, actionEnv, nil, args...); err != nil {
		var ce *CmdError
		if ctx.Err() == nil && errors.As(err, &ce) {
			if reason, ok := remoteRejected(ce.Stdout, ce.Stderr); ok {
				return errors.New(reason)
			}
		}
		return netError(ctx, err)
	}
	return nil
}
