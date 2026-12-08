# Embedding engine for search: experiments and what to package

Status: measured on one machine, with the numbers below. Two questions remain open (see the end).

## The question

The published database holds vectors for passages. A search that matches meaning needs the same model
to embed the query. Today that model runs in Ollama (`nomic-embed-text:v1.5` for the `nomic-1200` chunk
set; `all-minilm` for the `minilm-256` set). The mcpb extension cannot assume Ollama is installed. This
study asks which search method to package with the extension, what to store the vectors in, and what the
load looks like.

## Setup

- **Data:** the local `union-county-records/data/ucrecords.sqlite` (1.75 GB, 282,876 chunks). Read-only.
  Chunk sets: `minilm-256` (168,388 chunks, about 680 characters each, fully embedded with `all-minilm`,
  384 dimensions) and `nomic-1200` (114,488 chunks, about 1,170 characters each, 67,299 embedded with
  nomic, 768 dimensions).
- **Machine:** 4 cores, 15 GB RAM, Intel Iris Plus 640 integrated GPU (Ollama runs it on Vulkan). About
  2 GB of RAM was free and another `ucrecords embed` job was running, so absolute latencies are
  pessimistic. Relative comparisons hold; compare numbers within this document only.
- **Code:** `experiments/embedding/` (branch `embedding-experiments`). Nothing from `data/` is written
  to the repository. Output is numbers only; no passage text is printed.

## Held-out queries

No labelled relevance judgements exist. Two query sets were built from sampled chunks, with the source
document as the answer key (document-level recall at 10):

- **Lexical set** (`mkkeyq`): four distinctive content words from each chunk, 150 per chunk set. This
  measures word matching. It does not measure meaning, so it favours keyword search by design.
- **Meaning set:** not built yet. The plan was a question per chunk, written by a local model
  (`mkqueries`, qwen3.5:4b through Ollama). It was stopped because the embed job shares the Ollama
  server, and loading a second model would have evicted the model that job uses.

## Experiment 1: keyword search (FTS5, BM25)

Baseline. No model, no vectors. Porter stemming and unicode61 folding, as the index is built.

| Chunk set | Queries | Doc recall@10 | MRR@10 | p50 | p95 |
| --- | --- | --- | --- | --- | --- |
| minilm-256 | 150 | 0.840 | 0.626 | 303 ms | 667 ms |
| nomic-1200 | 150 | 0.813 | 0.551 | 334 ms | 748 ms |

Latency includes the query on an idle-ish machine with the database not fully in the page cache.

## Experiment 2 and 3: dense search through Ollama (not run)

Ollama embeds the query, and the engine scores it against the stored vectors. Not run: the embed job
uses the same Ollama server, and a model swap would slow that job and corrupt the timings. The meaning
set is needed before comparing these with keyword search. Keyword results above show what the lexical
set rewards.

## Experiment 4: a pure-Go encoder for all-MiniLM-L6-v2

`experiments/embedding/engine` reads the Ollama GGUF file (46 MB, F16) with no cgo, and runs the BERT
forward pass in float32 with a WordPiece tokenizer. Findings from building it:

- The GGUF vocabulary writes word-initial pieces with a `▁` prefix, not BERT's `##` on the others. The
  first tokenizer attempt mapped most words to `[UNK]`. Fixed.
