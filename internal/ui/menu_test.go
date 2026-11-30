package ui

import (
	"fmt"
	tea "github.com/charmbracelet/bubbletea"
	"testing"

	"github.com/Stratovarius93/gitree/internal/git"
	"github.com/Stratovarius93/gitree/internal/github"
	"github.com/Stratovarius93/gitree/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func itemKeys(items []MenuItem) []string {
	var ks []string
	for _, it := range items {
		if !it.Separator {
			ks = append(ks, it.Key)
		}
	}
	return ks
}

func itemLabel(items []MenuItem, k string) string {
	for _, it := range items {
		if it.Key == k && !it.Separator {
			return it.Label
		}
	}
	return ""
}

func TestBranchMenuItems(t *testing.T) {
	pr := &github.PR{Number: 142, URL: "https://github.com/o/r/pull/142"}
	l := Label{Name: "feature/login", Kind: LabelBranch, Local: true, PR: pr}
	ctx := MenuCtx{Current: "develop"}
	items := BranchMenu(l, ctx)
	assert.Equal(t, []string{"U", "c", "m", "b", "t", "T", "r", "d", "y", "h", "u", "o"}, itemKeys(items))
	assert.Equal(t, "Merge into develop", itemLabel(items, "m"))
	assert.Equal(t, "Copy PR URL #142", itemLabel(items, "u"))
	assert.Equal(t, "Open PR #142 in browser", itemLabel(items, "o"))
	assert.Equal(t, ActMerge, items[3].Action)
	assert.False(t, items[0].Separator, "no leading separator")
	assert.False(t, items[len(items)-1].Separator, "no trailing separator")
	for i := 1; i < len(items); i++ {
		assert.False(t, items[i].Separator && items[i-1].Separator, "no doubled separator")
	}

	web := &git.WebRemote{Host: git.HostGitHub, Base: "https://github.com/o/r"}
	assert.Equal(t, []string{"U", "c", "m", "b", "t", "T", "r", "d", "y", "h", "l", "u", "o"},
		itemKeys(BranchMenu(l, MenuCtx{Current: "develop", Web: web})))
	assert.Equal(t, "Copy link to commit", itemLabel(BranchMenu(l, MenuCtx{Current: "develop", Web: web}), "l"))

	l.PR = nil
	assert.Equal(t, []string{"U", "c", "m", "b", "t", "T", "r", "d", "y", "h"}, itemKeys(BranchMenu(l, ctx)))

	cur := Label{Name: "develop", Kind: LabelBranch, Local: true, IsHead: true, Remote: true}
	assert.Equal(t, []string{"p", "P", "U", "c", "b", "t", "T", "r", "d", "y", "h"}, itemKeys(BranchMenu(cur, ctx)))
	full := MenuCtx{Current: "develop", Web: web, CanPR: true, RemoteDel: "origin/develop"}
	fi := BranchMenu(cur, full)
	assert.Equal(t, []string{"p", "P", "U", "c", "b", "t", "T", "R", "r", "d", "D", "y", "h", "l"}, itemKeys(fi))
	assert.Equal(t, "Pull (fast-forward)", itemLabel(fi, "p"))
	assert.Equal(t, "Push", itemLabel(fi, "P"))
	assert.Equal(t, "Push and open PR", itemLabel(fi, "R"))
	assert.Equal(t, "Delete…", itemLabel(fi, "d"))
	assert.Equal(t, "Delete remote origin/develop", itemLabel(fi, "D"))
	var seps int
	for _, it := range fi {
		if it.Separator {
			seps++
		}
	}
	assert.Equal(t, 4, seps, "[p P U] · [c b t T] · [R] · [r d D] · [y h l]")
	assert.Equal(t, []string{"U", "c", "m", "b", "t", "T", "r", "d", "D", "y", "h"},
		itemKeys(BranchMenu(l, MenuCtx{Current: "develop", CanPR: true, RemoteDel: "origin/feature/login"})), "no p/P/R off the current branch")
	// detached HEAD: nothing to merge into
	assert.Equal(t, []string{"U", "c", "b", "t", "T", "r", "d", "y", "h"}, itemKeys(BranchMenu(l, MenuCtx{})))
	// a remote-only branch: no local-branch items, and no empty first group
	rem := Label{Name: "origin/x", Kind: LabelRemote, Remote: true}
	ri := BranchMenu(rem, ctx)
	assert.Equal(t, []string{"c", "m", "b", "t", "T", "y", "h"}, itemKeys(ri))
	assert.Equal(t, []string{"c", "m", "b", "t", "T", "d", "y", "h"}, itemKeys(BranchMenu(rem, MenuCtx{Current: "develop", RemoteDel: "origin/x"})))
	assert.False(t, ri[0].Separator)
	for i := 1; i < len(ri); i++ {
		assert.False(t, ri[i].Separator && ri[i-1].Separator, "no doubled separator")
	}
}

