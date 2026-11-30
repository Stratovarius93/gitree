package ui

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Stratovarius93/gitree/internal/git"
	"github.com/Stratovarius93/gitree/internal/github"
	"github.com/Stratovarius93/gitree/internal/testutil"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mergeRepo: main ← develop (current) and feature/login one commit ahead.
func mergeRepo(t *testing.T) (*testutil.Repo, string) {
	r := testutil.NewRepo(t)
	r.Commit("base", map[string]string{"a": "1"})
	r.Branch("develop")
	r.Git("checkout", "-q", "-b", "feature/login")
	tip := r.Commit("login form", map[string]string{"login": "1"})
	r.Checkout("develop")
	return r, tip
}

func headOf(r *testutil.Repo) string { return r.Git("rev-parse", "HEAD") }

// execRecorder replaces the model's tea.ExecProcess and records the commands.
type execRecorder struct{ cmds []*exec.Cmd }

func (e *execRecorder) exec(c *exec.Cmd, fn tea.ExecCallback) tea.Cmd {
	e.cmds = append(e.cmds, c)
	return tea.ExecProcess(c, fn)
}

func TestConfirmBeforeMerge(t *testing.T) {
	r, tip := mergeRepo(t)
	before := headOf(r)
	m := loaded(t, r)
	m = selectWhere(t, m, hasLabel("feature/login"))

	m = press(t, m, "x", "m")
	require.Equal(t, ModeConfirm, m.mode)
	assert.Equal(t, "Merge feature/login → develop?", m.confirm.text)
	assert.Contains(t, viewText(m), "Merge feature/login → develop?")

	m = press(t, m, "n")
	assert.Equal(t, ModeList, m.mode)
	assert.Equal(t, before, headOf(r))
	m = press(t, m, "x", "m", "esc")
	assert.Equal(t, ModeList, m.mode)
	assert.Equal(t, before, headOf(r))

	m = press(t, m, "x", "m", "y")
	assert.Equal(t, ModeList, m.mode)
	assert.Equal(t, tip, headOf(r), "fast-forward merge")
	assert.Equal(t, tip, m.selectedHash(), "selects the result")
	assert.Equal(t, "develop", m.branch)

	// enter never confirms: a double enter (menu + dialog) must not act
	r.Git("reset", "-q", "--hard", before)
	m = press(t, m, "r")
	m = selectWhere(t, m, hasLabel("feature/login"))
	m = press(t, m, "x", "enter", "enter")
	assert.Equal(t, ModeConfirm, m.mode)
	assert.Equal(t, before, headOf(r))
	assert.Contains(t, viewText(m), "y yes · n/esc no")
	assert.NotContains(t, viewText(m), "enter")
	m = press(t, m, "esc")
	assert.Equal(t, ModeList, m.mode)
	assert.Equal(t, before, headOf(r))
}

func TestDirtyShowsWarning(t *testing.T) {
	r, _ := mergeRepo(t)
	before := headOf(r)
	m := loaded(t, r)
	m = selectWhere(t, m, hasLabel("feature/login"))
	m = press(t, m, "x", "c")
	require.Equal(t, ModeConfirm, m.mode)
	assert.Equal(t, "Check out feature/login?", m.confirm.text)
	writeFile(t, r, "a", "dirty") // changed while the question was open
	m = press(t, m, "y")
	require.Equal(t, ModeNotice, m.mode, "a dialog, not a status flash")
	assert.Equal(t, "Can't check out", m.notice.title)
	require.Len(t, m.notice.files, 1)
	assert.Equal(t, "a", m.notice.files[0].Path)
	assert.Contains(t, viewText(m), "uncommitted changes")
	assert.Contains(t, viewText(m), "s  Stash changes, check out feature/login, then restore them")
	m = press(t, m, "enter")
	assert.Equal(t, ModeList, m.mode)
	assert.Equal(t, before, headOf(r))
	assert.Equal(t, "develop", r.Git("branch", "--show-current"))
}

func TestInProgressShowsWarning(t *testing.T) {
	r := testutil.NewRepo(t)
	r.Commit("base", map[string]string{"a": "base"})
	r.Branch("other")
	r.Checkout("other")
	r.Commit("other change", map[string]string{"a": "other"})
	r.Checkout("main")
	r.Commit("main change", map[string]string{"a": "main"})
	repo, err := git.Open(r.Dir)
	require.NoError(t, err)
	require.Error(t, repo.Merge("other"))

	m := loaded(t, r)
	m = selectWhere(t, m, hasLabel("other"))
	m = press(t, m, "x", "c", "y")
	require.Equal(t, ModeNotice, m.mode)
	assert.Equal(t, "Can't check out", m.notice.title)
	assert.Contains(t, m.notice.text, "in progress")
	assert.Equal(t, "main", r.Git("branch", "--show-current"))
}

func conflictModel(t *testing.T) (Model, *testutil.Repo, *execRecorder) {
	r := testutil.NewRepo(t)
	r.Commit("base", map[string]string{"a": "base"})
	r.Branch("other")
	r.Checkout("other")
	r.Commit("other change", map[string]string{"a": "other"})
	r.Checkout("main")
	r.Commit("main change", map[string]string{"a": "main"})
	m := loaded(t, r)
	rec := &execRecorder{}
	m.execProcess = rec.exec
	return m, r, rec
}

