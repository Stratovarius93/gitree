package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Stratovarius93/gitree/internal/git"
	"github.com/Stratovarius93/gitree/internal/testutil"
	"github.com/charmbracelet/lipgloss"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWIPStageUnstageAndQuadrantNavigation(t *testing.T) {
	noDelta(t)
	r := testutil.NewRepo(t)
	r.Commit("base", map[string]string{"a.txt": "alpha\n", "b.txt": "beta\n"})
	require.NoError(t, os.WriteFile(filepath.Join(r.Dir, "a.txt"), []byte("alpha\na-mod\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(r.Dir, "b.txt"), []byte("beta\nb-mod\n"), 0o644))

	m := press(t, sized(loaded(t, r), 130, 34), "space")
	require.Equal(t, ModePreviewFiles, m.mode)
	assert.Equal(t, paneChanges, m.preview.focus)
	require.Len(t, m.preview.unstaged, 2)
	assert.Empty(t, m.preview.staged)
	assert.Contains(t, viewText(m), "Changes (2)")
	assert.Contains(t, viewText(m), "Staged (0)")
	assert.Contains(t, viewText(m), "+a-mod")

	// Move with j -> right diff switches to b.txt automatically
	m = press(t, m, "j")
	assert.Contains(t, viewText(m), "+b-mod")

	// Press space -> git add on b.txt; disappears from Changes and moves to Staged
	m = press(t, m, "space")
	require.Len(t, m.preview.unstaged, 1)
	assert.Equal(t, "a.txt", m.preview.unstaged[0].Path)
	require.Len(t, m.preview.staged, 1)
	assert.Equal(t, "b.txt", m.preview.staged[0].Path)
	assert.Contains(t, viewText(m), "Changes (1)")
	assert.Contains(t, viewText(m), "Staged (1)")

	// Stage the remaining file -> focus moves automatically to Staged
	m = press(t, m, "space")
	assert.Empty(t, m.preview.unstaged)
	require.Len(t, m.preview.staged, 2)
	assert.Equal(t, paneStaged, m.preview.focus)

	// Press space in Staged -> unstages selected file back to Changes
	m = press(t, m, "space")
	assert.Len(t, m.preview.unstaged, 1)
	assert.Len(t, m.preview.staged, 1)

	// Press 'a' -> stages all remaining unstaged files
	m = press(t, m, "a")
	assert.Empty(t, m.preview.unstaged)
	assert.Len(t, m.preview.staged, 2)

	// Press 'a' again when all staged -> unstages all back to Changes
	m = press(t, m, "a")
	assert.Len(t, m.preview.unstaged, 2)
	assert.Empty(t, m.preview.staged)

	// Tab / Shift+Tab cycles Changes -> Staged -> Diff -> Changes
	assert.Equal(t, paneChanges, m.preview.focus)
	m = press(t, m, "tab")
	assert.Equal(t, paneStaged, m.preview.focus)
	m = press(t, m, "tab")
	assert.Equal(t, paneDiff, m.preview.focus)
	m = press(t, m, "shift+tab")
	assert.Equal(t, paneStaged, m.preview.focus)
	assertFits(t, m)
}

func TestWIPFullFlowStageCommitColorAndPushOK(t *testing.T) {
	noDelta(t)
	bare, _ := testutil.NewOrigin(t)
	c := testutil.Clone(t, bare)
	require.NoError(t, os.WriteFile(filepath.Join(c.Dir, "base.txt"), []byte("base\nupdated\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(c.Dir, "feature.go"), []byte("package main\n"), 0o644))

	m := press(t, sized(loaded(t, c), 140, 36), "space")
	require.Equal(t, ModePreviewFiles, m.mode)
	require.Len(t, m.preview.unstaged, 2)

	// Stage both files with space
	m = press(t, m, "space", "space")
	require.Empty(t, m.preview.unstaged)
	require.Len(t, m.preview.staged, 2)
	assert.Equal(t, paneStaged, m.preview.focus)

	// Press c to focus commit message, including 'q' to ensure 'q' does not quit!
	m = press(t, m, "c")
	require.Equal(t, paneCommit, m.preview.focus)
	m = typeText(t, m, "feat: quick wip flow")
	m = press(t, m, "enter")

	// Commit succeeded: files stay in bottom quadrant, marked Ready to push in committedColor!
	require.Empty(t, m.preview.staged)
	require.Len(t, m.preview.committed, 2)
	assert.Equal(t, ModePreviewFiles, m.mode, "WIP window stays open after commit so user can push")

	v := viewText(m)
	assert.Contains(t, v, "Ready to push (2)")
	assert.Contains(t, v, "✓  base.txt")
	assert.Contains(t, v, "✓  feature.go")

	// Verify distinct color (committedColor) is rendered on committed files
	readyIcon := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(committedColor)).Render("✓")
	assert.Contains(t, m.View(), readyIcon)

	// Moving cursor with j/k over committed files still previews their diff on the right!
	assert.Contains(t, viewText(m), "+updated")
	m = press(t, m, "j")
	assert.Contains(t, viewText(m), "+package main")

	// Step-by-step push verification: verify loading state first before settling!
	var pushCmd = m.Init() // placeholder
	m, pushCmd = update(m, keyMsg("p"))
	require.NotNil(t, m.preview.push)
	assert.True(t, m.preview.push.running, "push modal enters loading state immediately")
	assert.Contains(t, viewText(m), "Pushing to origin/main")
	assertFits(t, m)

	// Now settle the async git push command
	m = settle(t, m, pushCmd)
	require.NotNil(t, m.preview.push)
	assert.False(t, m.preview.push.running)
	assert.Empty(t, m.preview.push.err)

	modalText := viewText(m)
	assert.Contains(t, modalText, "✓ Everything is OK — push completed!")
	assert.Contains(t, modalText, "refs/heads/main")
	assert.Contains(t, modalText, "[ OK (Enter) ]")
	assertFits(t, m)

	// Verify remote bare repository actually received the commit!
	localHead := c.Git("rev-parse", "HEAD")
	remoteCheck := testutil.Clone(t, bare)
	assert.Equal(t, localHead, remoteCheck.Git("rev-parse", "HEAD"))
	assert.Equal(t, "feat: quick wip flow", strings.TrimSpace(remoteCheck.Git("log", "-1", "--format=%s")))

	// Press Enter on [ OK ] -> closes modal AND // WIP window, returning to main graph!
	m = press(t, m, "enter")
	assert.Equal(t, ModeList, m.mode)
	assert.Nil(t, m.preview.push)
	assert.Contains(t, viewText(m), "feat: quick wip flow")
}

func TestWIPPushFailureKeepsWIPOpen(t *testing.T) {
	noDelta(t)
	r := testutil.NewRepo(t) // no 'origin' remote configured
	r.Commit("base", map[string]string{"a.txt": "1\n"})
	require.NoError(t, os.WriteFile(filepath.Join(r.Dir, "a.txt"), []byte("2\n"), 0o644))

	m := press(t, sized(loaded(t, r), 120, 32), "space", "space", "c")
	m = typeText(t, m, "local commit")
	m = press(t, m, "enter")
	require.Len(t, m.preview.committed, 1)

	// Pressing p fails because there is no 'origin' remote
	m = press(t, m, "p")
	require.NotNil(t, m.preview.push)
	assert.False(t, m.preview.push.running)
	assert.Contains(t, m.preview.push.err, "no remote 'origin'")
	assert.Contains(t, viewText(m), "Push failed")

	// Pressing Enter dismisses only the error modal, keeping // WIP open
	m = press(t, m, "enter")
	assert.Equal(t, ModePreviewFiles, m.mode)
	assert.Nil(t, m.preview.push)
	assert.Len(t, m.preview.committed, 1)
}

func TestWIPDiscardSelectedAndDiscardAll(t *testing.T) {
	noDelta(t)
	r := testutil.NewRepo(t)
	r.Commit("base", map[string]string{"mod.txt": "orig\n", "keep.txt": "keep\n"})
	require.NoError(t, os.WriteFile(filepath.Join(r.Dir, "mod.txt"), []byte("dirty\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(r.Dir, "new.txt"), []byte("untracked\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(r.Dir, "staged.txt"), []byte("staged\n"), 0o644))
	r.Git("add", "staged.txt")

	m := press(t, sized(loaded(t, r), 130, 34), "space")
	require.Equal(t, ModePreviewFiles, m.mode)
	require.Len(t, m.preview.unstaged, 2)
	require.Len(t, m.preview.staged, 1)

	// 1. Cancel discard with 'n' leaves file untouched
	m = press(t, m, "d")
	require.NotNil(t, m.preview.confirm)
	assert.Contains(t, viewText(m), "Discard unstaged changes to mod.txt?")
	m = press(t, m, "n")
	assert.Nil(t, m.preview.confirm)
	assert.Len(t, m.preview.unstaged, 2)

	// 2. Confirm discard on tracked file ('mod.txt') with 'y'
	m = press(t, m, "d", "y")
	require.Len(t, m.preview.unstaged, 1)
	assert.Equal(t, "new.txt", m.preview.unstaged[0].Path)
	b, err := os.ReadFile(filepath.Join(r.Dir, "mod.txt"))
	require.NoError(t, err)
	assert.Equal(t, "orig\n", string(b))

	// 3. Confirm delete on untracked file ('new.txt') with 'enter' -> focus moves to Staged
	m = press(t, m, "d")
	require.NotNil(t, m.preview.confirm)
	assert.Contains(t, viewText(m), "Delete untracked file new.txt?")
	m = press(t, m, "enter")
	assert.Empty(t, m.preview.unstaged)
	assert.Equal(t, paneStaged, m.preview.focus)
	_, err = os.Stat(filepath.Join(r.Dir, "new.txt"))
	assert.True(t, os.IsNotExist(err))

	// 4. Add more dirty files and run 'D' (Discard All) -> closes // WIP back to ModeList
	require.NoError(t, os.WriteFile(filepath.Join(r.Dir, "extra.txt"), []byte("x\n"), 0o644))
	m = settle(t, m, m.loadPreviewFiles(true))
	m = press(t, m, "D")
	require.NotNil(t, m.preview.confirm)
	assert.Contains(t, viewText(m), "Discard ALL uncommitted and untracked changes")
	// Enter does not confirm DiscardAll (yesOnly); 'y' confirms
	m = press(t, m, "enter")
	require.NotNil(t, m.preview.confirm)
	m = press(t, m, "y")
	assert.Equal(t, ModeList, m.mode, "all WIP changes discarded -> closes WIP window cleanly")
	assert.Empty(t, r.Git("status", "--porcelain"))
}

func TestMenuDeleteThreeCasesAndRemoteStaysVisible(t *testing.T) {
	bare, seed := testutil.NewOrigin(t)
	// Create 'develop' on origin, clone it, then advance origin/develop ahead of local develop!
	seed.Git("checkout", "-q", "-b", "develop")
	seed.Commit("develop-old", map[string]string{"d.txt": "old\n"})
	seed.Git("push", "-q", "-u", "origin", "develop")

	c := testutil.Clone(t, bare)
	c.Git("checkout", "-q", "develop")
	c.Git("checkout", "-q", "main")

	// Advance origin/develop on remote and fetch so origin/develop sits ABOVE local develop
	seed.Commit("develop-new", map[string]string{"d.txt": "new\n"})
	seed.Git("push", "-q", "origin", "develop")
	c.Git("fetch", "-q", "origin")

	// Also create a synced branch 'synced' where local and remote sit on the SAME commit
	c.Git("checkout", "-q", "-b", "synced")
	c.Commit("synced-tip", map[string]string{"s.txt": "1\n"})
	c.Git("push", "-q", "-u", "origin", "synced")
	c.Git("checkout", "-q", "main")

	m := loaded(t, c)
	require.Equal(t, git.ScopeDefault, m.scope, "opens in clean local-branches view by default")

	// Case 1: Local-only row ('develop' behind 'origin/develop') -> 'd' goes straight to local confirm!
	m = selectWhere(t, m, hasLabel("develop"))
	m = press(t, m, "x")
	require.Equal(t, ModeMenu, m.mode)
	assert.Equal(t, "Delete", itemLabel(m.menu.items, "d"), "local-only row shows direct Delete, not submenu")
	m = press(t, m, "d")
	require.Equal(t, ModeConfirm, m.mode, "directly confirms deleting local branch")
	assert.Equal(t, "Delete branch develop?", m.confirm.text)
	// Confirm deleting local 'develop' (unmerged into main -> confirm twice)
	m = press(t, m, "y", "y")
	assert.Empty(t, c.Git("branch", "--list", "develop"))
	assert.Equal(t, git.ScopeDefault, m.scope, "stays in clean local-branches view")

	// Crucial check: 'origin/develop' STILL remains visible in local-branches view after deleting local 'develop'!
	m = selectWhere(t, m, hasLabel("origin/develop"))
	assert.Contains(t, viewText(m), "origin/develop")

	// Case 2: Remote-only row ('origin/develop') -> 'd' goes straight to remote confirm!
	m = press(t, m, "x")
	require.Equal(t, ModeMenu, m.mode)
	assert.Equal(t, "Delete remote origin/develop", itemLabel(m.menu.items, "d"))
	m = press(t, m, "esc")

	// Case 3: Combined local+remote row ('synced' + 'origin/synced' on same commit) -> 'd' shows all 3 options!
	m = selectWhere(t, m, hasLabel("synced"))
	m = press(t, m, "x", "d")
	require.Equal(t, ModeMenu, m.mode)
	assert.Equal(t, "Delete synced", m.menu.title)
	assert.Equal(t, []string{"d", "D", "b"}, itemKeys(m.menu.items))

	// Choose 'b' (Delete both) -> confirms, warns Not merged, deletes both!
	m = press(t, m, "b", "y", "y")
	assert.Equal(t, "deleted synced and origin/synced", m.status)
	assert.Empty(t, c.Git("branch", "--list", "synced"))
	assert.Empty(t, c.Git("ls-remote", "--heads", bare, "synced"))

	// Checked-out 'main' (combined with origin/main) -> 'd' shows 3 options; choosing 'd' shows GitKraken refusal
	m = selectWhere(t, m, hasLabel("main"))
	m = press(t, m, "x", "d")
	require.Equal(t, ModeMenu, m.mode)
	assert.Equal(t, []string{"d", "D", "b"}, itemKeys(m.menu.items))
	m = press(t, m, "d")
	require.Equal(t, ModeNotice, m.mode)
	assert.Contains(t, viewText(m), "Can't delete branch")
	assert.Contains(t, viewText(m), "main is currently checked out")
}
