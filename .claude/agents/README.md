# Claude Code agents

Subagents for this repo. Front matter sets `name`, `description`, `tools` and `model`; the body
is the system prompt. Routing (which agent, which model, in what order) is in the
`agent-routing` skill, so it is not repeated here.

| Agent | Purpose | Model | Tools |
| --- | --- | --- | --- |
| `planner` | Plans multi-part work and parallel groups; sends the plan to governance. | opus | Read, Grep, Glob, Bash, Agent |
| `governance` | Read-only check of plans and output against `repo-policy`. | sonnet | Read, Grep, Glob, Bash |
| `code-reviewer` | Read-only review of a diff: correctness, tests, callers. Reports only. | sonnet | Read, Grep, Glob, Bash |
| `privacy-reviewer` | Read-only privacy review of output that shows people, places or text. | opus | Read, Grep, Glob, Bash |
| `go-fixer` | gofmt and go vet fixes, then reruns the tests. | haiku | Bash, Read, Edit, Glob, Grep |
| `markdown-reviewer` | Read-only Markdown review; hands fixes to `markdown-fixer`. | haiku | Bash, Read, Glob, Grep |
| `markdown-fixer` | Fixes markdownlint errors by correcting content. | haiku | Bash, Read, Edit, Glob, Grep |
| `batch-worker` | Fixed-procedure jobs over many items. | haiku | Bash, Read, Edit, Glob, Grep |

Code-editing agents work in their own git worktree (see `parallel-work`). Start independent calls in
one message so they run in parallel.
