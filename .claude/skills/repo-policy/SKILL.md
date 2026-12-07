---
name: repo-policy
description: The project's rules as a checklist, for governance and for any agent before it commits.
---

# Repo policy checklist

CLAUDE.md is the source of truth. This is the checklist form of it. Check each item; a failure is a
blocker.

## Read-only

- [ ] Every database open goes through `store.Open`, which opens read-only and never creates a file.
- [ ] No statement that writes (`INSERT`, `UPDATE`, `DELETE`, `CREATE`, `DROP`, `ALTER`, `PRAGMA` that
      changes state) runs against the database.
- [ ] Nothing reads or writes the `data/` folder or a raw file.

## Parity

- [ ] A command that has a Python counterpart matches its output on a real database. The
      `parity-check` skill is the procedure.
- [ ] Ranking, rounding, empty-result text and column order are the same as the Python tool.

## Output and privacy

- [ ] Every passage keeps its provenance: government, source URL, page range, sha256 and character
      offsets.
- [ ] No output links a private resident across documents.
- [ ] Test fixtures are synthetic: `example.org` links, invented names, no real files.
- [ ] No contact address, home address or phone number in any committed file.

## Case and accents (`docs/case-and-accents.md`)

- [ ] User-typed names, ids, kinds, modes and formats match case- and accent-insensitively, and resolve to the stored value before filtering (`store.Fold`, `store.ResolveGovernment`).
- [ ] An unknown or ambiguous value is an error that lists the known values.
- [ ] Stored text (passages, titles, citations) is not folded.
- [ ] Parity with the Python tool holds for upper-case and accented inputs, or the difference is in the README.

## Tests and checks

- [ ] `make check` passes: gofmt, go vet, `go test -race ./...`, and markdownlint.
- [ ] Tests do not use the network, a real Ollama server or the real database.
- [ ] Every new command, flag or format has a test.

## Repository hygiene

- [ ] Markdown passes `npx -y markdownlint-cli@0.49.1 --dot '**/*.md'`. Fix the file; do not add an
      ignore entry or disable a rule.
- [ ] A workflow, release or package change adds or updates its badge at the top of `README.md`.
- [ ] `internal/storetest/schema.sql` matches `union-county-records/schema/ucrecords.sql`, or the
      difference is recorded in the PR.
- [ ] A schema change is classed as minor (additive: no code change, the copy and fixture follow) or
      major (a reader relies on it: `store.SchemaMajor` is raised, the queries are updated, and the owner
      has decided). The reader checks only the major. See CLAUDE.md, "Schema versions".
- [ ] Changes to agents, skills or `CLAUDE.md` are checked by governance.
- [ ] Commits and pull requests are made only when asked. `main` takes squash merges only.
