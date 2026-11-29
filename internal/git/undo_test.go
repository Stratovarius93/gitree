package git

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Stratovarius93/gitree/internal/testutil"
	"github.com/stretchr/testify/require"
)

func readFile(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	require.NoError(t, err)
	return string(b)
}

func TestInHistory(t *testing.T) {
	r := testutil.NewRepo(t)
	first := r.Commit("first", map[string]string{"a": "1"})
	r.Branch("other")
	r.Checkout("other")
	side := r.Commit("side", map[string]string{"b": "1"})
	r.Checkout("main")
	tip := r.Commit("second", map[string]string{"a": "2"})
	repo := openRepo(t, r.Dir)
	for hash, want := range map[string]bool{first: true, tip: true, side: false} {
		got, err := repo.InHistory(hash)
		require.NoError(t, err)
		require.Equal(t, want, got, hash)
	}
	_, err := repo.InHistory("--bad")
	require.Error(t, err)
}

func TestRevert(t *testing.T) {
	r := testutil.NewRepo(t)
	r.Commit("first", map[string]string{"a": "1"})
	second := r.Commit("second", map[string]string{"a": "2"})
	require.NoError(t, openRepo(t, r.Dir).Revert(second, false))
	require.True(t, strings.HasPrefix(r.Git("log", "-1", "--format=%s"), `Revert "second"`))
	require.Equal(t, "1", strings.TrimSpace(readFile(t, r.Dir, "a")))
}

func TestRevertMerge(t *testing.T) {
	r := testutil.NewRepo(t)
	r.Commit("base", map[string]string{"a": "1"})
	r.Branch("feature")
	r.Checkout("feature")
	r.Commit("feat", map[string]string{"f": "x"})
	r.Checkout("main")
	r.Commit("main work", map[string]string{"m": "y"})
	merge := r.Merge("feature", "merge feature")
	repo := openRepo(t, r.Dir)
	require.NoError(t, repo.Revert(merge, true))
	_, err := os.Stat(filepath.Join(r.Dir, "f"))
	require.True(t, os.IsNotExist(err))
}

func TestRevertConflict(t *testing.T) {
	r := testutil.NewRepo(t)
	r.Commit("base", map[string]string{"a": "1"})
	second := r.Commit("second", map[string]string{"a": "2"})
	r.Commit("third", map[string]string{"a": "3"})
	err := openRepo(t, r.Dir).Revert(second, false)
	var ae *ActionError
	require.True(t, errors.As(err, &ae), "got %v", err)
	require.True(t, ae.Conflict)
	_, statErr := os.Stat(filepath.Join(r.Dir, ".git", "REVERT_HEAD"))
	require.NoError(t, statErr)
}

func TestRevertDirtyRefused(t *testing.T) {
	r := testutil.NewRepo(t)
	r.Commit("first", map[string]string{"a": "1"})
	second := r.Commit("second", map[string]string{"a": "2"})
	require.NoError(t, os.WriteFile(filepath.Join(r.Dir, "a"), []byte("dirty"), 0o644))
	err := openRepo(t, r.Dir).Revert(second, false)
	require.ErrorIs(t, err, ErrDirty)
}

func TestResetModes(t *testing.T) {
	setup := func() (*testutil.Repo, *Repo, string) {
		r := testutil.NewRepo(t)
		first := r.Commit("first", map[string]string{"a": "1"})
		r.Commit("second", map[string]string{"a": "2"})
		r.Commit("third", map[string]string{"b": "1"})
		return r, openRepo(t, r.Dir), first
	}

	r, repo, first := setup()
	require.NoError(t, repo.Reset(ResetSoft, first))
	require.Equal(t, first, head(r))
	require.NotEmpty(t, r.Git("diff", "--cached", "--name-only"))

	r, repo, first = setup()
	require.NoError(t, repo.Reset(ResetMixed, first))
	require.Equal(t, first, head(r))
	require.Empty(t, r.Git("diff", "--cached", "--name-only"))
	require.NotEmpty(t, r.Git("diff", "--name-only"))

	r, repo, first = setup()
	require.NoError(t, repo.Reset(ResetHard, first))
	require.Equal(t, first, head(r))
	require.Empty(t, r.Git("status", "--porcelain"))

	require.Error(t, repo.Reset("bogus", first))
	require.Error(t, repo.Reset(ResetHard, "--bad"))
}

