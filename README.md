# ucrecords-go

[![ci](https://github.com/zippy1981/ucrecords-go/actions/workflows/ci.yml/badge.svg)](https://github.com/zippy1981/ucrecords-go/actions/workflows/ci.yml) [![codeql](https://github.com/zippy1981/ucrecords-go/actions/workflows/codeql.yml/badge.svg)](https://github.com/zippy1981/ucrecords-go/actions/workflows/codeql.yml) [![release](https://github.com/zippy1981/ucrecords-go/actions/workflows/release.yml/badge.svg)](https://github.com/zippy1981/ucrecords-go/actions/workflows/release.yml) [![scan-source](https://github.com/zippy1981/ucrecords-go/actions/workflows/scan-source.yml/badge.svg)](https://github.com/zippy1981/ucrecords-go/actions/workflows/scan-source.yml) [![scorecard](https://github.com/zippy1981/ucrecords-go/actions/workflows/scorecard.yml/badge.svg)](https://github.com/zippy1981/ucrecords-go/actions/workflows/scorecard.yml)

`ucr` is a command line self contained search index for the public records of Union County, NJ and its municipalities. It searches a sqlite index of the published database and reports on meeting dates, with citations back to the source file and page.

The database is built by a currently private github project written in python. The sqlite file contains vectors created with `nomic-embed-text:v1.5`. If you run that model locally with [ollama](https://ollama.com/), you can do a vector search. Otherwise you are limited to hybrid search.

## Install

Needs Go 1.26.12 or newer for the `go install` route (an older Go 1.26 downloads 1.26.12 itself, unless `GOTOOLCHAIN=local`). The release assets (Linux x86_64 and arm64, Windows x86_64, macOS arm64) are on the [releases page](https://github.com/zippy1981/ucrecords-go/releases), and a winget package is described in [packaging/winget](packaging/winget/README.md).

Install the `ucr` command with `go install`:

```sh
go install github.com/zippy1981/ucrecords-go/cmd/ucr@latest     # the latest version
go install github.com/zippy1981/ucrecords-go/cmd/ucr@v0.1.0     # or a release
```

This puts `ucr` in `$(go env GOPATH)/bin` (`%USERPROFILE%\go\bin` on Windows). Add that folder to your `PATH` if `ucr` is not found.

To build from a checkout instead:

```sh
git clone https://github.com/zippy1981/ucrecords-go && cd ucrecords-go
make build      # writes bin/ucr
```

### Verify a download

Each release file (the archives, which hold `ucr` and `ucr-embed`, the Claude Desktop `.mcpb` bundles, and the Windows zip) carries a
build-provenance attestation, made by this repository's release workflow. To check a file you downloaded
(you need the [GitHub CLI](https://cli.github.com)):

```sh
gh attestation verify ucr-v0.1.0-linux-x86_64.tar.gz --repo zippy1981/ucrecords-go
```

A passing check prints the workflow run and commit that built the file. A file that was changed after the
build, or that was built elsewhere, fails the check.

## Quick start

The database will install the first time you run it.

```sh
ucr update                                  # download the published database

ucr search "bike lane" -g cranford -l 5
ucr ask "which council members spoke on the bike lane?" -m keyword
ucr report meetings --summary
ucr governments --working
```

### Updating the database

`ucr update` downloads the published database and replaces the one at `--db`, or the default path. Put a checksum file next to the database, named `ucrecords.sqlite.sha256` in `sha256sum` format, and the download must match it, or the current file is kept. With no checksum file, `ucr update` warns and goes on. A download that is not a SQLite database, or not in the schema this tool reads, is refused.

```sh
ucr update --db ~/.ucrecords/data/ucrecords.sqlite --url https://ucrecords.zippysoft.us/ucrecords.sqlite
```

Vector and hybrid search need the pinned embedding model. The database stores each vector as int8 with a scale, 1,024 vectors to a row (schema version 4), and `ucr` ranks by scanning them in pure Go: no SQLite extension is loaded.

The release archives include `ucr-embed`, which runs it without a server. Keep it in the same folder as `ucr`, and download the model once:

```sh
ucr model
ucr ask "bike lane" -m hybrid -f table
```

A `ucr` from `go install` or `make build` has no `ucr-embed` beside it. Build one with `helper/ucr-embed/build.sh`, or use a local [Ollama](https://ollama.com) server:

```sh
ollama pull nomic-embed-text:v1.5
ucr ask "bike lane" -m hybrid -f table
```

## Commands

| Command | What it does |
| --- | --- |
| `ucr search <query>` | The same as `ask`, with the same options and output. |
| `ucr ask <question>` | Cited passages for a question. `-m keyword`, `vector` or `hybrid`. With no `-m`, hybrid is used when the embedding model is installed in Ollama; otherwise `ucr` says it is reverting to keyword search. No answer is generated. |
| `ucr report meetings` | Agendas and minutes, one row each, with meeting date, posted date, lead time, meeting type and meeting id. `--summary`, `--missing`, `--since`, `--until`, `--format table\|csv\|json\|markdown`, `-o FILE`. |
| `ucr governments` | The governments in the database, with type, platform, status and index page. `--working`, `--json`. |
| `ucr update` | Download the published database over the current one (see above). |
| `ucr model` | Download the embedding helper's model file, for vector and hybrid search without Ollama. |
| `ucr mcp` | Serve the database to an MCP client over stdio (see [MCP](#mcp-ai-assistants)). |
| `ucr rpc` | Answer JSON-RPC 2.0 requests, one per line, on stdin and stdout, for a web app or script (see [ucr rpc](#ucr-rpc)). Never downloads. |
| `ucr version` | The build version. |

Flags can come before or after the query. `-g` takes a government id or name (`cranford`, `Township of Cranford`), in any case and with or without accents, or a comma-separated list of them (`-g cranford,roselle-park`), `-l` a limit, `-f` the output format for `ask` and `search` (`list`, `table`, `json` or `csv`), and `-k` a document kind (repeatable: `-k minutes -k agenda`). `--since` and `--until` take meeting dates as `YYYY-MM-DD`. Filters apply before ranking. Run `ucr help` for the full list.

Each `ask` result shows the government, body, date, page range, a score, the source URL with `#page=`, the sha256 prefix and the character span.

### Settings

| Setting | Flag | Environment | Default |
| --- | --- | --- | --- |
| Database | `--db` | `UCR_DB` | `$HOME/.ucrecords/data/ucrecords.sqlite` (Windows: `%USERPROFILE%\.ucrecords\data\ucrecords.sqlite`) |
| Ollama server | `--ollama-url` | `UCR_OLLAMA_URL` | `http://127.0.0.1:11434` |
| Embedding model | `--model` | `UCR_MODEL` | `nomic-embed-text:v1.5` |
| Embedding helper | (none) | `UCR_EMBED_HELPER` | `ucr-embed` beside `ucr`, when it is there; `off` turns it off |
| Helper's model file | (none) | `UCR_EMBED_MODEL` | `$HOME/.ucrecords/models/nomic-embed-text-v1.5.f16.gguf` |
| Whole-document keyword search | `--whole-document` (`search`, `ask`) | `UCR_SEARCH_WHOLE_DOCUMENT` | on; `0`, `false`, `no` or `off` turns it off |

The defaults match the pinned values in the Python project's `config.toml`. If that file changes, pass the new values.

A question is embedded by the `ucr-embed` helper when it is installed with its model file, and by the Ollama server otherwise. A server you name with `--ollama-url` or `UCR_OLLAMA_URL` is always the one used. When neither can embed, a search with no mode asked for falls back to keyword search and says why. `ucr` starts the helper for one question and sends the text over its stdin, so the question is never on a command line. See `internal/embed/helper.go` for the protocol.

`ucr model` downloads the helper's model file (262 MB) once, from Ollama's registry, and keeps it only if its SHA-256 is the one built into `ucr`. `ucr mcp` does the same in the background the first time a search needs it: the helper is installed, no Ollama server has the model, and the database has vectors. Until the file is there, a search uses keywords and its notice says how far the download is. `ucr mcp --no-fetch` turns that off, and `ucr ask` and `ucr rpc` never download the model.

With whole-document search on (the default), keyword search ranks every page's full text, so a document is found wherever its words are, even when it has no chunks. The passage is the document's best page, cited with its page and its character span in the document text. With it off, keyword search ranks the chunks of one chunk set, as before. Vector and hybrid search always rank chunks, because the vectors belong to chunks. `ucr rpc` and `ucr mcp` read the same environment setting, so a website sets it once for every search.

## ucr rpc

`ucr rpc` answers JSON-RPC 2.0 requests with one JSON object per line: it reads a request from stdin and writes its reply to stdout, in order. It is for a process that is not an MCP client, such as a web app's CGI script, and it runs the same functions as the MCP tools.

| Method | Params | Result |
| --- | --- | --- |
| `search_passages` | the same fields as the MCP tool: `question`, `mode`, `government`, `kinds`, `since`, `until`, `limit` | the same as the MCP tool, with `mode_used`, `notice` and cited `passages` |
| `report_meetings` | `government`, `since`, `until`, `missing_posted`, `summary` | `rows` or `summary` |
| `list_governments` | `working_only` | `governments` |
| `ping` | none | `version` |

```sh
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"search_passages","params":{"question":"bike lane"}}' | ucr rpc
```

Hybrid search is the default. When no Ollama server answers, or the model is not installed, the search falls back to keyword search and the result says so in `notice`. Set `--ollama-url` (or `UCR_OLLAMA_URL`) to use vector search when Ollama is present. A request without an `id` gets no reply. Errors use the JSON-RPC codes: `-32700` parse error, `-32600` invalid request, `-32601` unknown method, `-32602` invalid params, and `-32000` when a tool fails. The command never downloads the database: a missing database is an error that says to run `ucr update`.

### Profiling ucr rpc

Set `UCR_PROFILE_DIR` to an existing directory to profile each `ucr rpc` run. Each run writes three files there, named `ucr-rpc-<UTC time>-<pid>`:

| File | Contents |
| --- | --- |
| `.cpu.pprof` | CPU profile |
| `.allocs.pprof` | heap profile: allocations and in-use memory, sampled every 64 KB |
| `.json` | wall time, CPU time, Go memory, `VmPeak`/`VmHWM` and threads from `/proc`, resource limits, and `GOMAXPROCS`, `GOGC`, `GOMEMLIMIT`, `GODEBUG` and `MALLOC_ARENA_MAX` |

The directory is never created, and the files never hold request text. Without the variable, or with a missing directory, nothing is written and the reply is the same. The profiles carry their own function names, so `go tool pprof` reads them on another machine without the binary:

```sh
go tool pprof -top ucr-rpc-*.cpu.pprof         # several runs merge into one report
go tool pprof -sample_index=alloc_space -top ucr-rpc-*.allocs.pprof
```

SQLite's own memory (`modernc.org/sqlite`) is outside the Go heap. Compare `go_memory` with `proc_status_kb` in the summary to see it.

## Claude Desktop extension (.mcpb)

The release assets include `ucrecords-<version>-<platform>.mcpb` for Linux, macOS (arm64) and Windows, a single file that Claude Desktop can install as an extension. It runs the same read-only tools as `ucr mcp` (`search_passages`, `report_meetings`, `list_governments`). To build one for your machine, run `make mcpb VERSION=0.1.0` (Linux or macOS); the file is written to `dist/`.

To install it in Claude Desktop, as its help article describes: open Settings, then Desktop app, then Extensions, then Advanced settings, then Extension Developer, and choose "Install Extension…". Select the `.mcpb` file and follow the prompts. The extension reads `~/.ucrecords/data/ucrecords.sqlite` and downloads the published database when it is not there.

The extension holds `ucr` and its embedding helper, `ucr-embed`, so vector and hybrid search need no Ollama server. The helper's model file (262 MB) is not inside: it is downloaded the first time a search needs it, to `~/.ucrecords/models`. That happens only when the database has vectors. Questions are embedded on your computer. On an Intel or AMD computer the helper needs AVX2 (2013 and later); without it, search uses Ollama or keywords. To build an extension with the helper, run `helper/ucr-embed/build.sh dist` and give `dist` to `packaging/mcpb/pack.sh` as its last argument.

Menu names can change between Claude Desktop versions.

## MCP (AI assistants)

`ucr mcp` serves the database to an MCP client over stdio, so an assistant such as Claude Code or Claude Desktop can search the public records and cite the sources. It reads the database and never generates an answer: each result is a passage or a record with its source. It downloads the published database when there is none, or when the one there is in an older schema, and `update_database` downloads it again on request. Nothing else writes to the database.

Its tools (the search result is an object: `mode_used`, `notice`, and `passages`):

| Tool | What it returns |
| --- | --- |
| `search_passages(question, mode, government, kinds, since, until, limit)` | Cited passages, the same as `ucr ask`. `mode` defaults to `hybrid`. When the default embedding model is not installed, the search uses the small run (`all-minilm`) if the database has it, and otherwise runs as `keyword`; either way the result says so in `notice`. `ucr mcp --model` names the model, and `--small-model` the fallback. An explicit `hybrid` or `vector` with no model is an error. `kinds` are document kinds (`minutes`, `agenda`, …). `since` and `until` are meeting dates. `limit` is 1 to 100, default 5. |
| `report_meetings(government, since, until, missing_posted, summary)` | Agendas and minutes with their meeting and posted dates and the days between them, as `ucr report meetings`. `summary` gives one line per government. |
| `list_governments(working_only)` | The governments in the database, with name, type, platform and status. |
| `update_database(force)` | Start a download of the published database in the background, or report the progress or outcome of one. The copy is replaced only after its checksum and schema checks pass. It refuses when the local copy was downloaded in the last hour, unless `force` is true. Calls never wait for the download, so the first call after a fresh install reports `downloading` until it finishes. |

With `--admin` it also offers `minutes_status` (the latest minutes per government and the days between the meeting and its posting) and `get_document` (one document's full record, including the source data). Both are reads. Admin mode shows more of the record, so enable it only for a client you trust.

Register it with Claude Code. Run this once, from any folder, so the database path is absolute:

```sh
claude mcp add ucrecords -- ucr mcp --db "$HOME/.ucrecords/data/ucrecords.sqlite"
claude mcp add ucrecords-admin -- ucr mcp --admin --db "$HOME/.ucrecords/data/ucrecords.sqlite"
```

On Windows, use the full path to the database, for example `C:\Users\you\.ucrecords\data\ucrecords.sqlite`, and leave out `--db` to use the default.

For Claude Desktop, add this to `claude_desktop_config.json`:

```json
{
  "mcpServers": {
    "ucrecords": {
      "command": "ucr",
      "args": ["mcp"]
    }
  }
}
```

The `ucr` command must be on the `PATH` the client sees, or give its full path. `ucr mcp` reads the database each time a tool is called, so `ucr update` takes effect without restarting the client. `search_passages` in `keyword` mode needs no Ollama server; the default `hybrid` needs Ollama with the `nomic-embed-text:v1.5` model, and falls back to keyword when it is not there.

The server fetches the published database by itself when the file is missing or in an older schema, so a fresh install needs no terminal step. The download runs in the background, starting when the server does: a tool call made before it finishes returns at once with a message that it is downloading, and the database is used once it is in place. Downloads are about 1.3 GB, so the first one can take a while; `ucr update` in a terminal shows its progress. `ucr mcp --no-fetch` turns that off, and `update_database` is then an error too; a missing database then gets an error that says to run `ucr update`. The download is written to the database path only, beside a `.bak` of the old file, and it is refused unless its checksum matches the `.sha256` file beside it (when there is one) and it is in the schema this tool reads. `add_document`, which adds a PDF to the index, is part of the Python tool and is not in this one.

## Relation to the Python pipeline

The Python project ([union-county-records](https://github.com/zippy1981/union-county-records)) collects the records and builds the database. It has no search of its own: search, ask, the RPC method the website calls, and the MCP tools are all here. Before it removed its search, the keyword and hybrid `ask` results on a real build matched this tool's exactly, including scores, offsets and text.

| Python (`ucrecords`) | Go (`ucr`) | Notes |
| --- | --- | --- |
| (none) | `search`, `ask` | Only here. Keyword search is over whole pages by default (`--whole-document`). |
| (none) | `rpc`, `mcp` | Only here. The website's CGI pages and `ucrecords eval` call `ucr rpc`. |
| `report meetings` | `report meetings` | Same rows and summary (see the `parity-check` skill). |
| `governments` | `governments` | Lists the governments in the database. The Python tool also reports which towns have a collection adapter; that is not ported. |

Only in this tool: `update` (download the published database, with checksum checks).

Not ported, because they write or run the pipeline: `collect`, `extract`, `ocr-pdf`, `embed` (including `--status`), `serve`, `eval`, `sources`, `doctor` and `verify-embeddings`. Use the Python tool for these.

## Development

Go 1.26.12 or later.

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
