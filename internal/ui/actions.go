package ui

import (
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	"github.com/Stratovarius93/gitree/internal/git"
	tea "github.com/charmbracelet/bubbletea"
)

// Status texts of the actions.
const (
	statusDirty      = "you have uncommitted changes: commit them or use lazygit (L)"
	statusInProgress = "operation in progress: finish it in lazygit (L)"
	statusNoLazygit  = "lazygit is not installed"
	statusCopied     = "copied"
	statusBusy       = "action in progress…"
)

type (
	// actionDoneMsg is the result of a repo-changing action. On success the
	// model reloads and selects selectHash; created names a branch just
	// created, whose checkout is offered next.
	actionDoneMsg struct {
		err        error
		selectHash string
		op         string // "merge", "cherry-pick", …: names a conflict
		created    string
		plan       *checkoutPlan // the checkout that ran (offered again with a stash)
		done       string        // flashed on success
		warn       string        // shown (and kept) in the status bar on success
		ref        string        // the branch acted on (offered a force delete when not merged)
	}
	// lazygitDoneMsg is sent when lazygit exits and the TUI is back.
	lazygitDoneMsg struct{ err error }
)

// lazygitCmd is lazygit opened on the repo at root.
func lazygitCmd(root string) *exec.Cmd {
	return exec.Command("lazygit", "-p", root)
}

// act runs do in the background and marks the model busy until its
// actionDoneMsg arrives. On success the result to select is at, or the new
// HEAD when at is "".
func (m *Model) act(op, created, at string, do func(*git.Repo) error) tea.Cmd {
	m.acting = true
	m.actSeq++
	repo := m.repo
	return func() tea.Msg {
		if err := do(repo); err != nil {
			return actionDoneMsg{err: err, op: op}
		}
		sel := at
		if sel == "" {
			sel, _ = repo.HeadHash()
		}
		return actionDoneMsg{selectHash: sel, op: op, created: created}
	}
}

// actRef is act for a change to the ref named ref: done is flashed on
// success, and the result (or the failure) keeps ref and at.
func (m *Model) actRef(op, ref, done, at string, do func(*git.Repo) error) tea.Cmd {
	run := m.act(op, "", at, do)
	return func() tea.Msg {
		msg := run().(actionDoneMsg)
		msg.ref = ref
		if msg.err == nil {
			msg.done = done
		} else {
			msg.selectHash = at
		}
		return msg
	}
}

// confirmAct is a confirmation answer that starts an action.
func confirmAct(op, at string, do func(*git.Repo) error) func(Model) (Model, tea.Cmd) {
	return func(m Model) (Model, tea.Cmd) {
		cmd := m.act(op, "", at, do)
		return m, cmd
	}
}

// onBranch guards do: the branch shown in the confirmation must still be the
// current one when the action runs.
func onBranch(expected string, do func(*git.Repo) error) func(*git.Repo) error {
	return func(r *git.Repo) error {
		cur, err := r.CurrentBranchRaw()
		if err != nil {
			return err
		}
		if git.SanitizeLine(cur) != cur {
			return git.ErrControlName
		}
		if cur != expected {
			if cur == "" {
				cur = "detached HEAD"
			}
			return fmt.Errorf("current branch is %s, not %s: nothing was done", cur, expected)
		}
		return do(r)
	}
}