- Parity against the stored vectors (the chunk vectors were made by Ollama from each chunk's text):

  | Sample | Chunks | Median cosine | Share below 0.999 |
  | --- | --- | --- | --- |
  | ordered by id, 40 | 40 | 0.982 | 27 of 40 (a contiguous block at 0.82–0.90) |
  | first 300 by id | 300 | 0.991 (of the first 102 below 0.999) | about one third |
  | first 20 by id | 20 | 0.996 | — |

  Ruled out: the GELU form (exact and tanh give the same median, 0.99627), and punctuation handling
  (splitting every punctuation mark is closer than splitting only sentence punctuation: median 0.97
  against 0.98–0.99). Not ruled out: the stored text differing from the text embedded, or llama.cpp's
  tokenizer differing on some strings. The cause is open.
- Query encoding (about 15 tokens): p50 170 ms on one worker; 10.7 queries/s with four workers
  (p50 358 ms). Adequate for interactive search. Chunk encoding (about 150 tokens) is 1.5 to 3 s, so
  bulk re-embedding in pure Go is not practical; keep the stored vectors.

## Experiment 5: what the engine changes, and storage

Reference query: the stored vector of a chunk. Candidate query: the Go encoder run on the same chunk
text. Both search all 168,388 `all-minilm` vectors by brute force. 60 queries.

| Measure | Result |
| --- | --- |
| Top-10 overlap, Go encoder vs stored vector | 0.855 |
| Top-10 overlap, int8 vectors vs float32 (same query) | 0.978 |
| Storage, float32 | 246 MB |
| Storage, int8 with a scale per vector | 62 MB |
| Brute-force scan, float32 in memory | 136 ms per query |
| Brute-force scan, int8 in memory | 142 ms per query (no gain in Go without SIMD) |
| Current vector path (`search.Passages`, mode vector, SQLite scan per query) | 1.95 s p50, 2.5 s max |

The source chunk appears in the top 10 for every query, for all three paths. That is trivially true
here, so the overlap column is the figure to read.

## Load

| Path | Setting | Result |
| --- | --- | --- |
| Keyword search through `search.Passages` | 8 workers, 6-term queries, 120 queries | 0 errors; 1.1 queries/s; p50 6.9 s |
| Keyword search | 8 workers, 40-term queries, 40 queries | 0 errors; 0.5 queries/s; p50 16.5 s |
| Pure-Go encoder, query | 1 worker, 60 queries | 5.9 queries/s; p50 170 ms |
| Pure-Go encoder, query | 4 workers, 120 queries | 10.7 queries/s; p50 358 ms |
| Vector search, current path | 1 query at a time | p50 1.95 s |

The keyword "out of memory (7)" reported from the web server did not reproduce here (see issue #39).
Long keyword queries are slow under concurrency, and that is the most likely part of the cause.

## Recommendation

1. **Ship keyword search in the extension.** It needs no model and no server. It is the only method
   measured end to end on this database.
2. **For meaning search in the extension, package the pure-Go all-MiniLM encoder with the int8 vector
   store, loaded into memory once at server start.** Measured: query embedding 170 ms, a scan of
   168,388 vectors in 136 ms, and 62 MB of vectors. The vector path then stops reading SQLite per query,
   which the measurements show is the dominant cost (1.95 s today). Keep the stored model name in the
   database, so the server refuses a mismatch.
3. **Do not package nomic.** It is 137 million parameters (about 270 MB at F16, 550 MB at F32) and its
   architecture needs rotary embeddings and SwiGLU, so a pure-Go port is a larger project. It is also
   only 59% embedded. Keep it as an optional path through a local Ollama server, as today.
4. **Cache the vectors, do not change the storage format yet.** int8 with a per-vector scale keeps 97.8%
   of the top-10 results. Storing float32 on disk and loading it is simpler and costs 246 MB of RAM.
5. **For the website,** the same Go encoder could compile to WebAssembly, since it uses only the standard
   library and `golang.org/x/text`. This is not tested.

## Meaning-based queries (run on the current database)

The database changed after the earlier measurements: the embed job finished, so both models now cover
their full chunk sets (all-MiniLM 284,512 chunks, nomic 114,488). Earlier figures in this document that
give 168,388 MiniLM vectors or 59% nomic coverage describe the older snapshot. The numbers below are on
the current one.

Query set: 100 queries per chunk set, written by `lfm3:1.7b` from a 600-character excerpt of each
sampled chunk ("write a question a resident might type"). The source document is the answer key.
Limits: the model reuses some words from the excerpt, so keyword search is favoured; 100 queries give a
standard error of about 5 points.

| Chunk set | Method | Doc recall@10 | MRR@10 | Latency p50 | Query embedding p50 |
| --- | --- | --- | --- | --- | --- |
| minilm-256 | keyword (FTS5) | 0.570 | 0.328 | 1.17 s | — |
| minilm-256 | dense, all-MiniLM via Ollama | 0.410 | 0.218 | 161 ms | 23 ms |
| minilm-256 | dense, pure-Go encoder | 0.400 | 0.211 | 256 ms | 116 ms |
| minilm-256 | hybrid (RRF, k = 60) | 0.540 | 0.346 | 1.32 s | 23 ms |
| nomic-1200 | keyword (FTS5) | 0.480 | 0.281 | 674 ms | — |
| nomic-1200 | dense, nomic via Ollama | 0.450 | 0.259 | 213 ms | 85 ms |
| nomic-1200 | hybrid (RRF, k = 60) | 0.560 | 0.324 | 893 ms | 83 ms |

Reading the table:

- Dense search alone is weaker than keyword search for both models, on these queries.
- Hybrid is the best of the three on the nomic set (0.56 against 0.48 for keyword), but on the MiniLM
  set it is not better than keyword (0.54 against 0.57). The gain is within the margin of error.
- The pure-Go encoder matches Ollama's all-MiniLM (0.400 against 0.410), so it can stand in for the
  model, as far as this test can show.
- Keyword queries with many natural-language words (an OR of every word) take about one second on the
  current database. That cost, not the model, dominates the hybrid latency.

## Open questions

- **Meaning-based quality, with a fair query set.** The queries above reuse words from the excerpt. A
  set judged by people, or written without the excerpt's words, would give a truer comparison. At 100
  queries, differences under about 10 points are not reliable.
- **Parity gap.** About a third of chunks differ from the stored vector by more than 0.1% in cosine. The
  cause is not identified: check whether stored `chunk_text` changed after embedding (the address
  rescrub is one such change), and compare the tokenizer with llama.cpp's on the affected chunks.
- **Load on the target machine.** These numbers come from a shared 4-core machine with 2 GB free. Repeat
  the load test on a laptop-class machine, including the Windows machine the extension runs on.