func TestConflictOffersLazygit(t *testing.T) {
	m, r, rec := conflictModel(t)
	m = selectWhere(t, m, hasLabel("other"))
	m = press(t, m, "x", "m", "y")
	require.Equal(t, ModeConfirm, m.mode)
	assert.Equal(t, "Conflict in merge. Open lazygit to resolve it?", m.confirm.text)
	assert.Contains(t, m.status, "CONFLICT")

	m, cmd := update(m, keyMsg("y"))
	assert.Equal(t, ModeList, m.mode)
	require.NotNil(t, cmd)
	require.Len(t, rec.cmds, 1)
	assert.Equal(t, []string{"lazygit", "-p", m.repo.Root()}, rec.cmds[0].Args)
	assert.Equal(t, "tea.execMsg", fmt.Sprintf("%T", cmd()))
	assert.Contains(t, r.Git("status"), "Unmerged", "the conflict is left for lazygit")
}

func TestConflictDeclinedLeavesRepo(t *testing.T) {
	m, r, rec := conflictModel(t)
	m = selectWhere(t, m, hasLabel("other"))
	m = press(t, m, "x", "m", "y", "n")
	assert.Equal(t, ModeList, m.mode)
	assert.Empty(t, rec.cmds)
	assert.Contains(t, r.Git("status"), "Unmerged", "conflict is not aborted")
}

func TestCherryPickConfirmAndSelect(t *testing.T) {
	r := testutil.NewRepo(t)
	r.Commit("base", map[string]string{"a": "1"})
	r.Git("checkout", "-q", "-b", "topic")
	pick := r.Commit("picked", map[string]string{"p": "1"})
	r.Commit("topic tip", map[string]string{"q": "1"})
	r.Checkout("main")
	r.Commit("main diverges", map[string]string{"m": "1"})
	m := loaded(t, r)
	m = selectWhere(t, m, atHash(pick))
	m = press(t, m, "x", "p")
	require.Equal(t, ModeConfirm, m.mode)
	assert.Equal(t, "Cherry-pick "+pick[:7]+" → main?", m.confirm.text)
	m = press(t, m, "y")
	newHead := headOf(r)
	assert.NotEqual(t, pick, newHead)
	assert.Equal(t, "picked", r.Git("log", "-1", "--format=%s"))
	assert.Equal(t, newHead, m.selectedHash())
}

func TestCheckoutCommitWarnsDetached(t *testing.T) {
	r := testutil.NewRepo(t)
	first := r.Commit("first", map[string]string{"a": "1"})
	r.Commit("second", map[string]string{"a": "2"})
	m := loaded(t, r)
	m = selectWhere(t, m, atHash(first))
	m = press(t, m, "x", "c")
	require.Equal(t, ModeConfirm, m.mode)
	assert.Contains(t, m.confirm.text, "Check out "+first[:7]+"?")
	assert.Contains(t, m.confirm.text, "HEAD will be detached")
	m = press(t, m, "y")
	assert.Equal(t, first, headOf(r))
	assert.Equal(t, "", m.branch)
	assert.Equal(t, first, m.selectedHash())
	// detached: the commit menu has no cherry-pick
	m = press(t, m, "x")
	assert.Equal(t, []string{"c", "b", "t", "T", "y", "Y", "M"}, itemKeys(m.menu.items))
}

func TestCheckoutRemoteBranch(t *testing.T) {
	up := testutil.NewRepo(t)
	up.Commit("base", map[string]string{"a": "1"})
	up.Git("checkout", "-q", "-b", "x")
	tip := up.Commit("x work", map[string]string{"x": "1"})
	up.Checkout("main")
	clone := testutil.NewRepo(t)
	clone.Git("remote", "add", "origin", up.Dir)
	clone.Git("fetch", "-q", "origin")
	clone.Git("checkout", "-q", "-b", "main", "origin/main")
	m := loaded(t, clone)
	m = press(t, m, "a")
	m = selectWhere(t, m, hasLabel("origin/x"))
	m = press(t, m, "x", "c")
	require.Equal(t, ModeConfirm, m.mode)
	assert.Contains(t, m.confirm.text, "Check out origin/x as a new local branch x tracking it?")
	m = press(t, m, "y")
	assert.Equal(t, "x", clone.Git("branch", "--show-current"))
	assert.Equal(t, tip, m.selectedHash())
}

