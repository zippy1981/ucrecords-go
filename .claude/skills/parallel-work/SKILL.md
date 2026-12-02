---
name: parallel-work
description: Split a multi-part task into safe parallel work: disjoint files, serialised shared files, worktrees for code edits, merge order.
---

# Parallel work

Parallel work is faster only when the parts do not interfere. Check that first.

## 1. Find the independent steps

Two steps are independent when neither needs the other's output and they do not edit the same file.
Write each step as: goal, files it may edit, the check that proves it.

## 2. Respect the shared files

These files are edited by many features. Any two steps that edit one of them run in sequence, never in
parallel:

- `internal/cli/cli.go` (every command and flag)
- `README.md` (the command table and the comparison with Python)
- `CLAUDE.md`, `.claude/skills/repo-policy/SKILL.md`
- `go.mod`, `go.sum`, `Makefile`, `.gitignore`
- `.github/workflows/*.yml`

If two parallel steps must both change a shared file, give one of them the file and make the other
rebase after it merges.

## 3. Isolate code edits

Give each code-editing step its own git worktree or branch, so a half-done edit in one step cannot
break another's tests. Read-only steps (review, counting, research) can share the checkout.

## 4. Start them together

Send one message that contains all the calls for a group. Do not start a group's second step until its
first step's result is back, unless the two are independent.

## 5. Merge in order

Merge the groups in the order the plan gives. After each merge, run `make check` on the main line
before the next merge. Stacked PRs merge base first; retarget the next PR to `main` only after its base
has merged.

## 6. When not to parallelise

- The parts are small. Overhead costs more than it saves.
- One part decides the design the others build on. Do that part first.
- The shared file is the only real change. Serialise it.