// onActionDone applies an action's result. A follow-up question (checkout
// the new branch, open lazygit) is only asked when the list is showing, so a
// key meant for another view can never answer it; otherwise it becomes a
// status hint.
func (m Model) onActionDone(msg actionDoneMsg) (tea.Model, tea.Cmd) {
	m.acting = false
	asking := m.mode == ModeList
	var ae *git.ActionError
	var sce *git.StashConflictError
	var ske *git.StashKeptError
	switch {
	case msg.err == nil:
		m.clearStatus("action")
		m.cancelJump() // the action's result wins over a jump in progress
		m.pendingSelect = msg.selectHash
		cmd := m.reloadAll()
		if name := msg.created; name != "" {
			if !asking {
				return m, tea.Batch(cmd, m.flash("action", "branch "+name+" created"))
			}
			plan := checkoutPlan{target: git.CheckoutTarget{Kind: git.CheckoutLocal, Name: name}, name: name}
			m.confirm = confirmState{title: "Branch created", text: "Check out " + name + "?",
				yes: func(m Model) (Model, tea.Cmd) { return m, m.actCheckout(plan, false) }}
			m.mode = ModeConfirm
		}
		if msg.warn != "" {
			m.setStatus("action", msg.warn)
			return m, cmd
		}
		if msg.done != "" {
			return m, tea.Batch(cmd, m.flash("action", msg.done))
		}
		return m, cmd
	case errors.As(msg.err, &sce):
		m.markStashSeen(sce.Hash)
		m.cancelJump()
		m.setStatus("action", sce.Error())
		if asking {
			m.confirm = confirmState{title: "Changes not restored",
				text: "Checked out " + sce.Target + ", but your changes conflicted when restored. They are safe in the stash — resolve in lazygit (L)?",
				yes:  Model.openLazygit}
			m.mode = ModeConfirm
		}
		return m, m.reloadAll()
	case errors.As(msg.err, &ske):
		m.markStashSeen(ske.Hash)
		m.setStatus("action", ske.Error())
		if asking {
			m.confirm = confirmState{title: "Changes not restored",
				text: "Your changes could not be restored. They are safe in the stash — restore them in lazygit (L)?",
				yes:  Model.openLazygit}
			m.mode = ModeConfirm
		}
		return m, m.reloadAll()
	case errors.Is(msg.err, git.ErrNotMerged) && msg.ref != "":
		name, at := msg.ref, msg.selectHash
		if !asking {
			m.setStatus("action", name+" is not fully merged: nothing was deleted")
			return m, nil
		}
		m.confirm = confirmState{title: "Not merged",
			text: name + " is not fully merged. Delete it anyway? Its commits may become unreachable.",
			yes: func(m Model) (Model, tea.Cmd) {
				return m, m.actRef("delete", name, "deleted "+name, at, func(r *git.Repo) error { return r.DeleteBranch(name, true) })
			}}
		m.mode = ModeConfirm
		return m, nil
	case refusable(msg.err):
		// Nothing changed: say why in a dialog, with what the user can do.
		return m.refuseOrStatusWith(msg.op, msg.err, msg.plan), nil
	case errors.As(msg.err, &ae) && (ae.Conflict || ae.InProgress):
		// The repo is left as git left it (never aborted): offer lazygit.
		title, text := "Conflict", "Conflict in "+msg.op+". Open lazygit to resolve it?"
		hint := "conflict in " + msg.op + ": resolve it in lazygit (L)"
		if !ae.Conflict {
			title, text = "Operation in progress", msg.op+" is unfinished. Open lazygit to finish it?"
			hint = msg.op + " is unfinished: finish it in lazygit (L)"
		}
		if !asking {
			m.setStatus("action", hint+" · "+ae.Error())
			return m, m.reloadAll()
		}
		m.setStatus("action", "error: "+ae.Error())
		m.confirm = confirmState{title: title, text: text, yes: Model.openLazygit}
		m.mode = ModeConfirm
		return m, m.reloadAll()
	default:
		m.setStatus("action", "error: "+msg.err.Error())
	}
	return m, nil
}

// openLazygit suspends the TUI and runs lazygit on the repo; the repo is
// reloaded when it exits.
func (m Model) openLazygit() (Model, tea.Cmd) {
	if m.acting {
		return m, m.flash("action", statusBusy)
	}
	if _, err := m.sys.LookPath("lazygit"); err != nil {
		return m, m.flash("action", statusNoLazygit)
	}
	m.external = true
	return m, m.execProcess(lazygitCmd(m.repo.Root()), func(err error) tea.Msg { return lazygitDoneMsg{err: err} })
}

func (m Model) onLazygitDone(msg lazygitDoneMsg) (tea.Model, tea.Cmd) {
	m.external = false
	m.clearStatus("action") // a conflict message is stale now
	if msg.err != nil {
		m.setStatus("lazygit", "error: lazygit: "+msg.err.Error())
	} else {
		m.clearStatus("lazygit")
	}
	return m, m.reloadAll()
}

func (m Model) copyText(s string) (tea.Model, tea.Cmd) {
	if err := m.sys.Copy(s); err != nil {
		m.setStatus("action", "error: copy: "+err.Error())
		return m, nil
	}
	return m, m.flash("action", statusCopied)
}

