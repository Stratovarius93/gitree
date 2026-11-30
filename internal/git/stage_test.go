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

func TestDiscardUnstagedAndStagedAndAll(t *testing.T) {
	tr := testutil.NewRepo(t)
	tr.Commit("init", map[string]string{
		"mod.txt": "orig\n",
		"del.txt": "keep\n",
		"ren.txt": "r1\nr2\nr3\nr4\n",
	})
	r, err := Open(tr.Dir)
	require.NoError(t, err)

	// 1. Discard untracked file ('?')
	require.NoError(t, os.WriteFile(filepath.Join(tr.Dir, "untracked.txt"), []byte("temp\n"), 0o644))
	require.NoError(t, r.DiscardUnstaged(FileChange{Status: '?', Path: "untracked.txt"}))
	_, err = os.Stat(filepath.Join(tr.Dir, "untracked.txt"))
	assert.True(t, os.IsNotExist(err))

	// 2. Discard unstaged on MM file preserves staged part
	require.NoError(t, os.WriteFile(filepath.Join(tr.Dir, "mod.txt"), []byte("orig\nstaged\n"), 0o644))
	require.NoError(t, r.StageFile("mod.txt", ""))
	require.NoError(t, os.WriteFile(filepath.Join(tr.Dir, "mod.txt"), []byte("orig\nstaged\nunstaged\n"), 0o644))
	require.NoError(t, r.DiscardUnstaged(FileChange{Status: 'M', Path: "mod.txt"}))
	unstaged, staged, err := r.WorkingStatus()
	require.NoError(t, err)
	assert.Empty(t, unstaged)
	require.Len(t, staged, 1)
	b, err := os.ReadFile(filepath.Join(tr.Dir, "mod.txt"))
	require.NoError(t, err)
	assert.Equal(t, "orig\nstaged\n", string(b))

	// 3. Discard staged modified file restores to HEAD
	require.NoError(t, r.DiscardStaged(FileChange{Status: 'M', Path: "mod.txt", Staged: true}))
	unstaged, staged, err = r.WorkingStatus()
	require.NoError(t, err)
	assert.Empty(t, unstaged)
	assert.Empty(t, staged)

	// 4. Discard staged added ('A') file deletes it completely
	require.NoError(t, os.WriteFile(filepath.Join(tr.Dir, "added.txt"), []byte("new\n"), 0o644))
	require.NoError(t, r.StageFile("added.txt", ""))
	require.NoError(t, r.DiscardStaged(FileChange{Status: 'A', Path: "added.txt", Staged: true}))
	_, err = os.Stat(filepath.Join(tr.Dir, "added.txt"))
	assert.True(t, os.IsNotExist(err))

	// 5. Discard staged rename ('R') restores old path and deletes new path
	tr.Git("mv", "ren.txt", "renamed.txt")
	require.NoError(t, r.DiscardStaged(FileChange{Status: 'R', Path: "renamed.txt", OldPath: "ren.txt", Staged: true}))
	_, err = os.Stat(filepath.Join(tr.Dir, "renamed.txt"))
	assert.True(t, os.IsNotExist(err))
	_, err = os.Stat(filepath.Join(tr.Dir, "ren.txt"))
	assert.NoError(t, err)

	// 6. DiscardAll cleans both tracked and untracked changes
	require.NoError(t, os.WriteFile(filepath.Join(tr.Dir, "mod.txt"), []byte("dirty\n"), 0o644))
	require.NoError(t, os.Remove(filepath.Join(tr.Dir, "del.txt")))
	require.NoError(t, os.WriteFile(filepath.Join(tr.Dir, "junk.txt"), []byte("junk\n"), 0o644))
	require.NoError(t, r.StageFile("mod.txt", ""))
	require.NoError(t, r.DiscardAll())
	files, err := r.WorkingFiles()
	require.NoError(t, err)
	assert.Empty(t, files)
}

func TestRemoteBranchExistsAndIsMerged(t *testing.T) {
	c, repo, _, _ := cloned(t)
	assert.True(t, repo.RemoteBranchExists("origin/main"))
	assert.False(t, repo.RemoteBranchExists("origin/nope"))

	c.Git("checkout", "-q", "-b", "merged-br")
	c.Git("checkout", "-q", "main")
	assert.True(t, repo.IsBranchMergedToHead("merged-br"))

	c.Git("checkout", "-q", "-b", "unmerged-br")
	c.Commit("ahead", map[string]string{"u.txt": "1\n"})
	c.Git("checkout", "-q", "main")
	assert.False(t, repo.IsBranchMergedToHead("unmerged-br"))
}
