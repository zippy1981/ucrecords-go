---
name: agent-routing
description: Which agent to use for which work, with its model and the order to call agents in. Use before dispatching agents.
---

# Agent routing

| Work | Agent | Model | Why |
| --- | --- | --- | --- |
| Several parts, design choice, cross-cutting change | `planner` | opus | Needs deep reasoning; plans and delegates |
| Check a plan or an agent's output against the rules | `governance` | sonnet | Read-only, checks against `repo-policy` |
| Review a diff for correctness and tests | `code-reviewer` | sonnet | Read-only; reports findings with evidence |
| Output that shows people, places or addresses | `privacy-reviewer` | opus | A missed address is the costly mistake |
| gofmt, go vet and test fixes | `go-fixer` | haiku | Fixed procedure |
| Markdown fixes | `markdown-fixer`, `markdown-reviewer` | haiku | Fixed procedure |
| Any other mechanical, fixed-procedure job | `batch-worker` | haiku | Cheapest, no judgement |
| Broad search across the repo | `Explore` (built-in) | as configured | Keeps raw search output out of context |

## Order for a change

1. `planner` writes the plan, and starts the steps with the `Agent` tool.
2. `governance` checks the plan before any code step.
3. Code steps run in the groups the plan gives (see `parallel-work`).
4. `go-fixer` and `markdown-fixer` clean up. `privacy-reviewer` runs if the plan says so.
5. `parity-check` runs for any change to what a command prints or ranks.
6. `code-reviewer` reads the diff, and `governance` checks the result before it is committed.

## Escalate, do not guess

An agent that finds an owner decision, or a rule it cannot apply, returns `needs-owner` with the
question. It does not pick an answer.
