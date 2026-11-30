package git

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Stratovarius93/gitree/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWorkingStatusAndStageFlow(t *testing.T) {
	noDelta(t)
	tr := testutil.NewRepo(t)
	tr.Commit("init", map[string]string{
		"mod.txt": "line1\nline2\n",
		"del.txt": "remove me\n",
		"ren.txt": "alpha\nbeta\ngamma\ndelta\n",
	})

	// Modify mod.txt, stage it, then modify it again -> MM (both staged and unstaged)
	require.NoError(t, os.WriteFile(filepath.Join(tr.Dir, "mod.txt"), []byte("line1\nstaged-change\n"), 0o644))
	r, err := Open(tr.Dir)
	require.NoError(t, err)
	require.NoError(t, r.StageFile("mod.txt", ""))
	require.NoError(t, os.WriteFile(filepath.Join(tr.Dir, "mod.txt"), []byte("line1\nstaged-change\nunstaged-extra\n"), 0o644))

	// Untracked file and unstaged delete
	require.NoError(t, os.WriteFile(filepath.Join(tr.Dir, "new.txt"), []byte("hello\nworld\n"), 0o644))
	require.NoError(t, os.Remove(filepath.Join(tr.Dir, "del.txt")))

	// Staged rename
	tr.Git("mv", "ren.txt", "renamed.txt")

	unstaged, staged, err := r.WorkingStatus()
	require.NoError(t, err)

	uMap := byPath(unstaged)
	sMap := byPath(staged)

	assert.Len(t, unstaged, 3)
	assert.Equal(t, byte('M'), uMap["mod.txt"].Status)
	assert.Equal(t, 1, uMap["mod.txt"].Added)
	assert.Equal(t, byte('D'), uMap["del.txt"].Status)
	assert.Equal(t, 1, uMap["del.txt"].Deleted)
	assert.Equal(t, byte('?'), uMap["new.txt"].Status)
	assert.Equal(t, 2, uMap["new.txt"].Added)

	assert.Len(t, staged, 2)
	assert.Equal(t, byte('M'), sMap["mod.txt"].Status)
	assert.True(t, sMap["mod.txt"].Staged)
	assert.Equal(t, 1, sMap["mod.txt"].Added)
	assert.Equal(t, byte('R'), sMap["renamed.txt"].Status)
	assert.Equal(t, "ren.txt", sMap["renamed.txt"].OldPath)

	// Diffs distinguish staged vs unstaged on MM file
	sDiff, err := r.Diff(DiffTarget{Staged: true}, "mod.txt", 100)
	require.NoError(t, err)
	assert.Contains(t, stripANSI(sDiff), "+staged-change")
	assert.NotContains(t, stripANSI(sDiff), "+unstaged-extra")

	uDiff, err := r.Diff(DiffTarget{UnstagedOnly: true}, "mod.txt", 100)
	require.NoError(t, err)
	assert.Contains(t, stripANSI(uDiff), "+unstaged-extra")

	// Unstage renamed file
	require.NoError(t, r.UnstageFile("renamed.txt", "ren.txt"))
	unstaged, staged, err = r.WorkingStatus()
	require.NoError(t, err)
	assert.NotContains(t, byPath(staged), "renamed.txt")
	assert.Contains(t, byPath(unstaged), "ren.txt")
	assert.Contains(t, byPath(unstaged), "renamed.txt")

	// StageAll and UnstageAll
	require.NoError(t, r.StageAll())
	unstaged, staged, err = r.WorkingStatus()
	require.NoError(t, err)
	assert.Empty(t, unstaged)
	assert.NotEmpty(t, staged)

	require.NoError(t, r.UnstageAll())
	unstaged, staged, err = r.WorkingStatus()
	require.NoError(t, err)
	assert.NotEmpty(t, unstaged)
	assert.Empty(t, staged)

	// Stage specific file and commit
	require.NoError(t, r.StageFile("new.txt", ""))
	_, _, err = r.Commit("   ")
	assert.ErrorIs(t, err, ErrEmptyCommitMsg)

	hash, out, err := r.Commit("feat: add new.txt")
	require.NoError(t, err)
	assert.NotEmpty(t, hash)
	assert.Contains(t, out, "feat: add new.txt")
	assert.Equal(t, hash, tr.Git("rev-parse", "HEAD"))
}

func TestStageAndUnstageUnbornRepo(t *testing.T) {
	tr := testutil.NewRepo(t)
	require.NoError(t, os.WriteFile(filepath.Join(tr.Dir, "first.txt"), []byte("hi\n"), 0o644))
	r, err := Open(tr.Dir)
	require.NoError(t, err)

	require.NoError(t, r.StageFile("first.txt", ""))
	unstaged, staged, err := r.WorkingStatus()
	require.NoError(t, err)
	assert.Empty(t, unstaged)
	require.Len(t, staged, 1)
	assert.Equal(t, "first.txt", staged[0].Path)

	require.NoError(t, r.UnstageFile("first.txt", ""))
	unstaged, staged, err = r.WorkingStatus()
	require.NoError(t, err)
	assert.Empty(t, staged)
	require.Len(t, unstaged, 1)
}

func TestPushWithLogReturnsGitOutput(t *testing.T) {
	c, repo, _, bare := cloned(t)
	tip := c.Commit("push with log", map[string]string{"p.txt": "ok\n"})
	plan, err := repo.PushPlan()
	require.NoError(t, err)

	logOut, err := repo.PushWithLog(context.Background(), plan)
	require.NoError(t, err)
	assert.NotEmpty(t, logOut)
	assert.Contains(t, logOut, "refs/heads/main")
	assert.Equal(t, tip, gitIn(t, bare, "rev-parse", "main"))
}