func TestCommitMenuItems(t *testing.T) {
	c := git.Commit{Hash: "9b3bf3b0000000000000000000000000000000", Subject: "login form"}
	ctx := MenuCtx{Current: "develop"}
	items := CommitMenu(c, ctx)
	assert.Equal(t, []string{"c", "p", "b", "t", "T", "y", "Y", "M"}, itemKeys(items))
	assert.Equal(t, "Check out (detached)", itemLabel(items, "c"))
	assert.Equal(t, "Cherry-pick onto develop", itemLabel(items, "p"))
	assert.Equal(t, "Create tag here", itemLabel(items, "t"))
	assert.Equal(t, "Create annotated tag here", itemLabel(items, "T"))
	assert.Equal(t, []string{"c", "b", "t", "T", "y", "Y", "M"}, itemKeys(CommitMenu(c, MenuCtx{})))
	merge := git.Commit{Hash: c.Hash, Parents: []string{"a1", "b2"}, Subject: "Merge x"}
	assert.Equal(t, []string{"c", "b", "t", "T", "y", "Y", "M"}, itemKeys(CommitMenu(merge, ctx)), "no cherry-pick for merges")
	web := &git.WebRemote{Host: git.HostGitHub, Base: "https://github.com/o/r"}
	assert.Equal(t, []string{"c", "p", "b", "t", "T", "y", "Y", "M", "l"}, itemKeys(CommitMenu(c, MenuCtx{Current: "develop", Web: web})))
}

// selectWhere moves the cursor to the first row satisfying pred.
func selectWhere(t *testing.T, m Model, pred func(Row) bool) Model {
	t.Helper()
	for i, r := range m.rows {
		if pred(r) {
			nm, cmd := m.moveTo(i)
			return settle(t, nm.(Model), cmd)
		}
	}
	t.Fatal("no matching row")
	return m
}

func hasLabel(name string) func(Row) bool {
	return func(r Row) bool {
		for _, l := range r.Labels {
			if l.Name == name {
				return true
			}
		}
		return false
	}
}

func atHash(h string) func(Row) bool {
	return func(r Row) bool { return r.Commit != nil && r.Commit.Hash == h }
}

func TestMenuAskWhichBranch(t *testing.T) {
	r := testutil.NewRepo(t)
	r.Commit("base", map[string]string{"a": "1"})
	r.Branch("alpha")
	r.Branch("beta")
	r.Commit("main moves", map[string]string{"a": "2"})
	m := loaded(t, r)
	m = selectWhere(t, m, hasLabel("alpha"))

	m = press(t, m, "x")
	require.Equal(t, ModeMenu, m.mode)
	require.Len(t, m.menu.choices, 2)
	v := viewText(m)
	assert.Contains(t, v, "alpha")
	assert.Contains(t, v, "beta")

	second := m.menu.choices[1].Name
	assert.ElementsMatch(t, []string{"alpha", "beta"}, []string{m.menu.choices[0].Name, second})
	m = press(t, m, "2")
	assert.Equal(t, ModeMenu, m.mode)
	assert.Nil(t, m.menu.choices)
	assert.Equal(t, second, m.menu.label.Name)
	assert.Equal(t, []string{"U", "c", "m", "b", "t", "T", "v", "s", "r", "d", "y", "h"}, itemKeys(m.menu.items))

	m = press(t, m, "esc")
	assert.Equal(t, ModeList, m.mode)
}