func TestCreateBranchFlow(t *testing.T) {
	r := testutil.NewRepo(t)
	first := r.Commit("first", map[string]string{"a": "1"})
	r.Commit("second", map[string]string{"a": "2"})
	m := loaded(t, r)
	m = selectWhere(t, m, atHash(first))

	m = press(t, m, "x", "b")
	require.Equal(t, ModeInput, m.mode)
	m = press(t, m, "b", "a", "d", ".", ".", "x", "enter")
	assert.Equal(t, ModeInput, m.mode, "invalid name keeps the input open")
	assert.Contains(t, viewText(m), "invalid branch name")
	m = press(t, m, "esc")
	assert.Equal(t, ModeList, m.mode)

	m = press(t, m, "x", "b")
	for _, c := range "feature/new" {
		m = press(t, m, string(c))
	}
	m = press(t, m, "enter")
	assert.Equal(t, first, r.Git("rev-parse", "feature/new"))
	require.Equal(t, ModeConfirm, m.mode)
	assert.Equal(t, "Check out feature/new?", m.confirm.text)
	assert.Equal(t, first, m.selectedHash(), "selects the new branch")
	assert.True(t, hasLabel("feature/new")(*m.Selected()))

	m = press(t, m, "y")
	assert.Equal(t, "feature/new", r.Git("branch", "--show-current"))
	assert.Equal(t, first, m.selectedHash())
}

func TestCreateBranchDeclineCheckout(t *testing.T) {
	r := testutil.NewRepo(t)
	r.Commit("first", map[string]string{"a": "1"})
	m := loaded(t, r)
	m = press(t, m, "x", "b", "t", "o", "p", "enter", "n")
	assert.Equal(t, ModeList, m.mode)
	assert.Equal(t, "main", r.Git("branch", "--show-current"))
	r.Git("rev-parse", "top")
}

func TestCopyAndOpen(t *testing.T) {
	r := testutil.NewRepo(t)
	first := r.Commit("first\n\nwith a body", map[string]string{"a": "1"})
	r.Commit("second", map[string]string{"a": "2"})
	r.Git("checkout", "-q", "-b", "feature")
	r.Commit("third", map[string]string{"a": "3"})
	r.Checkout("main")
	m := loaded(t, r)
	url := "https://github.com/o/r/pull/7"
	m, _ = update(m, prsLoadedMsg{prs: map[string]github.PR{"feature": {Number: 7, URL: url, Head: "feature"}}})
	fs := m.sys.(*fakeSystem)

	m = selectWhere(t, m, hasLabel("feature"))
	m = press(t, m, "y")
	assert.Equal(t, []string{"feature"}, fs.copied)
	assert.Equal(t, "copied", m.status)

	m = selectWhere(t, m, atHash(first))
	m = press(t, m, "y")
	assert.Equal(t, first, fs.copied[1])
	m = press(t, m, "x", "Y")
	assert.Equal(t, ModeList, m.mode)
	assert.Equal(t, first[:7], fs.copied[2])
	m = press(t, m, "x", "M")
	assert.Equal(t, "first\n\nwith a body", fs.copied[3])
	m = press(t, m, "o")
	assert.Empty(t, fs.opened, "no PR on this row")

	m = selectWhere(t, m, hasLabel("feature"))
	m = press(t, m, "x", "u")
	assert.Equal(t, url, fs.copied[4])
	m = press(t, m, "x", "h")
	assert.Len(t, m.selectedHash(), 40)
	assert.Equal(t, m.selectedHash(), fs.copied[5])
	m = press(t, m, "x", "y")
	assert.Equal(t, "feature", fs.copied[6])
	m = press(t, m, "x", "o")
	assert.Equal(t, []string{url}, fs.opened)
	m = press(t, m, "o")
	assert.Equal(t, []string{url, url}, fs.opened)
	assert.Equal(t, ModeList, m.mode)
}

func TestLazygitKey(t *testing.T) {
	r := testutil.NewRepo(t)
	r.Commit("first", map[string]string{"a": "1"})
	m := loaded(t, r)
	rec := &execRecorder{}
	m.execProcess = rec.exec

	m, cmd := update(m, keyMsg("L"))
	require.NotNil(t, cmd)
	require.Len(t, rec.cmds, 1)
	assert.Equal(t, []string{"lazygit", "-p", m.repo.Root()}, rec.cmds[0].Args)
	assert.Equal(t, "tea.execMsg", fmt.Sprintf("%T", cmd()))

	gen := m.gen
	m, cmd = update(m, lazygitDoneMsg{})
	require.NotNil(t, cmd, "returning from lazygit reloads")
	assert.Greater(t, m.gen, gen)
	m = settle(t, m, cmd)
	assert.True(t, m.loaded)

	m.sys.(*fakeSystem).missing = map[string]bool{"lazygit": true}
	m, _ = update(m, keyMsg("L"))
	assert.Len(t, rec.cmds, 1)
	assert.Equal(t, "lazygit is not installed", m.status)
}

func TestLazygitCmd(t *testing.T) {
	assert.Equal(t, []string{"lazygit", "-p", "/some/repo"}, lazygitCmd("/some/repo").Args)
	// The default runner is tea.ExecProcess.
	r := testutil.NewRepo(t)
	r.Commit("first", map[string]string{"a": "1"})
	m := loaded(t, r)
	_, cmd := update(m, keyMsg("L"))
	require.NotNil(t, cmd)
	assert.Equal(t, "tea.execMsg", fmt.Sprintf("%T", cmd()))
}

