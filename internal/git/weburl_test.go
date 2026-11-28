package git

import (
	"context"
	"strings"
	"testing"

	"github.com/Stratovarius93/gitree/internal/testutil"
)

func TestParseWebRemote(t *testing.T) {
	tests := []struct {
		url  string
		host Host
		base string
		ok   bool
	}{
		{"git@github.com:o/r.git", HostGitHub, "https://github.com/o/r", true},
		{"ssh://git@github.com/o/r.git", HostGitHub, "https://github.com/o/r", true},
		{"https://github.com/o/r", HostGitHub, "https://github.com/o/r", true},
		{"https://gitlab.com/g/sub/r.git", HostGitLab, "https://gitlab.com/g/sub/r", true},
		{"git@bitbucket.org:o/r.git", HostBitbucket, "https://bitbucket.org/o/r", true},
		{"/tmp/bare", 0, "", false},
		{"https://example.com/o/r", 0, "", false},
	}
	for _, tc := range tests {
		got, ok := ParseWebRemote(tc.url)
		if ok != tc.ok || got.Host != tc.host || got.Base != tc.base {
			t.Errorf("ParseWebRemote(%q) = %+v, %v; want host %v base %q ok %v", tc.url, got, ok, tc.host, tc.base, tc.ok)
		}
	}
}

func TestCommitAndCompareURL(t *testing.T) {
	gh := WebRemote{HostGitHub, "https://github.com/o/r"}
	gl := WebRemote{HostGitLab, "https://gitlab.com/o/r"}
	bb := WebRemote{HostBitbucket, "https://bitbucket.org/o/r"}
	for _, tc := range []struct{ got, want string }{
		{gh.CommitURL("abc"), "https://github.com/o/r/commit/abc"},
		{gl.CommitURL("abc"), "https://gitlab.com/o/r/-/commit/abc"},
		{bb.CommitURL("abc"), "https://bitbucket.org/o/r/commits/abc"},
		{gh.CompareURL("feat/x"), "https://github.com/o/r/compare/feat/x?expand=1"},
		{gh.CompareURL("a b/c#d"), "https://github.com/o/r/compare/a%20b/c%23d?expand=1"},
	} {
		if tc.got != tc.want {
			t.Errorf("got %q, want %q", tc.got, tc.want)
		}
	}
}

func TestSplitRemoteRef(t *testing.T) {
	bare, _ := testutil.NewOrigin(t)
	c := testutil.Clone(t, bare)
	repo := openRepo(t, c.Dir)
	rem, br, ok := repo.SplitRemoteRef("origin/feature/x")
	if !ok || rem != "origin" || br != "feature/x" {
		t.Fatalf("got %q %q %v", rem, br, ok)
	}
	if _, _, ok := repo.SplitRemoteRef("nope/x"); ok {
		t.Fatal("unknown remote must not match")
	}
	if _, _, ok := repo.SplitRemoteRef("origin/"); ok {
		t.Fatal("empty branch must not match")
	}
	c.Git("config", "remote.origin/team.url", bare)
	if rem, br, ok := repo.SplitRemoteRef("origin/team/x"); !ok || rem != "origin/team" || br != "x" {
		t.Fatalf("longest remote must win: %q %q %v", rem, br, ok)
	}
}

func TestWebReadsRawURL(t *testing.T) {
	r := testutil.NewRepo(t)
	r.Commit("base", map[string]string{"a": "1"})
	r.Git("remote", "add", "origin", "git@github.com:o/r.git")
	r.Git("config", "url.https://example.com/.insteadOf", "git@github.com:")
	w, ok := openRepo(t, r.Dir).Web("origin")
	if !ok || w.Base != "https://github.com/o/r" {
		t.Fatalf("got %+v %v", w, ok)
	}
	if _, ok := openRepo(t, r.Dir).Web("missing"); ok {
		t.Fatal("missing remote must not resolve")
	}
}

func TestDeleteRemoteBranch(t *testing.T) {
	bare, _ := testutil.NewOrigin(t)
	c := testutil.Clone(t, bare)
	c.Git("branch", "f")
	c.Git("push", "-q", "origin", "f")
	repo := openRepo(t, c.Dir)
	if err := repo.DeleteRemoteBranch(context.Background(), "origin", "f"); err != nil {
		t.Fatal(err)
	}
	if out := c.Git("ls-remote", "--heads", "origin", "f"); strings.TrimSpace(out) != "" {
		t.Fatalf("branch still on remote: %q", out)
	}
	for _, a := range [][2]string{{"", "f"}, {"origin", ""}, {"-x", "f"}, {"origin", "-f"}} {
		if err := repo.DeleteRemoteBranch(context.Background(), a[0], a[1]); err == nil {
			t.Errorf("want error for %q %q", a[0], a[1])
		}
	}
}