func TestMenuHighlightStartsOnCheckout(t *testing.T) {
	r, _ := mergeRepo(t)
	m := sized(loaded(t, r), 80, 8) // menu taller than the window: scrolls
	m = selectWhere(t, m, hasLabel("feature/login"))
	m = press(t, m, "x")
	require.Equal(t, ModeMenu, m.mode)
	require.Equal(t, "U", m.menu.items[0].Key)
	assert.Equal(t, ActCheckout, m.menu.items[m.menu.sel].Action)
	assert.Contains(t, viewText(m), "Check out")
	m = press(t, m, "k")
	assert.Equal(t, ActSetUpstream, m.menu.items[m.menu.sel].Action, "items above stay reachable")
	assert.Contains(t, viewText(m), "Set upstream")
}

func TestMenuOnCommitAndWIP(t *testing.T) {
	r := testutil.NewRepo(t)
	first := r.Commit("first", map[string]string{"a": "1"})
	r.Commit("second", map[string]string{"a": "2"})
	writeFile(t, r, "a", "dirty")
	m := loaded(t, r)
	require.Equal(t, RowWIP, m.rows[0].Kind)
	m = press(t, m, "x")
	assert.Equal(t, ModeList, m.mode, "no menu on the WIP row")

	m = selectWhere(t, m, atHash(first))
	m = press(t, m, "x")
	require.Equal(t, ModeMenu, m.mode)
	assert.Nil(t, m.menu.label)
	assert.Equal(t, []string{"c", "p", "b", "t", "T", "v", "s", "y", "Y", "M"}, itemKeys(m.menu.items))
	assert.Contains(t, viewText(m), "Cherry-pick onto main")
}

func TestMenuScrollsToSelection(t *testing.T) {
	r := testutil.NewRepo(t)
	r.Commit("base", nil)
	m := sized(loaded(t, r), 80, 12)
	for i := 0; i < 40; i++ {
		m.menu.items = append(m.menu.items, MenuItem{Key: "z", Label: fmt.Sprintf("item-%02d", i), Action: ActCopyHash})
	}
	m.menu.title = "t"
	m.mode = ModeMenu
	assert.Contains(t, viewText(m), "item-00")
	for i := 0; i < 30; i++ {
		m = press(t, m, "j")
	}
	v := viewText(m)
	assert.Contains(t, v, "item-30")
	assert.NotContains(t, v, "item-00")
	assert.Contains(t, v, "esc close")
}

func TestInputPrefillAndError(t *testing.T) {
	r := testutil.NewRepo(t)
	r.Commit("base", nil)
	m := sized(loaded(t, r), 80, 20)
	var got string
	nm, _ := m.openInput("T", "x: ", "abc", " h ", func(m Model, v string) (Model, tea.Cmd, string) {
		got = v
		return m, nil, "bad"
	})
	m = press(t, nm.(Model), "d", "enter")
	assert.Equal(t, "abcd", got)
	assert.Equal(t, ModeInput, m.mode)
	assert.Contains(t, viewText(m), "bad")
}

func TestMenuPullPushOnCurrent(t *testing.T) {
	c, _ := cloneWithOrigin(t)
	c.Commit("one", map[string]string{"x": "1"})
	m := loaded(t, c)
	m = selectWhere(t, m, hasLabel("main"))

	m = press(t, m, "x")
	require.Equal(t, ModeMenu, m.mode)
	keys := itemKeys(m.menu.items)
	require.GreaterOrEqual(t, len(keys), 3)
	assert.Equal(t, []string{"p", "P", "U"}, keys[:3])
	assert.Equal(t, ActCheckout, m.menu.items[m.menu.sel].Action, "x enter still checks out")

	m = press(t, m, "P")
	require.Equal(t, ModeConfirm, m.mode)
	fromMenu := m.confirm.text
	m = press(t, m, "n", "P")
	require.Equal(t, ModeConfirm, m.mode)
	assert.Equal(t, m.confirm.text, fromMenu)
	assert.Equal(t, "Push 1 commit to origin/main?", fromMenu)

	m = press(t, m, "n", "x", "p")
	require.Equal(t, ModeConfirm, m.mode)
	assert.Equal(t, "Pull", m.confirm.title)

	other := Label{Name: "other", Kind: LabelBranch, Local: true}
	ok := itemKeys(BranchMenu(other, MenuCtx{Current: "main"}))
	assert.NotContains(t, ok, "p")
	assert.NotContains(t, ok, "P")
}

