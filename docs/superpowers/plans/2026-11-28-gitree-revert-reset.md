# Revert and Reset Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add `v` Revert and `s` Reset (soft/mixed/hard) to gitree's `x` action menu.

**Architecture:** Git operations and the facts the confirm text needs live in `internal/git/undo.go`. The UI adds two menu items gated by a `MenuCtx` flag computed at menu open, a mode chooser that reuses `menuState.items`, and confirm flows built on `askConfirm`/`act`/`onBranch`.

**Tech Stack:** Go, Bubble Tea, testify; real temp repos via `internal/testutil`.

**Spec:** `docs/superpowers/specs/2026-11-28-gitree-revert-reset-design.md`

## Global Constraints

- Hashes validated with `hashRe`; no shell; names/args never start with `-`.
- Repo changes through `act`; confirmations via `askConfirm` (only `y` confirms); every action wrapped in `onBranch(current, …)`.
- Existing menu keys unchanged; new keys `v` (revert) and `s` (reset) in both menus; chooser keys `s` `m` `h`.
- Exact texts from the spec: `Revert`, `Revert merge (keep first parent)`, `Revert <short> on <current>?`, chooser title `Reset <current> to <short>`, items `Soft — keep changes staged` / `Mixed — keep changes unstaged` / `Hard — discard changes`, confirm `Reset <current> to <short> (<mode>)? <N commits> leave the branch.`, upstream suffix ` <K> of them are on <upstream>: push will be refused afterwards (gitree never force-pushes).`, second hard confirm `Discard these changes for good?`, flash `reset to <short> (<mode>)`. `<N commits>` uses the existing `plural(n, "commit")`.

## Review Focus

1. Reset with HEAD detached — never offered (`ctx.Current == ""`). Test in Task 2.
2. Hard reset with a dirty tree — two `y` needed; `n` at the second leaves files untouched. Test in Task 2.
3. Branch switched between confirm and run — `onBranch` refuses; nothing reset. Test in Task 2.
4. Revert conflict — repo left conflicted, lazygit offered (existing path). Test in Task 1 (git) via `ActionError.Conflict`.
5. Reset target is HEAD itself or not an ancestor — no `s` item. Test in Task 2.

---

### Task 1: Git operations (`internal/git/undo.go`)

**Files:** Create `internal/git/undo.go`, `internal/git/undo_test.go`.

**Interfaces — produces:**
- `type ResetMode string` with `ResetSoft = "soft"`, `ResetMixed = "mixed"`, `ResetHard = "hard"`.
- `func (r *Repo) InHistory(hash string) (bool, error)` — `merge-base --is-ancestor <hash> HEAD` (exit 1 → false, nil).
- `func (r *Repo) Revert(hash string, merge bool) error` — validates hash; refuses detached (`ErrDetached`, like `CherryPick`); `ensureReady`; `mutateMerging("revert "+hash, "revert", "--no-edit", ["-m","1",] hash)`.
- `func (r *Repo) Reset(mode ResetMode, hash string) error` — validates mode and hash; refuses detached; refuses `InProgress` with `ErrInProgress` (dirty is allowed for all modes); `mutate("reset "+hash, "reset", "--"+mode, hash)`.
- `type ResetImpact struct { Leaving int; OnUpstream int; Upstream string; Lost []string }` and `func (r *Repo) ResetImpact(hash string) (ResetImpact, error)` — `Leaving = rev-list --count <hash>..HEAD`; when the current branch has an upstream that exists (use `Tracking()`; skip if none or `Gone`), `Upstream` = its short name and `OnUpstream = Leaving - (rev-list --count HEAD ^<hash> ^<upstream>)`; `Lost` = paths from `TrackedChanges()`.

- [ ] **Step 1: Failing tests**

