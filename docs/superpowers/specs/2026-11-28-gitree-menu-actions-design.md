# gitree — more actions in the `x` menu

## Intent

The `x` menu lacks most of what GitKraken's branch/commit context menu offers.
Add the simple actions first: the ones that never rewrite history and never
leave the repo mid-operation.

## Goals

Branch menu (label chosen on the row):

| Key | Item | Shown when | Does |
|-----|------|-----------|------|
| `p` | Pull (fast-forward) | branch is the current one | same as global `p` (`askPull`) |
| `P` | Push | branch is the current one | same as global `P` (`askPush`) |
| `R` | Push and open PR | current branch, origin is GitHub, `gh` installed, no PR yet | push (if anything to push), then `gh pr create --web` |
| `U` | Set upstream | local branch | input prefilled `origin/<name>`; `git branch --set-upstream-to` (must be an existing remote-tracking ref) |
| `r` | Rename | local branch | input prefilled with the name; `git branch -m old new` (validated like create) |
| `d` | Delete | local branch, not the current one | confirm → `git branch -d`; if git refuses as unmerged, a second confirm → `git branch -D` |
| `d` / `D` | Delete remote branch | label has a remote side | own confirm → `git push <remote> --delete <name>` (network action) |

When a label is both local and remote, `d` deletes the local branch and `D` the
remote one. A remote-only label gets `d` for the remote delete.

Both menus (branch and commit):

| Key | Item | Does |
|-----|------|------|
| `t` | Create tag here | input name → `git tag <name> <hash>` |
| `T` | Create annotated tag here | input name, then message → `git tag -a <name> -m <msg> <hash>` |
| `l` | Copy link to commit | URL built from `origin` (GitHub, GitLab, Bitbucket; https and ssh forms); hidden when origin is none of them |

Existing items and keys stay. Groups are separated with rules, in GitKraken's
order: pull/push/upstream · checkout/merge/cherry-pick/create branch/tags ·
push+PR · rename/delete · copy items.

## Non-goals

- Anything that rewrites history: edit message, drop/move commit, reset.
- Revert (can conflict) — next round.
- Hide/Solo (view filters, not git actions).
- Pull/push of a branch that is not checked out.
- Pushing tags.

## Constraints

- Every repo-changing action goes through the existing `act`/`actNet`
  machinery (busy guard, reload, error dialogs); network ones respect the
  fetching guard like push does.
- Never force anything without a second explicit `y`.
- Names are validated (`check-ref-format`, existing ref check) and passed as
  arguments, never through a shell; names starting with `-` are rejected.
- Tag names validated with `git check-ref-format refs/tags/<name>`.

## Approaches

1. **Flat menu with separators** — chosen. One level, items shown only when
   they apply, every action stays `x` + one key.
2. Submenus (Branch ›, Tag ›, Copy ›) — shorter menu, but three keys per action
   and new navigation code. Rejected: loses the two-key speed.

## Left to the builder

- The menu now can be taller than a short terminal: today `dialogWindow`
  truncates the body. The menu must scroll so the highlighted item is always
  visible.
- The input dialog gets a title/hint per use (branch, rename, upstream, tag,
  tag message) instead of the hard-coded "Create branch at".
- Copy-link URL formats: `https://<host>/<owner>/<repo>/commit/<hash>`
  (GitHub, GitLab uses `/-/commit/`), Bitbucket `/commits/<hash>`.
- Help overlay (`?`) unchanged: these keys live only inside the menu.
