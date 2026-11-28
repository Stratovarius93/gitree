# Menu Actions Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add the simple, non-history-rewriting GitKraken actions (pull, push, push+PR, set upstream, rename, delete local/remote, tags, copy commit link) to the `x` menu.

**Architecture:** New git operations live in `internal/git` (one file for local branch/tag ops, one for remote web URLs and remote delete), each validated and run through the existing `mutate`/`runCtx` helpers. The UI keeps one flat menu: `BranchMenu`/`CommitMenu` take a `MenuCtx` describing what applies, `runMenuItem` dispatches through the existing `act`/`actNet`/`askConfirm` machinery, and the input dialog becomes generic so every name/message prompt reuses it.

**Tech Stack:** Go, Bubble Tea, lipgloss, testify; tests use real temp repos via `internal/testutil`.

**Spec:** `docs/superpowers/specs/2026-11-28-gitree-menu-actions-design.md`

## Global Constraints

- Nothing rewrites history; nothing is forced without a second explicit `y`.
- Names are validated and passed as git arguments after `--` (never a shell); names starting with `-` are rejected.
- Branch names: `git check-ref-format --branch` (existing `ValidBranchName`). Tag names: `git check-ref-format refs/tags/<name>`.
- Repo-changing actions go through `act` (local) or `actNet` (network); network ones refuse while `m.fetching` (`errFetching`), like push.
- All user-facing text in English, matching existing tone ("Delete branch x?", lower-case status flashes).
- Existing menu keys keep their meaning: `c m b y h u o` (branch), `c p b y Y M` (commit).

## Review Focus

1. Deleting the branch that is currently checked out — must never be offered (`d` hidden when `l.Name == current`). Test in Task 4.
2. An unmerged branch delete — first `-d` fails, user gets a second, explicit "delete anyway" confirm; `n` leaves the branch. Test in Task 4.
3. Rename/tag to a name that already exists — input stays open with "branch already exists" / "tag already exists"; nothing changes. Tests in Task 1 (git) and Task 4 (UI).
4. Remote URL forms — `git@github.com:o/r.git`, `ssh://git@github.com/o/r.git`, `https://github.com/o/r` (with/without `.git`), a non-hosting remote (local path) → no link item. Test in Task 2.
5. Short terminal with the long menu — highlighted item always visible while moving down. Test in Task 3.

---

### Task 1: Local branch and tag operations (git)

**Files:**
- Create: `internal/git/branchops.go`
- Test: `internal/git/branchops_test.go`

**Interfaces:**
- Produces:
  - `var ErrNotMerged = errors.New("branch is not fully merged")`
  - `func (r *Repo) RenameBranch(old, new string) error` — `branch -m -- old new`; invalid new name → error; existing new name → error.
  - `func (r *Repo) DeleteBranch(name string, force bool) error` — `branch -d|-D -- name`; when `-d` fails with git's "not fully merged" stderr, returns `ErrNotMerged` (wrapped, checkable with `errors.Is`).
  - `func (r *Repo) SetUpstream(branch, upstream string) error` — upstream must resolve as `refs/remotes/<upstream>`, else `fmt.Errorf("no remote branch %s", upstream)`; runs `branch --set-upstream-to=<upstream> -- <branch>`.
  - `func (r *Repo) ValidTagName(name string) bool`
  - `func (r *Repo) TagExists(name string) bool`
  - `func (r *Repo) CreateTag(name, at, message string) error` — `message == ""` → `tag -- name at`; otherwise `tag -a -m message -- name at`. `at` validated like `CreateBranch`.
- None of these call `ensureReady`: they never touch the working tree.

- [ ] **Step 1: Write failing tests**