func TestActionInFlightRefusesKeys(t *testing.T) {
	r, tip := mergeRepo(t)
	m := loaded(t, r)
	rec := &execRecorder{}
	m.execProcess = rec.exec
	m = selectWhere(t, m, hasLabel("feature/login"))
	m = press(t, m, "x", "m")
	m, cmd := update(m, keyMsg("y")) // dispatched, not finished
	require.NotNil(t, cmd)
	assert.True(t, m.acting)

	m = press(t, m, "x")
	assert.Equal(t, ModeList, m.mode, "no menu while an action runs")
	assert.Equal(t, "action in progress…", m.status)
	m = press(t, m, "L")
	assert.Empty(t, rec.cmds, "no lazygit while an action runs")

	ran := false
	m.confirm = confirmState{text: "x", yes: func(m Model) (Model, tea.Cmd) { ran = true; return m, nil }}
	m.mode = ModeConfirm
	m = press(t, m, "y")
	assert.False(t, ran, "no confirm while an action runs")
	m.mode = ModeList

	m = settle(t, m, cmd)
	assert.False(t, m.acting)
	assert.Equal(t, tip, headOf(r))
	m = press(t, m, "x")
	assert.Equal(t, ModeMenu, m.mode)
}

func TestFollowUpConfirmNotForced(t *testing.T) {
	r := testutil.NewRepo(t)
	r.Commit("first", map[string]string{"a": "1"})
	m := loaded(t, r)
	m = press(t, m, "x", "b", "t", "o", "p")
	m, cmd := update(m, keyMsg("enter"))
	m = press(t, m, "?")
	require.Equal(t, ModeHelp, m.mode)
	m = settle(t, m, cmd)
	assert.Equal(t, ModeHelp, m.mode, "help stays open")
	assert.Equal(t, "branch top created", m.status)
	m = press(t, m, "esc", "y") // a later y is a plain copy, not a hidden checkout
	assert.Equal(t, "main", r.Git("branch", "--show-current"))

	cm, cr, rec := conflictModel(t)
	cm = selectWhere(t, cm, hasLabel("other"))
	cm = press(t, cm, "x", "m")
	cm, cmd = update(cm, keyMsg("y"))
	cm = press(t, cm, "enter")
	require.Equal(t, ModeDetail, cm.mode)
	cm = settle(t, cm, cmd)
	assert.Equal(t, ModeDetail, cm.mode, "detail stays open")
	assert.Contains(t, cm.status, "conflict in merge: resolve it in lazygit (L)")
	assert.Empty(t, rec.cmds)
	assert.Contains(t, cr.Git("status"), "Unmerged")
}

func TestStaleBranchMergeRefused(t *testing.T) {
	r, _ := mergeRepo(t)
	m := loaded(t, r)
	m = selectWhere(t, m, hasLabel("feature/login"))
	m = press(t, m, "x", "m")
	require.Equal(t, "Merge feature/login → develop?", m.confirm.text)
	r.Checkout("main") // the current branch changes behind gitree's back
	before := headOf(r)
	m = press(t, m, "y")
	assert.Contains(t, m.status, "current branch is main, not develop")
	assert.Equal(t, before, headOf(r))
	assert.Equal(t, "main", r.Git("branch", "--show-current"))
}

func TestStaleBranchCherryPickRefused(t *testing.T) {
	r := testutil.NewRepo(t)
	r.Commit("base", map[string]string{"a": "1"})
	r.Git("checkout", "-q", "-b", "topic")
	pick := r.Commit("picked", map[string]string{"p": "1"})
	r.Commit("topic tip", map[string]string{"q": "1"})
	r.Checkout("main")
	r.Commit("main diverges", map[string]string{"m": "1"})
	m := loaded(t, r)
	m = selectWhere(t, m, atHash(pick))
	m = press(t, m, "x", "p")
	r.Checkout("topic")
	before := headOf(r)
	m = press(t, m, "y")
	assert.Contains(t, m.status, "current branch is topic, not main")
	assert.Equal(t, before, headOf(r))
}

func TestCheckoutRemoteWithLocalCopy(t *testing.T) {
	up := testutil.NewRepo(t)
	up.Commit("base", map[string]string{"a": "1"})
	up.Branch("x")
	clone := testutil.NewRepo(t)
	clone.Git("remote", "add", "origin", up.Dir)
	clone.Git("fetch", "-q", "origin")
	clone.Git("checkout", "-q", "-b", "main", "origin/main")
	clone.Git("branch", "--track", "mine", "origin/x")
	local := clone.Git("rev-parse", "mine")
	up.Checkout("x")
	up.Commit("x moves", map[string]string{"x": "1"})
	clone.Git("fetch", "-q", "origin") // origin/x is now ahead of mine

	m := loaded(t, clone)
	m = selectWhere(t, m, hasLabel("origin/x"))
	m = press(t, m, "x", "c")
	require.Equal(t, ModeConfirm, m.mode)
	assert.Equal(t, "Check out mine (tracks origin/x)?", m.confirm.text)
	m = press(t, m, "y")
	assert.Empty(t, m.status)
	assert.Equal(t, "mine", clone.Git("branch", "--show-current"))
	assert.Equal(t, local, headOf(clone), "the local copy, not a new branch")
	assert.Equal(t, local, m.selectedHash())
}

