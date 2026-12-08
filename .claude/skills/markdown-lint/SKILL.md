---
name: markdown-lint
description: Run and fix the Markdown check the way CI does, on the whole repository. Use when the Lint Markdown check fails or Markdown changes.
---

# Markdown lint

This repo lints every Markdown file with
[markdownlint-cli](https://github.com/igorshubovych/markdownlint-cli), pinned to 0.49.1. CI runs it in
the `markdown` job of `.github/workflows/ci.yml`, on every pull request that changes a Markdown file,
`.markdownlint.json` or the workflow. The job is part of the required `ci` check.

## Configuration

- Config file: `.markdownlint.json` at the repo root (picked up automatically).
- All default rules are on except `MD013` (line length), which is disabled.
- Do not disable more rules or add inline `markdownlint-disable` comments to get a file to pass. Fix the
  content instead.

## Run it locally

From the repo root:

```sh
npx -y markdownlint-cli@0.49.1 --dot '**/*.md'
```

Let the tool fix what it can, then re-run to see what is left:

```sh
npx -y markdownlint-cli@0.49.1 --dot --fix '**/*.md'
```

A clean run prints nothing and exits with code 0.

`--dot` matters: without it the glob skips dot-directories, so files under `.claude/` and `.github/`
would never be linted.

## Common violations and fixes

| Rule | Problem | Fix |
| --- | --- | --- |
| MD001 | Heading levels skip (H1 then H3) | Step down one level at a time |
| MD003 | Mixed heading styles | Use ATX headings (`#`, `##`) everywhere |
| MD004 | Mixed list markers | Use `-` for every unordered list |
| MD009 | Trailing spaces | Delete them; do not use two-space line breaks |
| MD010 | Hard tabs | Replace with spaces |
| MD012 | Multiple blank lines | Keep a single blank line |
| MD022 | No blank line around a heading | Add a blank line above and below |
| MD024 | Duplicate heading text | Make each heading unique |
| MD025 | More than one H1 | Keep one H1; demote the others |
| MD026 | Heading ends in punctuation | Remove the trailing `:` or `.` |
| MD029 | Ordered list numbers wrong | Use `1.` `2.` `3.` in order, or all `1.` |
| MD031 | No blank line around a code fence | Add blank lines before and after |
| MD032 | No blank line around a list | Add blank lines before and after |
| MD034 | Bare URL or bare address | Wrap it as `<https://...>` or `[text](https://...)` |
| MD040 | Code fence with no language | Add one (`sh`, `go`, `text`) |
| MD041 | First line is not an H1 | Start the body with `# Title` (front matter is fine) |
| MD047 | File does not end with a newline | End with exactly one newline |
| MD060 | Table pipes without spaces | Put one space on each side of every pipe in the table |

## Status badges

The README opens with a status badge for each workflow, directly under the title. When a change adds or
changes a workflow, a release or a package, add its badge in the same change. Badge format:

```markdown
[![Lint Markdown](https://github.com/OWNER/REPO/actions/workflows/markdown-lint.yml/badge.svg)](https://github.com/OWNER/REPO/actions/workflows/markdown-lint.yml)
```

Check that the workflow file exists under `.github/workflows/` before adding its badge. A badge has no
lint rule of its own, so the lint passes with or without it. The rule is in `CLAUDE.md`.

## Front matter

Claude Code agents and skills start with YAML front matter. markdownlint skips it, and MD041 then expects
the first line after the closing `---` to be an H1. Leave one blank line after the front matter, then the
H1.
