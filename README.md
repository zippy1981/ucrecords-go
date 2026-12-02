# ucrecords-go

[![ci](https://github.com/zippy1981/ucrecords-go/actions/workflows/ci.yml/badge.svg)](https://github.com/zippy1981/ucrecords-go/actions/workflows/ci.yml) [![Lint Markdown](https://github.com/zippy1981/ucrecords-go/actions/workflows/markdown-lint.yml/badge.svg)](https://github.com/zippy1981/ucrecords-go/actions/workflows/markdown-lint.yml) [![codeql](https://github.com/zippy1981/ucrecords-go/actions/workflows/codeql.yml/badge.svg)](https://github.com/zippy1981/ucrecords-go/actions/workflows/codeql.yml) [![release](https://github.com/zippy1981/ucrecords-go/actions/workflows/release.yml/badge.svg)](https://github.com/zippy1981/ucrecords-go/actions/workflows/release.yml)

`ucr` is a read-only command line for the public records of Union County, NJ and its municipalities. It searches the published database and reports on meeting dates, with citations back to the source file and page.

It does only the read side. The Python pipeline in [union-county-records](https://github.com/zippy1981/union-county-records) collects, extracts, embeds and builds the database. `ucr` opens that database read-only, so it cannot change it, and it never creates one.

## Quick start

Build the database with the Python pipeline first. The Python pipeline writes `data/ucrecords.sqlite` in its repository. `ucr` reads `~/.ucrecords/data/ucrecords.sqlite` by default (`%USERPROFILE%\.ucrecords\data\ucrecords.sqlite` on Windows), so copy the file there or pass `--db`:

```sh
go install github.com/zippy1981/ucrecords-go/cmd/ucr@latest

ucr search "bike lane" -g cranford -l 5
ucr ask "which council members spoke on the bike lane?" -m keyword
ucr report meetings --summary
ucr governments --working
```

Vector and hybrid search need a local [Ollama](https://ollama.com) server with the pinned model:

```sh
ollama pull nomic-embed-text:v1.5
ucr ask "bike lane" -m hybrid -f table
```

## Commands

| Command | What it does |
| --- | --- |
| `ucr search <query>` | Full-text search over the page text. The query is passed to FTS5 as written, so phrases in quotes and `AND`/`OR` work. |
| `ucr ask <question>` | Cited passages for a question. `-m keyword`, `vector` or `hybrid` (default). No answer is generated. |
| `ucr report meetings` | One row per document with its meeting date, posted date and lead time. `--summary`, `--missing`, `--since`, `--until`, `--format table\|csv\|json\|markdown`, `-o FILE`. |
| `ucr governments` | The governments in `sources.yaml`, with platform and status. `--working`, `--json`. |
| `ucr version` | The build version. |

Flags can come before or after the query. `-g` takes a government id, `-l` a limit, and `-f` the output format for `ask` (`list`, `table`, `json` or `csv`). Run `ucr help` for the full list.

Each `ask` result shows the government, body, date, page range, a score, the source URL with `#page=`, the sha256 prefix and the character span.

### Settings

| Setting | Flag | Environment | Default |
| --- | --- | --- | --- |
| Database | `--db` | `UCR_DB` | `$HOME/.ucrecords/data/ucrecords.sqlite` (Windows: `%USERPROFILE%\.ucrecords\data\ucrecords.sqlite`) |
| Ollama server | `--ollama-url` | `UCR_OLLAMA_URL` | `http://127.0.0.1:11434` |
| Embedding model | `--model` | `UCR_MODEL` | `nomic-embed-text:v1.5` |
| `sources.yaml` | `--sources` | `UCR_SOURCES` | `sources.yaml` |

The defaults match the pinned values in the Python project's `config.toml`. If that file changes, pass the new values.

## Relation to the Python tool

The Python tool is the reference. On a real database build, the keyword and hybrid `ask` results and the report summary matched the Python output exactly, including scores, offsets and text. The other commands are covered by tests but have not been compared that way yet.

| Python (`ucrecords`) | Go (`ucr`) | Notes |
| --- | --- | --- |
| `search` | `search` | Same FTS5 query. |
| `ask -m keyword` | `ask -m keyword` | Same ranking and output. |
| `ask -m vector` / `hybrid` | `ask -m vector` / `hybrid` | The Go port scans the stored embeddings. The Python tool used its sqlite-vec index in the comparison above, and the rankings matched. |
| `report meetings` | `report meetings` | Same rows and summary. |
| `governments` | `governments` | Lists `sources.yaml` only. The Python tool also reports which towns have a collection adapter; that is not ported. |

Not ported, because they write or run the pipeline: `collect`, `extract`, `ocr-pdf`, `embed` (including `--status`), `serve`, `eval`, `sources`, `doctor`, `verify-embeddings` and `mcp`. Use the Python tool for these.

## Development

Go 1.26 or later.

```sh
make build    # bin/ucr
make test     # go test -race ./...
make check    # what CI runs: gofmt, go vet, tests, markdownlint
make dist     # cross-compiled binaries in dist/
```

`make hooks` installs a pre-commit hook that formats Markdown and Go. Tests use small synthetic databases (`internal/storetest`) and never touch the network or real data. The schema in `internal/storetest/schema.sql` is copied from the Python project and must stay in step with it.

Pull requests are squash-merged into `main`. The `ci` check must pass.

## License

MIT. See [LICENSE](LICENSE).