func TestCreateBranchExisting(t *testing.T) {
	r := testutil.NewRepo(t)
	r.Commit("first", map[string]string{"a": "1"})
	m := loaded(t, r)
	m = press(t, m, "x", "b", "m", "a", "i", "n", "enter")
	assert.Equal(t, ModeInput, m.mode)
	assert.Contains(t, viewText(m), "branch already exists")
}

func TestEmptyCherryPickOffersLazygit(t *testing.T) {
	r := testutil.NewRepo(t)
	r.Commit("base", map[string]string{"a": "1"})
	r.Git("checkout", "-q", "-b", "topic")
	pick := r.Commit("change", map[string]string{"a": "2"})
	r.Commit("topic tip", map[string]string{"b": "1"})
	r.Checkout("main")
	r.Commit("same change", map[string]string{"a": "2"})
	m := loaded(t, r)
	m = selectWhere(t, m, atHash(pick))
	m = press(t, m, "x", "p", "y")
	require.Equal(t, ModeConfirm, m.mode)
	assert.Equal(t, "Operation in progress", m.confirm.title)
	assert.Equal(t, "cherry-pick is unfinished. Open lazygit to finish it?", m.confirm.text)
}

func TestRenameFlow(t *testing.T) {
	r := testutil.NewRepo(t)
	r.Commit("base", map[string]string{"a": "1"})
	r.Git("checkout", "-q", "-b", "feature")
	tip := r.Commit("work", map[string]string{"b": "1"})
	r.Checkout("main")
	m := loaded(t, r)
	m = selectWhere(t, m, hasLabel("feature"))

	m = press(t, m, "x", "r")
	require.Equal(t, ModeInput, m.mode)
	assert.Equal(t, "Rename feature", m.input.title)
	assert.Equal(t, "feature", m.input.field.Value())
	m = press(t, m, "ctrl+u")
	m = typeText(t, m, "main")
	m = press(t, m, "enter")
	assert.Equal(t, ModeInput, m.mode)
	assert.Contains(t, viewText(m), "branch already exists")
	m = press(t, m, "esc")

	m = press(t, m, "x", "r", "ctrl+u")
	m = typeText(t, m, "feature2")
	m = press(t, m, "enter")
	assert.Equal(t, ModeList, m.mode)
	assert.Equal(t, tip, r.Git("rev-parse", "feature2"))
	assert.Equal(t, "renamed to feature2", m.status)
	assert.Equal(t, tip, m.selectedHash(), "keeps the selection")
}

func TestDeleteMergedFlow(t *testing.T) {
	r := testutil.NewRepo(t)
	r.Commit("base", map[string]string{"a": "1"})
	r.Branch("feature")
	r.Commit("second", map[string]string{"a": "2"})
	m := loaded(t, r)
	m = selectWhere(t, m, hasLabel("feature"))
	m = press(t, m, "x", "d")
	require.Equal(t, ModeConfirm, m.mode)
	assert.Equal(t, "Delete branch feature?", m.confirm.text)
	m = press(t, m, "y")
	assert.Equal(t, ModeList, m.mode)
	assert.Empty(t, r.Git("branch", "--list", "feature"))
	assert.Equal(t, "deleted feature", m.status)
}

func TestDeleteUnmergedFlow(t *testing.T) {
	r, _ := mergeRepo(t)
	m := loaded(t, r)
	m = selectWhere(t, m, hasLabel("feature/login"))
	m = press(t, m, "x", "d", "y")
	require.Equal(t, ModeConfirm, m.mode)
	assert.Equal(t, "Not merged", m.confirm.title)
	assert.Equal(t, "feature/login is not fully merged. Delete it anyway? Its commits may become unreachable.", m.confirm.text)
	m = press(t, m, "n")
	assert.Equal(t, ModeList, m.mode)
	assert.NotEmpty(t, r.Git("branch", "--list", "feature/login"))

	m = press(t, m, "x", "d", "y", "y")
	assert.Equal(t, ModeList, m.mode)
	assert.Empty(t, r.Git("branch", "--list", "feature/login"))
	assert.Equal(t, "deleted feature/login", m.status)
}

func TestDeleteUnmergedNotAskingSetsHint(t *testing.T) {
	r, _ := mergeRepo(t)
	m := loaded(t, r)
	m.mode = ModeHelp
	nm, _ := m.onActionDone(actionDoneMsg{err: fmt.Errorf("%w: feature/login", git.ErrNotMerged), op: "delete", ref: "feature/login"})
	m = nm.(Model)
	assert.Equal(t, ModeHelp, m.mode, "no question while another view shows")
	assert.Contains(t, m.status, "feature/login is not fully merged")
}

