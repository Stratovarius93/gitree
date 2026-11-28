package git

import (
	"errors"
	"testing"

	"github.com/Stratovarius93/gitree/internal/testutil"
)

func TestRenameBranch(t *testing.T) {
	r := testutil.NewRepo(t)
	h := r.Commit("base", map[string]string{"a": "1"})
	r.Branch("feature")
	repo := openRepo(t, r.Dir)
	if err := repo.RenameBranch("feature", "feature2"); err != nil {
		t.Fatal(err)
	}
	if got := r.Git("rev-parse", "feature2"); got != h {
		t.Fatalf("feature2 = %s, want %s", got, h)
	}
	if repo.BranchExists("feature") {
		t.Fatal("old name must be gone")
	}
	if err := repo.RenameBranch("feature2", "bad..x"); err == nil {
		t.Fatal("want error for invalid name")
	}
	if err := repo.RenameBranch("feature2", "main"); err == nil {
		t.Fatal("want error renaming onto an existing branch")
	}
	if !repo.BranchExists("feature2") {
		t.Fatal("failed rename must leave the branch alone")
	}
}

func TestDeleteBranchMerged(t *testing.T) {
	r := testutil.NewRepo(t)
	r.Commit("base", map[string]string{"a": "1"})
	r.Branch("done")
	repo := openRepo(t, r.Dir)
	if err := repo.DeleteBranch("done", false); err != nil {
		t.Fatal(err)
	}
	if repo.BranchExists("done") {
		t.Fatal("branch must be gone")
	}
}

func TestDeleteBranchUnmerged(t *testing.T) {
	r := testutil.NewRepo(t)
	r.Commit("base", map[string]string{"a": "1"})
	r.Branch("wip")
	r.Checkout("wip")
	r.Commit("extra", map[string]string{"b": "2"})
	r.Checkout("main")
	repo := openRepo(t, r.Dir)
	if err := repo.DeleteBranch("wip", false); !errors.Is(err, ErrNotMerged) {
		t.Fatalf("err = %v, want ErrNotMerged", err)
	}
	if !repo.BranchExists("wip") {
		t.Fatal("branch must still exist")
	}
	if err := repo.DeleteBranch("wip", true); err != nil {
		t.Fatal(err)
	}
	if repo.BranchExists("wip") {
		t.Fatal("branch must be gone after force")
	}
}

func TestSetUpstream(t *testing.T) {
	bare, _ := testutil.NewOrigin(t)
	c := testutil.Clone(t, bare)
	c.Branch("f")
	c.Git("push", "-q", "origin", "f")
	repo := openRepo(t, c.Dir)
	if err := repo.SetUpstream("f", "origin/f"); err != nil {
		t.Fatal(err)
	}
	if got := c.Git("rev-parse", "--abbrev-ref", "f@{u}"); got != "origin/f" {
		t.Fatalf("upstream = %q", got)
	}
	if err := repo.SetUpstream("f", "origin/nope"); err == nil {
		t.Fatal("want error for missing remote branch")
	}
}

func TestCreateTag(t *testing.T) {
	r := testutil.NewRepo(t)
	r.Commit("base", map[string]string{"a": "1"})
	repo := openRepo(t, r.Dir)
	if err := repo.CreateTag("v1", "HEAD", ""); err != nil {
		t.Fatal(err)
	}
	if got := r.Git("cat-file", "-t", "v1"); got != "commit" {
		t.Fatalf("v1 type = %q", got)
	}
	if err := repo.CreateTag("v2", "HEAD", "release notes"); err != nil {
		t.Fatal(err)
	}
	if got := r.Git("cat-file", "-t", "v2"); got != "tag" {
		t.Fatalf("v2 type = %q", got)
	}
	if got := r.Git("tag", "-l", "--format=%(contents)", "v2"); got != "release notes" {
		t.Fatalf("v2 message = %q", got)
	}
	if !repo.TagExists("v1") || repo.TagExists("nope") {
		t.Fatal("TagExists wrong")
	}
	if repo.ValidTagName("bad..x") || repo.ValidTagName("-x") || repo.ValidTagName("") {
		t.Fatal("invalid tag names accepted")
	}
	if !repo.ValidTagName("v1.2") {
		t.Fatal("valid tag name rejected")
	}
	if err := repo.CreateTag("v1", "HEAD", ""); err == nil {
		t.Fatal("want error for existing tag")
	}
	if err := repo.CreateTag("v3", "-x", ""); err == nil {
		t.Fatal("want error for option-looking start point")
	}
}
