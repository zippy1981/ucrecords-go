# CLAUDE.md

`ucr` is a read-only Go command line over the published ucrecords database: public records of Union County, NJ and its municipalities. The database is built by the Python pipeline in the `union-county-records` repository. This repository never builds, migrates or writes it.

This tool is the only search over the database: `search`, `ask`, `rpc` and `mcp` here are what the website and every client use. union-county-records builds the database and has no search of its own. Its meeting report still has a Python counterpart that must match (see the `parity-check` skill).

## Non-negotiables

- **Read-only.** Every command opens the database through `store.Open`, which refuses writes and never creates a file. A missing database is an error that says how to build it. A new command that writes to the database or to a data folder needs the owner's decision first.
- **Search is defined here.** Passages, scores and offsets are this tool's, tested in `internal/search` and `internal/cli`; a change to them is a change to what users see, not a port fix. **Report parity with Python:** the same database gives the same `report meetings` rows and summary as `ucrecords report meetings`. A report difference is a bug here unless the owner says otherwise.
- **Provenance on every passage.** Each hit carries the government, body, meeting date, source URL, page range, source sha256 and character offsets. Output formats never drop these fields.
- **Privacy.** The published database holds address-scrubbed derived text. Do not add output that links private residents across documents, and do not add a path that reads raw files. Never commit a contact address, a home address or anything under `data/`.
- **Case and accents.** Matching of names, ids, kinds, modes and formats that a user types ignores case and accents, and resolves to the stored value before filtering. Stored text (passages, titles, citations) keeps its casing and accents. Use `store.Fold` and `store.ResolveGovernment`; do not add a matcher of your own. See `docs/case-and-accents.md`.
- **No network in tests.** Tests use synthetic databases from `internal/storetest` and `httptest` servers. Nothing in the test suite reaches a real site, a real Ollama server or the real database.
- **Small dependency set.** The driver is pure Go (`modernc.org/sqlite`), so binaries cross-compile without cgo. Ask before adding a dependency that needs cgo, a service, or a large download.

## Layout

```text
cmd/ucr/              entry point (main only)
internal/cli/         commands, flags, exit codes
internal/search/      passage ranking (keyword, vector, hybrid), page search, output formats
internal/report/      meeting report rows, summary, output formats
internal/store/       read-only open and table checks
internal/embed/       query embedding: the ucr-embed helper, or Ollama
helper/ucr-embed/     the helper, in C++ on llama.cpp; built by its build.sh, not by go build
internal/ollama/      query embedding through a local Ollama server
internal/storetest/   synthetic test database; schema.sql is copied from union-county-records
```

## Working agreements

- Run `make check` before pushing. It runs the checks CI runs: gofmt, go vet, go test -race, and markdownlint.
- Keep `internal/storetest/schema.sql` in step with `union-county-records/schema/ucrecords.sql`. When the Python schema changes, copy it and update the tests.
- The reader checks the schema's major version only (`store.SchemaMajor`, the `user_version`). A minor change (additive: an index, table, view, nullable column or lookup value) needs no code change here, but the copied schema and the fixture are still updated. A major change (a table, column, view or FTS index removed, renamed or retyped; a value's meaning changed; an id derived another way) needs `SchemaMajor` raised and the reader's queries updated in the same change, with the owner's decision.
- Each new command, flag or output format needs a test in `internal/cli` or its package, and a line in the README's comparison table.
- Errors are wrapped with the operation that failed. User mistakes exit 2 with usage; runtime failures exit 1 with `error:` on stderr.
- A change that adds or changes a GitHub Actions workflow, a release or a package adds its status badge to the top of `README.md`, directly under the title, in the same change. Remove the badge when its workflow is removed.
- Markdown is formatted by `markdownlint --fix` (`make hooks` installs the pre-commit hook). Fix the content; do not disable rules or add ignore entries.
- Commits and pull requests are made only when asked. `main` takes pull requests with squash merges only. The required check is `ci`.

## Agents and skills

Agents live in `.claude/agents/` and skills in `.claude/skills/`. The `agent-routing` skill says which agent does what. `planner` writes plans, `governance` checks them against `repo-policy`, `go-fixer` runs gofmt, vet and the tests, `code-reviewer` reads diffs, `privacy-reviewer` checks anything that changes what the tool shows about people, and the markdown agents keep the Markdown passing. Agents never settle a design decision for the owner; they return `needs-owner`.