func (m Model) openURL(url string) (tea.Model, tea.Cmd) {
	if err := m.sys.OpenURL(url); err != nil {
		m.setStatus("action", "error: open: "+err.Error())
	}
	return m, nil
}

// copySelected is the direct `y`: the branch name when the row has a branch,
// otherwise the full hash.
func (m Model) copySelected() (tea.Model, tea.Cmd) {
	r := m.Selected()
	if r == nil || r.Commit == nil {
		return m, nil
	}
	if bs := branchLabels(r.Labels); len(bs) > 0 {
		return m.copyText(bs[0].Name)
	}
	return m.copyText(r.Commit.Hash)
}

// openSelectedPR is the direct `o`: the PR of the row's first branch that has one.
func (m Model) openSelectedPR() (tea.Model, tea.Cmd) {
	if r := m.Selected(); r != nil {
		for _, l := range branchLabels(r.Labels) {
			if l.PR != nil && l.PR.URL != "" {
				return m.openURL(l.PR.URL)
			}
		}
	}
	return m, m.flash("action", "no PR")
}

// runMenuItem performs a menu choice; repo changes are confirmed first.
func (m Model) runMenuItem(it MenuItem) (tea.Model, tea.Cmd) {
	c, l, cur := m.menu.commit, m.menu.label, m.branch
	short := shortHash(c.Hash)
	switch it.Action {
	case ActCheckout:
		return m.askCheckout(c, l)
	case ActMerge:
		name := l.Name
		if err := m.precheck(); err != nil {
			return m.refuse("merge", err), nil
		}
		return m.askConfirm("Confirm", "Merge "+name+" → "+cur+"?",
			confirmAct("merge", "", onBranch(cur, func(r *git.Repo) error { return r.Merge(name) })))
	case ActCherryPick:
		if err := m.precheck(); err != nil {
			return m.refuse("cherry-pick", err), nil
		}
		return m.askConfirm("Confirm", "Cherry-pick "+short+" → "+cur+"?",
			confirmAct("cherry-pick", "", onBranch(cur, func(r *git.Repo) error { return r.CherryPick(c.Hash) })))
	case ActCreateBranch:
		return m.openCreateBranch(c.Hash)
	case ActCopyBranch:
		return m.copyText(l.Name)
	case ActCopyHash:
		return m.copyText(c.Hash)
	case ActCopyShortHash:
		return m.copyText(short)
	case ActCopyMessage:
		msg, err := m.repo.Message(c.Hash)
		if err != nil {
			m.setStatus("action", "error: "+err.Error())
			return m, nil
		}
		return m.copyText(msg)
	case ActCopyPRURL:
		return m.copyText(l.PR.URL)
	case ActOpenPR:
		return m.openURL(l.PR.URL)
	case ActCopyLink:
		return m.copyText(m.menu.ctx.Web.CommitURL(c.Hash))
	case ActRename:
		return m.openRename(l.Name, c.Hash)
	case ActDelete:
		if m.menu.ctx.RemoteDel != "" {
			m.menu.title = "Delete " + l.Name
			m.menu.items = deleteItems(*l, m.menu.ctx)
			m.menu.sel, m.menu.off = 0, 0
			m.mode = ModeMenu
			return m, nil
		}
		return m.askDeleteLocal(l.Name, c.Hash)
	case ActDeleteLocal:
		return m.askDeleteLocal(l.Name, c.Hash)
	case ActSetUpstream:
		return m.openSetUpstream(l.Name, c.Hash)
	case ActPull:
		return m.askPull()
	case ActPush:
		return m.askPush()
	case ActPushPR:
		return m.askPushPR()
	case ActDeleteRemote:
		return m.askDeleteRemote(*l)
	case ActDeleteBoth:
		return m.askDeleteBoth(*l, c.Hash)
	case ActTag, ActTagAnnotated:
		return m.openTag(c.Hash, it.Action == ActTagAnnotated)
	case ActRevert:
		if err := m.precheck(); err != nil {
			return m.refuse("revert", err), nil
		}
		hash, merge := c.Hash, len(c.Parents) > 1
		return m.askConfirm("Confirm", "Revert "+short+" on "+cur+"?",
			confirmAct("revert", "", onBranch(cur, func(r *git.Repo) error { return r.Revert(hash, merge) })))
	case ActReset:
		if busy, err := m.repo.InProgress(); err == nil && busy {
			return m.refuse("reset", git.ErrInProgress), nil
		}
		m.menu.title = "Reset " + cur + " to " + short
		m.menu.items = resetItems()
		m.menu.sel, m.menu.off = 0, 0
		m.mode = ModeMenu
		return m, nil
	case ActResetSoft:
		return m.askReset(git.ResetSoft, c.Hash)
	case ActResetMixed:
		return m.askReset(git.ResetMixed, c.Hash)
	case ActResetHard:
		return m.askReset(git.ResetHard, c.Hash)
	}
	return m, nil
}