func TestRemoteOnlyLabelDeleteKey(t *testing.T) {
	bare, seed := testutil.NewOrigin(t)
	seed.Git("checkout", "-q", "-b", "f")
	seed.Commit("feat", map[string]string{"f": "1"})
	seed.Git("push", "-q", "origin", "f")
	c := testutil.Clone(t, bare)
	m := press(t, loaded(t, c), "a") // all branches: origin/f is not on main's history
	m = selectWhere(t, m, hasLabel("origin/f"))

	m = press(t, m, "x")
	require.Equal(t, ModeMenu, m.mode)
	keys := itemKeys(m.menu.items)
	assert.Contains(t, keys, "d")
	for _, k := range []string{"r", "U", "D", "p", "P", "R"} {
		assert.NotContains(t, keys, k)
	}
	assert.Equal(t, "Delete remote origin/f", itemLabel(m.menu.items, "d"))
	m = press(t, m, "d")
	require.Equal(t, ModeConfirm, m.mode)
	assert.Equal(t, "Delete remote branch", m.confirm.title)
	assert.Equal(t, "Delete origin/f on the remote? Anyone else using it loses it.", m.confirm.text)

	// without a resolvable remote side there is nothing to delete
	rem := Label{Name: "origin/x", Kind: LabelRemote, Remote: true}
	assert.NotContains(t, itemKeys(BranchMenu(rem, MenuCtx{Current: "main"})), "d")
}

func TestMenuRevertResetItems(t *testing.T) {
	c := git.Commit{Hash: "9b3bf3b0000000000000000000000000000000", Subject: "login form"}
	l := Label{Name: "feature/login", Kind: LabelBranch, Local: true}
	in := MenuCtx{Current: "main", InHistory: true}
	assert.Equal(t, []string{"c", "p", "b", "t", "T", "v", "s", "y", "Y", "M"}, itemKeys(CommitMenu(c, in)))
	assert.Equal(t, []string{"U", "c", "m", "b", "t", "T", "v", "s", "r", "d", "y", "h"}, itemKeys(BranchMenu(l, in)))
	assert.Equal(t, "Revert", itemLabel(CommitMenu(c, in), "v"))
	assert.Equal(t, "Reset main to here", itemLabel(CommitMenu(c, in), "s"))

	head := MenuCtx{Current: "main", InHistory: true, IsHead: true}
	assert.Equal(t, []string{"c", "p", "b", "t", "T", "v", "y", "Y", "M"}, itemKeys(CommitMenu(c, head)), "no reset to HEAD itself")
	assert.Contains(t, itemKeys(BranchMenu(l, head)), "v")
	assert.NotContains(t, itemKeys(BranchMenu(l, head)), "s")

	for _, ctx := range []MenuCtx{{Current: "main"}, {InHistory: true}, {InHistory: true, IsHead: true}} {
		for _, ks := range [][]string{itemKeys(CommitMenu(c, ctx)), itemKeys(BranchMenu(l, ctx))} {
			assert.NotContains(t, ks, "v")
			assert.NotContains(t, ks, "s")
		}
	}

	merge := git.Commit{Hash: c.Hash, Parents: []string{"a1", "b2"}, Subject: "Merge x"}
	assert.Equal(t, "Revert merge (keep first parent)", itemLabel(CommitMenu(merge, in), "v"))
}
