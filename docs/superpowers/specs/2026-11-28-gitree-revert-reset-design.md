# gitree — revert and reset in the `x` menu

## Intent

Second round of GitKraken-style menu actions (after v0.6.0): revert a commit
and reset the current branch, with all three reset modes, made safe by
explicit warnings rather than by omission.

## Goals

**Revert (`v`)** — both menus (branch rows and commit rows).
- Shown when a branch is checked out (`ctx.Current != ""`) and the row's
  commit is in HEAD's history (ancestor of HEAD or HEAD itself).
- Label `Revert` for a normal commit; `Revert merge (keep <current> side)` for
  a merge commit, which runs `git revert -m 1`.
- Confirm: `Revert <short> on <current>?` → `git revert --no-edit [-m 1] <hash>`.
- Refused like merge/cherry-pick when there are uncommitted tracked changes or
  an operation is in progress (`ensureReady`). A conflict is left in place and
  lazygit is offered (existing `mutateMerging` path). Guarded with `onBranch`.

**Reset (`s`)** — both menus.
- Shown when a branch is checked out and the row's commit is a strict ancestor
  of HEAD (not HEAD itself).
- `s` opens a mode chooser in the same menu window, titled
  `Reset <current> to <short>`: `s` Soft — keep changes staged, `m` Mixed —
  keep changes unstaged, `h` Hard — discard changes.
- Confirm text: `Reset <current> to <short> (<mode>)? <N commits> leave the branch.`
  When the upstream has some of those commits, append
  ` <K> of them are on <upstream>: push will be refused afterwards (gitree never force-pushes).`
- Hard, with uncommitted tracked changes: the confirm also lists the files
  whose changes are lost (up to 8, then `… and N more`), and after `y` a second
  confirm `Discard these changes for good?` needs another `y`.
- Soft and mixed run with a dirty tree. All modes refuse while an operation is
  in progress. Guarded with `onBranch` (the branch confirmed is the branch reset).
- Flash on success: `reset to <short> (<mode>)`; selection goes to the new HEAD.

## Non-goals

- Reset to a commit outside HEAD's history; revert of a commit outside it.
- Reverting several commits at once; choosing a merge parent other than 1.
- Force-push after reset.

## Constraints

- Hashes validated with the existing `hashRe`; arguments after `--` where git
  allows; nothing runs through a shell.
- Repo changes go through `act`; confirmations use `askConfirm` (only `y` confirms).
- English UI text, same tone as existing dialogs.
- Existing menu keys unchanged; `v` and `s` are free in both menus.

## Approaches

1. **All three modes behind a chooser, with escalating warnings** — chosen by
   the user. Matches GitKraken; hard gets its own file list and a second `y`.
2. Soft and mixed only, hard left to lazygit — safer, less complete.
3. Mixed only — simplest, covers "undo commits, keep the work".

## Left to the builder

- Menu placement: `v` and `s` go at the end of the "change" group (after the
  tag items), revert before reset.
- The mode chooser reuses `menuState.items` (no new mode); `esc` closes it.