```go
func TestInHistory(t *testing.T)        // ancestor → true; HEAD → true; commit on other branch → false
func TestRevert(t *testing.T)           // revert of 2nd commit: new HEAD subject starts with "Revert \"second\""; file back to first content
func TestRevertMerge(t *testing.T)      // merge of feature into main; Revert(merge, true) → file from feature gone
func TestRevertConflict(t *testing.T)   // revert a commit whose lines were later changed → *ActionError with Conflict true; REVERT_HEAD exists
func TestRevertDirtyRefused(t *testing.T) // tracked change → errors.Is(err, ErrDirty)
func TestResetModes(t *testing.T)       // 3 commits; soft → HEAD==first, `git diff --cached --name-only` non-empty; mixed → cached empty, worktree diff non-empty; hard → clean tree
func TestResetRefusesDetached(t *testing.T) // errors.Is(err, ErrDetached)
func TestResetImpact(t *testing.T)      // clone; 2 commits pushed + 1 local; ResetImpact(base) → Leaving 3, OnUpstream 2, Upstream "origin/main"; dirty file listed in Lost
```

- [ ] **Step 2:** `go test ./internal/git -run 'InHistory|Revert|Reset'` → FAIL (undefined).
- [ ] **Step 3:** Implement `undo.go`.
- [ ] **Step 4:** Same command → PASS; `go test ./internal/git` → PASS.
- [ ] **Step 5:** Commit `feat(git): revert, reset and reset impact`.

---

### Task 2: Menu items and flows (UI) + README

**Files:** Modify `internal/ui/menu.go` (MenuCtx, BranchMenu, CommitMenu, openMenu/labelCtx), `internal/ui/actions.go` (runMenuItem), `internal/ui/notice.go` (`opTitles`: `"revert": "Can't revert"`, `"reset": "Can't reset"`), `README.md` (Action menu table). Tests in `internal/ui/menu_test.go`, `internal/ui/actions_test.go`.

**Interfaces:**
- Consumes Task 1: `InHistory`, `Revert`, `Reset`, `ResetMode*`, `ResetImpact`.
- `MenuCtx` gains `InHistory bool` (row commit in HEAD's history) and `IsHead bool` (row commit == HEAD), computed once in `openMenu`.
- Actions: `ActRevert`, `ActReset`, `ActResetSoft`, `ActResetMixed`, `ActResetHard`.
- Items appended at the end of the `change` group in both menus: `v` (when `Current != "" && InHistory`), then `s` (when `Current != "" && InHistory && !IsHead`).
- `ActReset` replaces `m.menu.items` with the chooser (title from the spec, `sel` 0) and keeps `ModeMenu`; chooser actions compute `ResetImpact` and open the confirm. Hard + non-empty `Lost`: confirm lists files (max 8, then `… and N more`), `y` opens the second confirm; its `y` runs.
- Runs: `act("revert", "", "", onBranch(cur, …Revert))`, `act("reset", "", "", onBranch(cur, …Reset))` with `done` flash `reset to <short> (<mode>)` (use the existing `actRef`/done mechanism).

- [ ] **Step 1: Failing tests**

```go
func TestMenuRevertResetItems(t *testing.T) // ctx{Current:"main",InHistory:true} → keys include "v","s" after "T"; IsHead → "v" but no "s"; InHistory false → neither; Current "" → neither; merge commit label "Revert merge (keep first parent)"
func TestRevertFlow(t *testing.T)          // select 2nd commit, "x","v" → confirm "Revert <short> on main?"; "y" → HEAD subject "Revert \"second\""
func TestResetChooserAndMixed(t *testing.T) // "x","s" → ModeMenu title "Reset main to <short>", keys s m h; "m" → confirm text with "2 commits leave the branch."; "y" → HEAD==target, flash "reset to <short> (mixed)"
func TestResetWarnsPushed(t *testing.T)    // clone with pushed commits → confirm text ends with "... push will be refused afterwards (gitree never force-pushes)."
func TestResetHardDirtyTwoConfirms(t *testing.T) // dirty a.txt; "x","s","h" → text lists "a.txt"; "y" → second confirm "Discard these changes for good?"; "n" → nothing changed; repeat with "y","y" → clean tree at target
func TestResetBranchChanged(t *testing.T)  // open confirm, checkout other branch via r.Checkout, "y" → refused, other branch untouched
```

- [ ] **Step 2:** `go test ./internal/ui -run 'RevertReset|RevertFlow|Reset'` → FAIL.
- [ ] **Step 3:** Implement; add README rows for `v` and `s`.
- [ ] **Step 4:** `go test ./... && go vet ./...` → PASS.
- [ ] **Step 5:** Commit `feat(ui): revert and reset in the action menu`.