```go
func TestRenameBranch(t *testing.T)        // feature → feature2: rev-parse feature2 == old hash, feature gone; rename to "bad..x" errors; rename onto existing "main" errors
func TestDeleteBranchMerged(t *testing.T)  // merged branch: DeleteBranch(name,false) == nil, branch gone
func TestDeleteBranchUnmerged(t *testing.T) // branch with extra commit: errors.Is(DeleteBranch(n,false), ErrNotMerged); still exists; DeleteBranch(n,true) == nil, gone
func TestSetUpstream(t *testing.T)         // clone via testutil.NewOrigin/Clone, push branch "f" without -u; SetUpstream("f","origin/f") → `git rev-parse --abbrev-ref f@{u}` == "origin/f"; SetUpstream("f","origin/nope") errors
func TestCreateTag(t *testing.T)           // lightweight: `git cat-file -t v1` == "commit"; annotated: `git cat-file -t v2` == "tag" and `git tag -l --format=%(contents) v2` == "release notes\n"; TagExists("v1"); ValidTagName("bad..x") false, ValidTagName("-x") false
```

- [ ] **Step 2: Run** `go test ./internal/git -run 'Rename|DeleteBranch|SetUpstream|CreateTag'` — Expected: FAIL (undefined).
- [ ] **Step 3: Implement** the functions in `branchops.go` using `r.mutate(op, args...)`; detect "not fully merged" in `ActionError.Output`.
- [ ] **Step 4: Run** the same command — Expected: PASS. Then `go test ./internal/git` — PASS.
- [ ] **Step 5: Commit** `feat(git): rename, delete, set-upstream and tag operations`

---

### Task 2: Remote web URLs and remote branch delete (git)

**Files:**
- Create: `internal/git/weburl.go`
- Test: `internal/git/weburl_test.go`

**Interfaces:**
- Produces:
  - `type Host int` with `HostGitHub`, `HostGitLab`, `HostBitbucket`
  - `type WebRemote struct { Host Host; Base string }` — `Base` is `https://<host>/<owner>/<repo>` (no `.git`).
  - `func ParseWebRemote(url string) (WebRemote, bool)` — accepts `https://`, `ssh://git@`, `git@host:` forms; host must contain `github.com`, `gitlab.com` or `bitbucket.org`.
  - `func (w WebRemote) CommitURL(hash string) string` — GitHub `Base/commit/<h>`, GitLab `Base/-/commit/<h>`, Bitbucket `Base/commits/<h>`.
  - `func (w WebRemote) CompareURL(branch string) string` — GitHub only: `Base/compare/<branch>?expand=1` (branch path-escaped per segment).
  - `func (r *Repo) Web(remote string) (WebRemote, bool)` — raw `git config --get remote.<remote>.url` (not `remote get-url`, which applies `insteadOf` rewrites) then `ParseWebRemote`.
  - `func (r *Repo) SplitRemoteRef(name string) (remote, branch string, ok bool)` — "origin/feature/x" → ("origin","feature/x"); longest matching remote wins (same rule as `LocalBranchFor`).
  - `func (r *Repo) DeleteRemoteBranch(ctx context.Context, remote, branch string) error` — `netArgs + push --porcelain <remote> --delete refs/heads/<branch>` with `NetworkTimeout`, errors via `netError`/`remoteRejected` like `Push`.

- [ ] **Step 1: Write failing tests**

```go
func TestParseWebRemote(t *testing.T) // table:
//  "git@github.com:o/r.git"            → GitHub, "https://github.com/o/r"
//  "ssh://git@github.com/o/r.git"      → GitHub, "https://github.com/o/r"
//  "https://github.com/o/r"            → GitHub, "https://github.com/o/r"
//  "https://gitlab.com/g/sub/r.git"    → GitLab, "https://gitlab.com/g/sub/r"
//  "git@bitbucket.org:o/r.git"         → Bitbucket, "https://bitbucket.org/o/r"
//  "/tmp/bare", "https://example.com/o/r" → ok false
func TestCommitAndCompareURL(t *testing.T) // GitHub commit ".../commit/abc"; GitLab ".../-/commit/abc"; Bitbucket ".../commits/abc"; CompareURL("feat/x") == "https://github.com/o/r/compare/feat/x?expand=1"
func TestSplitRemoteRef(t *testing.T)      // clone: ("origin","feature/x",true) for "origin/feature/x"; "nope/x" → ok false
func TestDeleteRemoteBranch(t *testing.T)  // clone pushes "f"; DeleteRemoteBranch(ctx,"origin","f") == nil; `git ls-remote --heads origin f` empty
```

