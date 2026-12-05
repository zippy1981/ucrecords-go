---
name: parity-check
description: Compare this tool's output with the Python ucrecords tool on the same database, for keyword and hybrid ask, and the report. Use when a change touches what a command prints or ranks, or before a release.
---

# Parity check

The Python tool in the `union-county-records` repository is the reference. This check shows that a
command here gives the same answer on the same database. It only reads, so it is safe to run on a real
build.

## Inputs

- `UCR_PY_REPO`: a checkout of `union-county-records` with its `.venv` installed (`uv sync`).
- `UCR_DB`: a published database built by that tool (`ucrecords.sqlite`).
- A built binary: `make build`, which writes `bin/ucr`.

Use a scratch folder for the output files, outside the repo. The examples write to `$SCRATCH`:

```sh
export SCRATCH="${TMPDIR:-/tmp}/ucr-parity"
mkdir -p "$SCRATCH"
test -x "$UCR_PY_REPO/.venv/bin/python" && test -f "$UCR_DB" && echo inputs-ok
sha256sum "$UCR_DB" > "$SCRATCH/db.sha256"
```

The checksum file is checked again at the end, to show the database did not change.

## 1. Keyword passages

Python, from the reference checkout, in isolated mode:

```sh
cd "$UCR_PY_REPO" && .venv/bin/python -I -c '
import json, os
from pathlib import Path
from ucrecords.search import search_chunks
from ucrecords.output import record
hits = search_chunks(Path(os.environ["UCR_DB"]), "bike lane", mode="keyword", limit=5)
print(json.dumps([record(h) for h in hits], ensure_ascii=False))
' > "$SCRATCH/py-keyword.json"
```

Go, from this repo:

```sh
bin/ucr ask "bike lane" --db "$UCR_DB" -m keyword -l 5 -f json > "$SCRATCH/go-keyword.json"
```

## 2. Hybrid passages

Python needs the same query vector as Go, so it embeds the question with its own embedder. Ollama must be
running with the pinned model.

```sh
cd "$UCR_PY_REPO" && .venv/bin/python -I -c '
import json, os
from pathlib import Path
from ucrecords.config import load_config
from ucrecords.embed import OllamaEmbedder
from ucrecords.search import search_chunks
from ucrecords.output import record
cfg = load_config()
m = cfg.models["embedding"]
e = OllamaEmbedder(base_url=cfg.models["ollama_url"], model=m,
                   dimensions=int(cfg.models["embedding_dimensions"]),
                   doc_prefix=cfg.models["embedding_doc_prefix"],
                   query_prefix=cfg.models["embedding_query_prefix"])
vec = e.embed_query("bike lane")
hits = search_chunks(Path(os.environ["UCR_DB"]), "bike lane", mode="hybrid",
                     query_vec=vec, model=m, limit=5)
print(json.dumps([record(h) for h in hits], ensure_ascii=False))
' > "$SCRATCH/py-hybrid.json"
```

```sh
bin/ucr ask "bike lane" --db "$UCR_DB" -m hybrid -l 5 -f json > "$SCRATCH/go-hybrid.json"
```

## 3. Report summary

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

## 4. Compare

For passages, each pair must match on `sha256`, `page_start`, `char_start`, `char_end`, `match`, `text`,
and `score` (rounded to six places). For the summary, the two JSON documents must be equal.

```sh
python3 -I - "$SCRATCH" <<'PYEOF'
import json, os, sys
scratch = sys.argv[1]
def load(name):
    return json.load(open(os.path.join(scratch, name), encoding="utf-8"))
def same_passages(py, go):
    return len(py) == len(go) and all(
        a["sha256"] == b["sha256"] and a["page_start"] == b["page_start"]
        and (a["char_start"], a["char_end"]) == (b["char_start"], b["char_end"])
        and a["match"] == b["match"] and a["text"] == b["text"]
        and round(a["score"], 6) == round(b["score"], 6)
        for a, b in zip(py, go))
for kind in ("keyword", "hybrid"):
    py, go = load(f"py-{kind}.json"), load(f"go-{kind}.json")
    print(kind, "MATCH" if same_passages(py, go) else "DIFFERENT", len(py), len(go))
print("summary", "MATCH" if load("py-summary.json") == load("go-summary.json") else "DIFFERENT")
PYEOF
```

## 5. Confirm the database did not change

```sh
sha256sum -c "$SCRATCH/db.sha256"
```

## 6. Case and accent variants

A user-typed value must give the same result whatever its case and accents. For the government filter, compare the plain value with an upper-case and an accented form, through the Go tool, and check the results are the same as the plain form:

```sh
for g in cranford CRANFORD 'Cranford' 'Crànford'; do
  bin/ucr ask "bike lane" --db "$UCR_DB" -m keyword -g "$g" -f json | python3 -c 'import json,sys; print(len(json.load(sys.stdin)))'
done
```

Each line must print the same count as the plain form. Then run the same inputs through the Python tool. Where the Python tool gives a different answer, the difference must already be written in the README (see `docs/case-and-accents.md`, owner decision 1).

## Reporting

Report each comparison as MATCH or DIFFERENT, with the counts. For a DIFFERENT, show the first differing
passage's fields, not the whole output. A difference is a bug in this tool unless the owner has decided
otherwise. Say which side you think is right and why. Do not change the Python tool from here.