func TestResetRefusesDetached(t *testing.T) {
	r := testutil.NewRepo(t)
	first := r.Commit("first", map[string]string{"a": "1"})
	r.Commit("second", map[string]string{"a": "2"})
	r.Git("checkout", "-q", "--detach")
	require.ErrorIs(t, openRepo(t, r.Dir).Reset(ResetHard, first), ErrDetached)
}

func TestResetRefusesInProgress(t *testing.T) {
	r := testutil.NewRepo(t)
	r.Commit("base", map[string]string{"a": "1"})
	second := r.Commit("second", map[string]string{"a": "2"})
	r.Commit("third", map[string]string{"a": "3"})
	repo := openRepo(t, r.Dir)
	require.Error(t, repo.Revert(second, false)) // conflict, left in progress
	require.ErrorIs(t, repo.Reset(ResetHard, second), ErrInProgress)
}

func TestResetImpact(t *testing.T) {
	bare, seed := testutil.NewOrigin(t)
	_ = seed
	c := testutil.Clone(t, bare)
	base := c.Git("rev-parse", "HEAD")
	c.Commit("p1", map[string]string{"p1": "1"})
	c.Commit("p2", map[string]string{"p2": "1"})
	c.Git("push", "-q")
	c.Commit("local", map[string]string{"l": "1"})
	require.NoError(t, os.WriteFile(filepath.Join(c.Dir, "base.txt"), []byte("dirty"), 0o644))

	imp, err := openRepo(t, c.Dir).ResetImpact(base)
	require.NoError(t, err)
	require.Equal(t, 3, imp.Leaving)
	require.Equal(t, 2, imp.OnUpstream)
	require.Equal(t, "origin/main", imp.Upstream)
	require.Equal(t, []string{"base.txt"}, imp.Lost)
}

func TestResetImpactNoUpstream(t *testing.T) {
	r := testutil.NewRepo(t)
	first := r.Commit("first", map[string]string{"a": "1"})
	r.Commit("second", map[string]string{"a": "2"})
	imp, err := openRepo(t, r.Dir).ResetImpact(first)
	require.NoError(t, err)
	require.Equal(t, ResetImpact{Leaving: 1}, imp)
}

func TestResetImpactLocalUpstream(t *testing.T) {
	r := testutil.NewRepo(t)
	first := r.Commit("first", map[string]string{"a": "1"})
	r.Commit("second", map[string]string{"a": "2"})
	r.Git("checkout", "-q", "-b", "topic", "--track", "main")
	imp, err := openRepo(t, r.Dir).ResetImpact(first)
	require.NoError(t, err)
	require.Equal(t, ResetImpact{Leaving: 1}, imp, "a local upstream is not a push target")
}

func TestResetImpactUntrackedOverwritten(t *testing.T) {
	r := testutil.NewRepo(t)
	r.Commit("base", map[string]string{"a": "1"})
	withX := r.Commit("add x", map[string]string{"x": "old"})
	r.Git("rm", "-q", "x")
	r.Git("commit", "-q", "-m", "drop x")
	require.NoError(t, os.WriteFile(filepath.Join(r.Dir, "x"), []byte("new"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(r.Dir, "y"), []byte("other"), 0o644))

	imp, err := openRepo(t, r.Dir).ResetImpact(withX)
	require.NoError(t, err)
	require.Equal(t, []string{"x"}, imp.Lost, "untracked x is overwritten; y is not")
}