// Refusals of a reset whose confirmed facts no longer hold.
var (
	errResetMoved      = errors.New("the branch changed since you confirmed: nothing was done")
	errResetNewChanges = errors.New("files changed since you confirmed: nothing was done")
)

// maxLostFiles is how many files a hard reset's question lists.
const maxLostFiles = 8

// askReset asks before resetting the current branch to hash: how many
// commits leave the branch, which of them are already pushed and, for hard,
// which files lose their changes or get overwritten (then a second question).
func (m Model) askReset(mode git.ResetMode, hash string) (tea.Model, tea.Cmd) {
	cur, short := m.branch, shortHash(hash)
	if in, err := m.repo.InHistory(hash); err != nil || !in {
		msg := short + " is no longer in " + cur + ": nothing was done"
		if err != nil {
			msg = "error: " + err.Error()
		}
		m.setStatus("action", msg)
		return m, nil
	}
	imp, err := m.repo.ResetImpact(hash)
	if err != nil {
		m.setStatus("action", "error: "+err.Error())
		return m, nil
	}
	text := "Reset " + cur + " to " + short + " (" + string(mode) + ")? " + plural(imp.Leaving, "commit") + leaveVerb(imp.Leaving) + " the branch."
	if imp.OnUpstream > 0 && imp.Upstream != "" {
		text += " " + strconv.Itoa(imp.OnUpstream) + " of them are on " + imp.Upstream +
			": push will be refused afterwards (gitree never force-pushes)."
	}
	head, err := m.repo.HeadHash()
	if err != nil {
		m.setStatus("action", "error: "+err.Error())
		return m, nil
	}
	lost := make(map[string]bool, len(imp.Lost))
	for _, f := range imp.Lost {
		lost[f] = true
	}
	// What was confirmed must still hold when the reset runs: the same HEAD
	// and, for hard, nothing to discard or overwrite beyond the files listed.
	reset := func(r *git.Repo) error {
		now, err := r.HeadHash()
		if err != nil {
			return err
		}
		if now != head {
			return errResetMoved
		}
		if mode == git.ResetHard {
			again, err := r.ResetImpact(hash)
			if err != nil {
				return err
			}
			for _, f := range again.Lost {
				if !lost[f] {
					return errResetNewChanges
				}
			}
		}
		return r.Reset(mode, hash)
	}
	run := func(m Model) (Model, tea.Cmd) {
		return m, m.actRef("reset", cur, "reset to "+short+" ("+string(mode)+")", "", onBranch(cur, reset))
	}
	if mode != git.ResetHard || len(imp.Lost) == 0 {
		return m.askConfirm("Confirm", text, run)
	}
	text += "\n\nUncommitted changes to these files (or untracked files the reset overwrites) are lost:"
	for i, f := range imp.Lost {
		if i == maxLostFiles {
			text += "\n  … and " + strconv.Itoa(len(imp.Lost)-maxLostFiles) + " more"
			break
		}
		text += "\n  " + git.SanitizeLine(f)
	}
	return m.askConfirm("Confirm", text, func(m Model) (Model, tea.Cmd) {
		nm, cmd := m.askConfirm("Discard changes", "Discard these changes for good?", run)
		return nm.(Model), cmd
	})
}

// openRename asks for the new name of the local branch name (at hash).
func (m Model) openRename(name, hash string) (tea.Model, tea.Cmd) {
	return m.openInput("Rename "+name, "name: ", name, " enter rename · esc cancel ",
		func(m Model, value string) (Model, tea.Cmd, string) {
			to := strings.TrimSpace(value)
			if to == name {
				return m, nil, ""
			}
			if !m.repo.ValidBranchName(to) {
				return m, nil, "invalid branch name"
			}
			if m.repo.BranchExists(to) {
				return m, nil, "branch already exists"
			}
			cmd := m.actRef("rename", to, "renamed to "+to, hash, func(r *git.Repo) error { return r.RenameBranch(name, to) })
			return m, cmd, ""
		})
}

