---
name: pr-review
description: The procedure for reviewing a pull request in this repo: read the diff, run the checks CI runs, read failing logs, and report findings with evidence. Use when reviewing a PR or preparing one for merge.
---

# PR review

## 1. Scope the change

- `gh pr view <n> --json title,body,baseRefName,headRefName` for the claim.
- `git diff --stat origin/<base>...origin/<head>` to see what changed. Read the full diff only for the
  files that matter.

## 2. Run the checks CI runs, on the head commit

- `make check`: gofmt, go vet, `go test -race ./...`, and markdownlint.
- For a failing CI job: `gh run view <id> --log-failed`, filtered to the error lines.

## 3. Read the change with its tests

- For each new behaviour, find the test that covers it. If none, that is a finding.
- If a test was changed to pass, read why.
- If the change touches what a command prints or ranks, run the `parity-check` skill.

## 4. Check the callers

- `grep -rn "<changed name>" cmd internal` for every changed function, type or file.

## 5. Report

Use the table in the code-reviewer agent. Every finding has evidence: a command and its output, or a
line. Do not report a finding you have not checked.
