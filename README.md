# ucrecords-go

[![ci](https://github.com/zippy1981/ucrecords-go/actions/workflows/ci.yml/badge.svg)](https://github.com/zippy1981/ucrecords-go/actions/workflows/ci.yml) [![Lint Markdown](https://github.com/zippy1981/ucrecords-go/actions/workflows/markdown-lint.yml/badge.svg)](https://github.com/zippy1981/ucrecords-go/actions/workflows/markdown-lint.yml) [![codeql](https://github.com/zippy1981/ucrecords-go/actions/workflows/codeql.yml/badge.svg)](https://github.com/zippy1981/ucrecords-go/actions/workflows/codeql.yml) [![release](https://github.com/zippy1981/ucrecords-go/actions/workflows/release.yml/badge.svg)](https://github.com/zippy1981/ucrecords-go/actions/workflows/release.yml)

`ucr` is a command line self contained search index for the public records of Union County, NJ and its municipalities. It searches a sqlite index of the published database and reports on meeting dates, with citations back to the source file and page.

The database is built by a currently private github project written in python. The sqlite file contains vectors created with `nomic-embed-text:v1.5`. If you run that model locally with [ollama](https://ollama.com/), you can do a vector search. Otherwise you are limited to hybrid search.

## Quick start

The database will install the first time you run it.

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