func TestSetUpstreamFlow(t *testing.T) {
	bare, _ := testutil.NewOrigin(t)
	r := testutil.Clone(t, bare)
	r.Git("checkout", "-q", "-b", "f")
	r.Commit("f work", map[string]string{"f": "1"})
	r.Git("push", "-q", "origin", "f")
	r.Checkout("main")
	m := loaded(t, r)
	m = selectWhere(t, m, hasLabel("f"))
	m = press(t, m, "x", "U")
	require.Equal(t, ModeInput, m.mode)
	assert.Equal(t, "Set upstream of f", m.input.title)
	assert.Equal(t, "origin/f", m.input.field.Value())
	m = press(t, m, "enter")
	assert.Equal(t, ModeList, m.mode)
	assert.Equal(t, "origin/f", r.Git("rev-parse", "--abbrev-ref", "f@{u}"))
	assert.Equal(t, "upstream set to origin/f", m.status)
}

func TestTagFlows(t *testing.T) {
	r := testutil.NewRepo(t)
	first := r.Commit("first", map[string]string{"a": "1"})
	r.Commit("second", map[string]string{"a": "2"})
	m := loaded(t, r)
	m = selectWhere(t, m, atHash(first))

	m = press(t, m, "x", "t")
	require.Equal(t, ModeInput, m.mode)
	assert.Equal(t, "Tag "+first[:7], m.input.title)
	m = press(t, m, "v", "1", "enter")
	assert.Equal(t, ModeList, m.mode)
	assert.Equal(t, first, r.Git("rev-parse", "v1"))
	assert.Equal(t, "commit", r.Git("cat-file", "-t", "v1"), "lightweight")
	assert.Equal(t, "tag v1 created", m.status)
	assert.Equal(t, first, m.selectedHash())

	m = selectWhere(t, m, atHash(first))
	m = press(t, m, "x", "T", "v", "2", "enter")
	require.Equal(t, ModeInput, m.mode)
	assert.Equal(t, "Message for v2", m.input.title)
	m = press(t, m, "enter")
	assert.Equal(t, ModeInput, m.mode)
	assert.Contains(t, viewText(m), "empty message")
	m = typeText(t, m, "notes")
	m = press(t, m, "enter")
	assert.Equal(t, ModeList, m.mode)
	assert.Equal(t, "tag", r.Git("cat-file", "-t", "v2"), "annotated")
	assert.Equal(t, first, r.Git("rev-parse", "v2^{commit}"))
	assert.Equal(t, "notes", r.Git("tag", "-l", "--format=%(contents:subject)", "v2"))

	m = selectWhere(t, m, atHash(first))
	m = press(t, m, "x", "t", "v", "1", "enter")
	assert.Equal(t, ModeInput, m.mode)
	assert.Contains(t, viewText(m), "tag already exists")
	m = press(t, m, "ctrl+u", "-", "x", "enter")
	assert.Contains(t, viewText(m), "invalid tag name")
}

func TestCopyLink(t *testing.T) {
	r := testutil.NewRepo(t)
	first := r.Commit("first", map[string]string{"a": "1"})
	r.Commit("second", map[string]string{"a": "2"})
	r.Git("remote", "add", "origin", "git@github.com:o/r.git")
	m := loaded(t, r)
	fs := m.sys.(*fakeSystem)
	m = selectWhere(t, m, atHash(first))
	m = press(t, m, "x", "l")
	assert.Equal(t, ModeList, m.mode)
	require.NotEmpty(t, fs.copied)
	assert.Equal(t, "https://github.com/o/r/commit/"+first, fs.copied[len(fs.copied)-1])

	m = selectWhere(t, m, hasLabel("main"))
	m = press(t, m, "x", "l")
	assert.Equal(t, "https://github.com/o/r/commit/"+m.selectedHash(), fs.copied[len(fs.copied)-1])
}

// undoRepo: first (a.txt=1) ← second (a.txt=2) ← third (b.txt) on main.
func undoRepo(t *testing.T) (r *testutil.Repo, first, second, third string) {
	r = testutil.NewRepo(t)
	first = r.Commit("first", map[string]string{"a.txt": "1"})
	second = r.Commit("second", map[string]string{"a.txt": "2"})
	third = r.Commit("third", map[string]string{"b.txt": "1"})
	return r, first, second, third
}

func TestRevertFlow(t *testing.T) {
	r, _, second, _ := undoRepo(t)
	m := loaded(t, r)
	m = selectWhere(t, m, atHash(second))
	m = press(t, m, "x", "v")
	require.Equal(t, ModeConfirm, m.mode)
	assert.Equal(t, "Revert "+second[:7]+" on main?", m.confirm.text)
	m = press(t, m, "y")
	assert.Equal(t, `Revert "second"`, r.Git("log", "-1", "--format=%s"))
	assert.Equal(t, headOf(r), m.selectedHash())
}

func TestRevertDirtyRefused(t *testing.T) {
	r, _, second, _ := undoRepo(t)
	writeFile(t, r, "a.txt", "dirty")
	m := loaded(t, r)
	m = selectWhere(t, m, atHash(second))
	before := headOf(r)
	m = press(t, m, "x", "v")
	require.Equal(t, ModeNotice, m.mode)
	assert.Equal(t, "Can't revert", m.notice.title)
	assert.Equal(t, before, headOf(r))
}