// openSetUpstream asks for the remote branch the local branch name tracks.
func (m Model) openSetUpstream(name, hash string) (tea.Model, tea.Cmd) {
	return m.openInput("Set upstream of "+name, "upstream: ", "origin/"+name, " enter set · esc cancel ",
		func(m Model, value string) (Model, tea.Cmd, string) {
			up := strings.TrimSpace(value)
			cmd := m.actRef("set upstream", name, "upstream set to "+up, hash, func(r *git.Repo) error { return r.SetUpstream(name, up) })
			return m, cmd, ""
		})
}

// openTag asks for the name of a tag at hash and, when annotated, its message.
func (m Model) openTag(hash string, annotated bool) (tea.Model, tea.Cmd) {
	return m.openInput("Tag "+shortHash(hash), "name: ", "", " enter create · esc cancel ",
		func(m Model, value string) (Model, tea.Cmd, string) {
			name := strings.TrimSpace(value)
			if !m.repo.ValidTagName(name) {
				return m, nil, "invalid tag name"
			}
			if m.repo.TagExists(name) {
				return m, nil, "tag already exists"
			}
			create := func(m Model, message string) (Model, tea.Cmd) {
				return m, m.actRef("tag", name, "tag "+name+" created", hash, func(r *git.Repo) error { return r.CreateTag(name, hash, message) })
			}
			if !annotated {
				nm, cmd := create(m, "")
				return nm, cmd, ""
			}
			nm, cmd := m.openInput("Message for "+name, "message: ", "", " enter create · esc cancel ",
				func(m Model, value string) (Model, tea.Cmd, string) {
					message := strings.TrimSpace(value)
					if message == "" {
						return m, nil, "empty message"
					}
					nm, cmd := create(m, message)
					return nm, cmd, ""
				})
			return nm.(Model), cmd, ""
		})
}

// openCreateBranch asks for the name of a branch to create at hash.
func (m Model) openCreateBranch(hash string) (tea.Model, tea.Cmd) {
	return m.openInput("Create branch at "+shortHash(hash), "name: ", "", " enter create · esc cancel ",
		func(m Model, value string) (Model, tea.Cmd, string) {
			name := strings.TrimSpace(value)
			if !m.repo.ValidBranchName(name) {
				return m, nil, "invalid branch name"
			}
			if m.repo.BranchExists(name) {
				return m, nil, "branch already exists"
			}
			cmd := m.act("branch", name, hash, func(r *git.Repo) error { return r.CreateBranch(name, hash) })
			return m, cmd, ""
		})
}

// leaveVerb agrees "leave" with the commit count: "1 commit leaves".
func leaveVerb(n int) string {
	if n == 1 {
		return " leaves"
	}
	return " leave"
}

// rememberRemoteOf keeps a deleted local branch's remote counterpart visible
// in ScopeDefault ("local branches") so it does not vanish after local delete.
func (m *Model) rememberRemoteOf(name string) {
	if m.keptRemotes == nil {
		m.keptRemotes = map[string]bool{}
	}
	if t, ok := m.track[name]; ok && !t.Gone && t.Upstream != "" && t.Remote != "" && t.Remote != "." {
		m.keptRemotes["refs/remotes/"+t.Upstream] = true
		return
	}
	if m.repo != nil && m.repo.RemoteBranchExists("origin/"+name) {
		m.keptRemotes["refs/remotes/origin/"+name] = true
	}
}

// askDeleteLocal confirms deleting local branch name, or refuses with
// errDeleteCurrent when name is currently checked out.
func (m Model) askDeleteLocal(name, hash string) (tea.Model, tea.Cmd) {
	if name != "" && name == m.branch {
		return m.refuse("delete", errDeleteCurrent), nil
	}
	return m.askConfirm("Confirm", "Delete branch "+name+"?", func(m Model) (Model, tea.Cmd) {
		if name == m.branch {
			return m.refuse("delete", errDeleteCurrent), nil
		}
		m.rememberRemoteOf(name)
		return m, m.actRef("delete", name, "deleted "+name, hash, func(r *git.Repo) error { return r.DeleteBranch(name, false) })
	})
}
