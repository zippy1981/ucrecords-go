---
name: parity-check
description: Compare this tool's meeting report with the Python pipeline's report on the same database. Use when a change touches what `ucr report` prints, or before a release. Search has no Python counterpart.
---

# Parity check

Search, ask and the RPC `search_passages` method live only here: union-county-records builds the
database and has no search of its own (it was removed in union-county-records#331). This tool is the
reference for passages, so there is nothing to compare them with. Search changes are checked by this
repository's tests (`internal/search`, `internal/cli`, `internal/mcpserver`).

The meeting report still has a Python counterpart (`ucrecords report meetings`), and the two must give
the same rows and summary. This check compares them. It only reads, so it is safe to run on a real
build.

## Inputs

- `UCR_PY_REPO`: a checkout of `union-county-records` with its `.venv` installed (`uv sync`).
- `UCR_DB`: a published database built by that pipeline (`ucrecords.sqlite`).
- A built binary: `make build`, which writes `bin/ucr`.

Use a scratch folder for the output files, outside the repo. The examples write to `$SCRATCH`:

```sh
export SCRATCH="${TMPDIR:-/tmp}/ucr-parity"
mkdir -p "$SCRATCH"
test -x "$UCR_PY_REPO/.venv/bin/python" && test -f "$UCR_DB" && echo inputs-ok
sha256sum "$UCR_DB" > "$SCRATCH/db.sha256"
```

The checksum file is checked again at the end, to show the database did not change.

## 1. Report summary

```sh
cd "$UCR_PY_REPO" && .venv/bin/python -I -c '
import json, os
from pathlib import Path
from ucrecords.pipeline.report import meeting_rows, summary
print(json.dumps(summary(meeting_rows(Path(os.environ["UCR_DB"]))), ensure_ascii=False))
' > "$SCRATCH/py-summary.json"
```

```sh
bin/ucr report meetings --summary --format json --db "$UCR_DB" > "$SCRATCH/go-summary.json"
```

If the database has no `posted_at` column, both sides fail. That is an older build, not a bug. Say so and
skip this step.

## 2. Compare

The two JSON documents must be equal.

```sh
python3 -I - "$SCRATCH" <<'PYEOF'
import json, os, sys
scratch = sys.argv[1]
def load(name):
    return json.load(open(os.path.join(scratch, name), encoding="utf-8"))
print("summary", "MATCH" if load("py-summary.json") == load("go-summary.json") else "DIFFERENT")
PYEOF
```

## 3. Confirm the database did not change

```sh
sha256sum -c "$SCRATCH/db.sha256"
```

## 4. Case and accent variants

A user-typed value must give the same result whatever its case and accents. For the government filter,
compare the plain value with an upper-case and an accented form, and check the results are the same as
the plain form:

```sh
for g in cranford CRANFORD 'Cranford' 'Crànford'; do
  bin/ucr ask "bike lane" --db "$UCR_DB" -m keyword -g "$g" -f json | python3 -c 'import json,sys; print(len(json.load(sys.stdin)))'
done
```

Each line must print the same count as the plain form.

## Reporting

Report the summary comparison as MATCH or DIFFERENT. For a DIFFERENT, show the first differing field, not
the whole output. A report difference is a bug in this tool unless the owner has decided otherwise. Say
which side you think is right and why. Do not change the Python pipeline from here.