func TestResetChooserAndMixed(t *testing.T) {
	r, first, _, _ := undoRepo(t)
	m := loaded(t, r)
	m = selectWhere(t, m, atHash(first))
	m = press(t, m, "x", "s")
	require.Equal(t, ModeMenu, m.mode)
	short := first[:7]
	assert.Equal(t, "Reset main to "+short, m.menu.title)
	assert.Equal(t, []string{"s", "m", "h"}, itemKeys(m.menu.items))
	assert.Equal(t, 0, m.menu.sel)
	assert.Equal(t, "Soft — keep changes staged", itemLabel(m.menu.items, "s"))
	assert.Equal(t, "Mixed — keep changes unstaged", itemLabel(m.menu.items, "m"))
	assert.Equal(t, "Hard — discard changes", itemLabel(m.menu.items, "h"))
	assert.Contains(t, viewText(m), "Hard — discard changes")

	m = press(t, m, "m")
	require.Equal(t, ModeConfirm, m.mode)
	assert.Equal(t, "Reset main to "+short+" (mixed)? 2 commits leave the branch.", m.confirm.text)
	m = press(t, m, "y")
	assert.Equal(t, first, headOf(r))
	assert.Equal(t, "main", r.Git("branch", "--show-current"))
	assert.Equal(t, "reset to "+short+" (mixed)", m.status)
	assert.Contains(t, r.Git("status", "--porcelain"), "a.txt", "mixed keeps the changes unstaged")

	// esc closes the chooser
	r2, f2, _, _ := undoRepo(t)
	m = selectWhere(t, loaded(t, r2), atHash(f2))
	m = press(t, m, "x", "s", "esc")
	assert.Equal(t, ModeList, m.mode)
}

func TestResetWarnsPushed(t *testing.T) {
	c, _ := cloneWithOrigin(t)
	base := headOf(c)
	c.Commit("one", map[string]string{"x": "1"})
	c.Commit("two", map[string]string{"x": "2"})
	c.Git("push", "-q")
	c.Commit("three", map[string]string{"x": "3"})
	m := loaded(t, c)
	m = selectWhere(t, m, atHash(base))
	m = press(t, m, "x", "s", "s")
	require.Equal(t, ModeConfirm, m.mode)
	assert.Equal(t, "Reset main to "+base[:7]+" (soft)? 3 commits leave the branch. 2 of them are on origin/main: push will be refused afterwards (gitree never force-pushes).", m.confirm.text)
}

func TestResetHardDirtyTwoConfirms(t *testing.T) {
	r, first, _, third := undoRepo(t)
	writeFile(t, r, "a.txt", "dirty")
	m := loaded(t, r)
	m = selectWhere(t, m, atHash(first))
	m = press(t, m, "x", "s", "h")
	require.Equal(t, ModeConfirm, m.mode)
	assert.Contains(t, m.confirm.text, "Reset main to "+first[:7]+" (hard)? 2 commits leave the branch.")
	assert.Contains(t, m.confirm.text, "a.txt")
	m = press(t, m, "y")
	require.Equal(t, ModeConfirm, m.mode)
	assert.Equal(t, "Discard these changes for good?", m.confirm.text)
	m = press(t, m, "n")
	assert.Equal(t, ModeList, m.mode)
	assert.Equal(t, third, headOf(r))
	assert.Contains(t, r.Git("status", "--porcelain"), "a.txt")

	m = selectWhere(t, m, atHash(first))
	m = press(t, m, "x", "s", "h", "y", "y")
	assert.Equal(t, first, headOf(r))
	assert.Equal(t, "", r.Git("status", "--porcelain"))
	assert.Equal(t, "reset to "+first[:7]+" (hard)", m.status)
}

func TestResetHardListsAtMostEight(t *testing.T) {
	r := testutil.NewRepo(t)
	files := map[string]string{}
	for i := 0; i < 10; i++ {
		files[fmt.Sprintf("f%d.txt", i)] = "1"
	}
	first := r.Commit("first", files)
	r.Commit("second", map[string]string{"z": "1"})
	for i := 0; i < 10; i++ {
		writeFile(t, r, fmt.Sprintf("f%d.txt", i), "dirty")
	}
	m := loaded(t, r)
	m = selectWhere(t, m, atHash(first))
	m = press(t, m, "x", "s", "h")
	require.Equal(t, ModeConfirm, m.mode)
	assert.Contains(t, m.confirm.text, "f7.txt")
	assert.NotContains(t, m.confirm.text, "f8.txt")
	assert.Contains(t, m.confirm.text, "… and 2 more")
}

func TestResetBranchChanged(t *testing.T) {
	r, first, _, _ := undoRepo(t)
	r.Branch("other")
	m := loaded(t, r)
	m = selectWhere(t, m, atHash(first))
	m = press(t, m, "x", "s", "m")
	require.Equal(t, ModeConfirm, m.mode)
	r.Checkout("other")
	before := headOf(r)
	m = press(t, m, "y")
	assert.Contains(t, m.status, "current branch is other, not main")
	assert.Equal(t, before, headOf(r))
	assert.Equal(t, before, r.Git("rev-parse", "main"))
}