- [ ] **Step 2: Run** `go test ./internal/git -run 'WebRemote|CommitAndCompare|SplitRemoteRef|DeleteRemoteBranch'` — FAIL.
- [ ] **Step 3: Implement** in `weburl.go`.
- [ ] **Step 4: Run** — PASS; `go test ./internal/git` — PASS.
- [ ] **Step 5: Commit** `feat(git): web URLs for remotes and remote branch delete`

---

### Task 3: Generic input dialog and scrolling menu (UI)

**Files:**
- Modify: `internal/ui/menu.go` (`inputState`, `openInput`, `updateInput`, `dialogWindow`, `menuState`, `step`)
- Modify: `internal/ui/actions.go` (`ActCreateBranch` case)
- Test: `internal/ui/menu_test.go`, `internal/ui/actions_test.go` (existing create-branch tests must still pass unchanged)

**Interfaces:**
- Produces:
  - `inputState{ field textinput.Model; title, hint, err string; submit func(m Model, value string) (Model, tea.Cmd, string) }` — `submit` returns a non-empty string to keep the dialog open with that error.
  - `func (m Model) openInput(title, prompt, value, hint string, submit func(Model, string) (Model, tea.Cmd, string)) (tea.Model, tea.Cmd)` — `value` pre-fills the field (cursor at end).
  - `menuState.off int` — first visible item line; `dialogWindow` shows items `[off, off+visible)` and keeps `sel` inside that window.
- Create branch keeps its exact texts: title `"Create branch at <short>"`, prompt `"name: "`, hint `" enter create · esc cancel "`, errors `"invalid branch name"` / `"branch already exists"`.

- [ ] **Step 1: Write failing test**

```go
func TestMenuScrollsToSelection(t *testing.T) // model with a 40-item fake menu (set m.menu.items directly, ModeMenu), height so only ~6 rows fit; press "j" 30 times; viewText(m) contains items[30].Label and not items[0].Label
```

- [ ] **Step 2: Run** `go test ./internal/ui -run 'MenuScrolls|CreateBranch'` — MenuScrolls FAILS, CreateBranch passes.
- [ ] **Step 3: Implement** generic input + scrolling; move create-branch validation into its `submit`.
- [ ] **Step 4: Run** `go test ./internal/ui` — PASS.
- [ ] **Step 5: Commit** `refactor(ui): generic input dialog, scrolling action menu`

---

### Task 4: Local menu actions — rename, delete, set upstream, tags, copy link (UI)

**Files:**
- Modify: `internal/ui/menu.go` (`MenuAction` consts, `BranchMenu`, `CommitMenu`, new `MenuCtx`)
- Modify: `internal/ui/actions.go` (`runMenuItem`, `onActionDone` for `ErrNotMerged`)
- Modify: `internal/ui/menu.go` `openMenu` (builds `MenuCtx`)
- Test: `internal/ui/menu_test.go`, `internal/ui/actions_test.go`

