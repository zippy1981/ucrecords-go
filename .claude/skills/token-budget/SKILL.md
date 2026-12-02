---
name: token-budget
description: Keep context small: narrow reads, short command output, no repeat reads, and send mechanical work to cheaper agents.
---

# Token budget

Context is the expensive part of a long task. These habits keep it small.

## Read less

- Search before you read. Use `grep -n` or Grep to find the line, then Read with `offset` and `limit`.
- Do not re-read a file you have already read in this session unless it changed on disk.
- For a large file, read the part you need, not the whole file.
- Use `git diff --stat` and `git show --stat` before the full diff.

## Print less

- Pipe long output through `tail`, `head` or `grep`. Print counts and failing lines, not whole logs.
- For test runs, use `go test ./... 2>&1 | tail -n 40`, and grep for `FAIL` when more is needed.
- For CI, use `gh run view --log-failed` and filter it. Do not paste whole logs.

## Work once

- Keep a short list of facts you have established (branch names, PR numbers, file paths). Do not look
  them up again.
- Batch independent commands into one call instead of several sequential ones.

## Send work to the right model

- Broad searches across many files: the Explore agent, with a narrow question.
- Mechanical, fixed-procedure jobs (format, auto-fix, counting, a check over many items): `batch-worker`
  (haiku) or `go-fixer`.
- Judgement and design: the planner (opus), then the implementing agent (sonnet).
- A large output that only needs a summary: ask the subagent for the summary, not the raw output.

## Stop repeating yourself

- When a check has passed on the same content, do not run it again. When it fails, fix the cause and
  then run it once more.