func TestResetHardRefusesNewChanges(t *testing.T) {
	r, first, _, third := undoRepo(t)
	m := loaded(t, r)
	m = selectWhere(t, m, atHash(first))
	m = press(t, m, "x", "s", "h")
	require.Equal(t, ModeConfirm, m.mode)
	require.NotContains(t, m.confirm.text, "a.txt", "clean tree: nothing listed")
	writeFile(t, r, "a.txt", "dirty")
	m = press(t, m, "y")
	assert.Equal(t, third, headOf(r))
	assert.Contains(t, r.Git("status", "--porcelain"), "a.txt")
	assert.Contains(t, m.status, "nothing was done")
}

func TestResetRefusesMovedHead(t *testing.T) {
	r, first, _, _ := undoRepo(t)
	m := loaded(t, r)
	m = selectWhere(t, m, atHash(first))
	m = press(t, m, "x", "s", "m")
	require.Equal(t, ModeConfirm, m.mode)
	moved := r.Commit("fourth", map[string]string{"c.txt": "1"})
	m = press(t, m, "y")
	assert.Equal(t, moved, headOf(r))
	assert.Contains(t, m.status, "the branch changed since you confirmed: nothing was done")
}

func TestRevertMergeFromHeadRow(t *testing.T) {
	r := testutil.NewRepo(t)
	r.Commit("base", map[string]string{"a": "1"})
	r.Git("checkout", "-q", "-b", "feature")
	r.Commit("feature work", map[string]string{"feature.txt": "1"})
	r.Checkout("main")
	r.Commit("main work", map[string]string{"m.txt": "1"})
	merge := r.Merge("feature", "Merge feature")
	m := loaded(t, r)
	m = selectWhere(t, m, atHash(merge))
	m = press(t, m, "x")
	require.Equal(t, ModeMenu, m.mode)
	keys := itemKeys(m.menu.items)
	assert.Contains(t, keys, "v")
	assert.NotContains(t, keys, "s", "no reset to HEAD itself")
	assert.Equal(t, "Revert merge (keep first parent)", itemLabel(m.menu.items, "v"))
	m = press(t, m, "v")
	require.Equal(t, ModeConfirm, m.mode)
	assert.Equal(t, "Revert "+merge[:7]+" on main?", m.confirm.text)
	m = press(t, m, "y")
	assert.Equal(t, `Revert "Merge feature"`, r.Git("log", "-1", "--format=%s"))
	assert.NoFileExists(t, filepath.Join(r.Dir, "feature.txt"))
	assert.FileExists(t, filepath.Join(r.Dir, "m.txt"))
}

// overwriteRepo has x at withX, deleted at HEAD.
func overwriteRepo(t *testing.T) (r *testutil.Repo, withX string) {
	r = testutil.NewRepo(t)
	r.Commit("base", map[string]string{"a.txt": "1"})
	withX = r.Commit("add x", map[string]string{"x": "old"})
	r.Git("rm", "-q", "x")
	r.Git("commit", "-q", "-m", "drop x")
	return r, withX
}

func TestResetHardListsOverwrittenUntracked(t *testing.T) {
	r, withX := overwriteRepo(t)
	writeFile(t, r, "x", "new")
	m := loaded(t, r)
	m = selectWhere(t, m, atHash(withX))
	m = press(t, m, "x", "s", "h")
	require.Equal(t, ModeConfirm, m.mode)
	assert.Contains(t, m.confirm.text, "\n  x")
	m = press(t, m, "y")
	require.Equal(t, ModeConfirm, m.mode)
	assert.Equal(t, "Discard these changes for good?", m.confirm.text)
	m = press(t, m, "y")
	assert.Equal(t, withX, headOf(r))
	assert.Equal(t, "reset to "+withX[:7]+" (hard)", m.status)
}

func TestResetHardRefusesNewUntrackedOverwrite(t *testing.T) {
	r, withX := overwriteRepo(t)
	head := headOf(r)
	m := loaded(t, r)
	m = selectWhere(t, m, atHash(withX))
	m = press(t, m, "x", "s", "h")
	require.Equal(t, ModeConfirm, m.mode)
	require.NotContains(t, m.confirm.text, "\n  x", "x does not exist yet")
	writeFile(t, r, "x", "new")
	m = press(t, m, "y")
	assert.Equal(t, head, headOf(r))
	assert.Contains(t, m.status, "files changed since you confirmed: nothing was done")
	b, err := os.ReadFile(filepath.Join(r.Dir, "x"))
	require.NoError(t, err)
	assert.Equal(t, "new", string(b))
}

func TestResetRechecksInHistory(t *testing.T) {
	r, first, _, _ := undoRepo(t)
	m := loaded(t, r)
	m = selectWhere(t, m, atHash(first))
	m = press(t, m, "x", "s")
	require.Equal(t, ModeMenu, m.mode)
	// main is rewritten so the selected commit leaves its history
	r.Git("checkout", "-q", "--orphan", "fresh")
	r.Git("commit", "-q", "-m", "orphan")
	r.Git("branch", "-f", "main", "fresh")
	r.Checkout("main")
	head := headOf(r)
	m = press(t, m, "m")
	assert.NotEqual(t, ModeConfirm, m.mode)
	assert.Contains(t, m.status, "no longer in main")
	assert.Equal(t, head, headOf(r))
}