**Interfaces:**
- Consumes: Task 1 ops; Task 2 `Repo.Web`, `WebRemote.CommitURL`; Task 3 `openInput`.
- Produces:
  - `type MenuCtx struct { Current string; Web *git.WebRemote; CanPR bool; RemoteDel bool }` (`CanPR`, `RemoteDel` are used by Task 5; Task 4 builds them as false).
  - `func BranchMenu(l Label, ctx MenuCtx) []MenuItem`, `func CommitMenu(c git.Commit, ctx MenuCtx) []MenuItem` (update existing tests' call sites to `MenuCtx{Current: "develop"}`).
  - New actions: `ActPull, ActPush, ActPushPR, ActSetUpstream, ActRename, ActDelete, ActDeleteRemote, ActTag, ActTagAnnotated, ActCopyLink`.
- Item order and keys (separators between groups; item hidden when its condition fails):
  - Branch: `p` Pull, `P` Push, `U` Set upstream · `c` `m` `b` `t` Create tag here, `T` Create annotated tag here · `R` Push and open PR · `r` Rename, `d` Delete / `D` Delete <remote>/<name> · `y` `h` `l` Copy link to commit, `u` `o`
  - Commit: `c` `p` `b` `t` `T` · `y` `Y` `M` `l`
  - Conditions: `U`, `r` need `l.Kind == LabelBranch && l.Local`; `d` (local) needs that and `l.Name != ctx.Current`; `l` needs `ctx.Web != nil`. No empty groups / double separators.
- Texts: rename title `"Rename "+name`, prompt `"name: "` prefilled with name; upstream title `"Set upstream of "+name`, prompt `"upstream: "` prefilled `"origin/"+name`; tag title `"Tag "+short`, annotated second step title `"Message for "+tag`, prompt `"message: "`; delete confirm `"Delete branch "+name+"?"`; unmerged confirm title `"Not merged"`, text `name+" is not fully merged. Delete it anyway? Its commits may become unreachable."`. Flashes: `"renamed to X"`, `"deleted X"`, `"upstream set to X"`, `"tag X created"`, `"copied"`.
- Validation errors shown in the input: `"invalid branch name"`, `"branch already exists"`, `"invalid tag name"`, `"tag already exists"`, `"empty message"`.

- [ ] **Step 1: Write failing tests**

```go
func TestBranchMenuItems(t *testing.T)      // update: feature with PR, ctx{Current:"develop"} → keys ["U","c","m","b","t","T","r","d","y","h","u","o"]; with Web set → "l" after "h"; current branch → no "d", no "m"
func TestCommitMenuItems(t *testing.T)      // update: ["c","p","b","t","T","y","Y","M"]; with Web → ends with "l"
func TestRenameFlow(t *testing.T)           // select feature row, "x","r", ctrl+u (clears the prefilled name), type "feature2", enter → rev-parse feature2 ok, flash "renamed to feature2"; renaming onto "main" keeps ModeInput with "branch already exists"
func TestDeleteMergedFlow(t *testing.T)     // "x","d","y" → branch gone; status "deleted feature"
func TestDeleteUnmergedFlow(t *testing.T)   // "x","d","y" → ModeConfirm title "Not merged"; "n" → branch exists; again "x","d","y","y" → gone
func TestSetUpstreamFlow(t *testing.T)      // clone with origin/f pushed, local f without upstream: "x","U","enter" → f@{u} == origin/f
func TestTagFlows(t *testing.T)             // commit row "x","t","v","1","enter" → tag v1 lightweight at that hash; "x","T","v","2","enter", type "notes", "enter" → annotated v2; "x","t","v","1","enter" → "tag already exists"
func TestCopyLink(t *testing.T)             // repo with `git remote add origin git@github.com:o/r.git`; commit row "x","l" → fs.copied last == "https://github.com/o/r/commit/<full hash>"
```

- [ ] **Step 2: Run** `go test ./internal/ui -run 'MenuItems|Rename|Delete|SetUpstream|Tag|CopyLink'` — FAIL.
- [ ] **Step 3: Implement** `MenuCtx`, menus, `openMenu` building ctx (`m.repo.Web("origin")`), `runMenuItem` cases via `act`/`askConfirm`/`openInput`; in `onActionDone` handle `errors.Is(err, git.ErrNotMerged)` by asking the force confirm (only when `asking`, else status hint).
- [ ] **Step 4: Run** `go test ./internal/ui` — PASS.
- [ ] **Step 5: Commit** `feat(ui): rename, delete, upstream, tags and commit link in the menu`

---

### Task 5: Network menu actions — pull, push, push+PR, remote delete (UI) + README

**Files:**
- Modify: `internal/ui/menu.go` (`openMenu` fills `CanPR`, `RemoteDel`; `BranchMenu` shows `p`,`P`,`R`,`D`)
- Modify: `internal/ui/actions.go` (`runMenuItem` cases)
- Modify: `internal/ui/remote.go` (`netActionDoneMsg` gains `open string`: URL opened via `m.sys.OpenURL` on success)
- Modify: `README.md` (Keys section: list the menu actions under `x`)
- Test: `internal/ui/remote_test.go`, `internal/ui/menu_test.go`

**Interfaces:**
- Consumes: Task 2 `SplitRemoteRef`, `DeleteRemoteBranch`, `CompareURL`; Task 4 `MenuCtx`, action consts; existing `askPull`, `askPush`.
- Conditions:
  - `p`, `P`: `l.Name == ctx.Current`. They call `m.askPull()` / `m.askPush()` unchanged.
  - `R`: `l.Name == ctx.Current && ctx.CanPR`, where `CanPR = web != nil && web.Host == HostGitHub && l.PR == nil`. Flow: plan push like `askPush`; if `ErrNothingToPush`, open `CompareURL(name)` directly; else confirm `"Push <plan text> and open a pull request?"` then `actNet` with `open = CompareURL(name)`. Other push refusals → `m.refuse("push", err)`.
  - `D` (or `d` for a remote-only label): remote side is `SplitRemoteRef(l.Name)` for `LabelRemote`, else `m.track[l.Name]` (`Remote`, `UpstreamBranch`) when `l.Remote`. Confirm title `"Delete remote branch"`, text `"Delete "+remote+"/"+branch+" on the remote? Anyone else using it loses it."`; runs `actNet("delete remote", "deleting…", …)`, flash `"deleted "+remote+"/"+branch`. Refuses while fetching.
- Item placement follows Task 4's order.

- [ ] **Step 1: Write failing tests**

```go
func TestMenuPullPushOnCurrent(t *testing.T)   // clone, current branch row: keys start ["p","P","U"]; "x","P" → ModeConfirm with same text as global "P"; non-current branch row has no "p"/"P"
func TestPushAndOpenPR(t *testing.T)           // clone; `remote set-url origin https://github.com/o/r.git` + `config url.<bare>.pushInsteadOf https://github.com/o/r.git` (pushes reach the bare repo, Web sees GitHub); new branch "f" checked out with a commit; "x","R","y" → fs.opened == ["https://github.com/o/r/compare/f?expand=1"], `git ls-remote --heads <bare> f` non-empty
func TestDeleteRemoteBranchFlow(t *testing.T)  // clone with origin/f: select row with origin/f, "x","D","y" → ls-remote empty, flash "deleted origin/f"; "n" leaves it
func TestRemoteOnlyLabelDeleteKey(t *testing.T) // remote-only label menu has "d" (remote delete) and no "r","U","D"
```

- [ ] **Step 2: Run** `go test ./internal/ui -run 'PullPushOnCurrent|PushAndOpenPR|DeleteRemote|RemoteOnly'` — FAIL.
- [ ] **Step 3: Implement**; update README Keys section with the menu table from the spec.
- [ ] **Step 4: Run** `go test ./... && go vet ./...` — PASS.
- [ ] **Step 5: Commit** `feat(ui): pull, push, push+PR and remote delete in the menu`

---

## Builder's calls (from the spec's open points)

- "Push and open PR" opens GitHub's compare page (`/compare/<branch>?expand=1`) instead of `gh pr create --web`: same result, no `gh` dependency, testable through `System.OpenURL`.
- Menu scrolling lives in `dialogWindow` via `menuState.off`.
