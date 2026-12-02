# Vector search without Ollama

Status: proposal. Nothing here is decided. Owner decisions are listed at the end.

## Goal

One executable that works on its own: it downloads the published database, and it runs hybrid
(keyword plus vector) search without a model server to start. Today `ucr` embeds the question
through a local Ollama server running `nomic-embed-text:v1.5`. If Ollama is missing, `ucr` falls
back to keyword search, which loses the semantic matches.

## What any plan must match

The published database stores one vector per chunk, made by `nomic-embed-text:v1.5`: 768
float32 values, with the query prefix `search_query:` and a space applied to questions. A question vector
must come from that same model and prefix, or it cannot be compared with the stored vectors.

The database also keeps a check value. The `embedding_models` table holds `canary_text` and
`canary_vector`, the vector of a fixed sentence from the model that built the database. Any
embedder can be checked against it: embed the canary sentence and compare cosine similarity. The
Python tool does this with `ucrecords verify-embeddings`. A plan that matches the canary within
the threshold (0.999 in the Python tool) makes the same vectors as the database.

Only questions need embedding at query time. The corpus is already embedded. A question is a
few dozen tokens, so one forward pass per question is cheap, even on a CPU.

## The plans

Five approaches, from the most faithful to the least. They can be combined: the first is the
default, the last is the fallback.

### 1. Run the nomic model in pure Go

Implement the nomic BERT architecture (rotary position embeddings, mean pooling) in Go, load the
`nomic-embed-text:v1.5` weights from a file, and embed the question in-process.

- **Pros**
  - Same vectors as the database, so no change to the published data or the Python pipeline.
  - The canary check proves the output matches.
  - Pure Go, so cross-compiling and the single binary are unchanged.
  - Only queries are embedded, so speed on a CPU is acceptable.
- **Cons**
  - The engineering is real: a tokenizer, the model layers, and pooling, all written by hand.
  - The weights are about 270 MB at 16-bit precision, more than the code. They must be embedded in
    the binary (about 270 MB larger, or about 140 MB if quantized to 8-bit, with a small loss of
    accuracy to check against the canary) or downloaded as a second file with a checksum.
  - Quantizing changes the vectors. The canary check must be re-run for each choice.
- **Verification:** embed the canary sentence and require a cosine of at least 0.999 against the
  stored `canary_vector`, in CI with the real weights and a stored fixture.

### 2. Link a C inference library (llama.cpp or ggml)

Use llama.cpp, which runs nomic-embed-text from GGUF, through cgo, or load a shared library at run
time with purego.

- **Pros**
  - A mature, well-tested implementation of the same model. Vectors match the canary.
  - Little of our own model code to maintain.
- **Cons**
  - cgo needs a C toolchain for each platform. The Makefile and the release workflow then build
    each target natively, and cross-compiling to Windows or macOS from Linux gets hard.
  - purego avoids cgo but needs a shared library per platform, which is a second download and a
    second trust decision.
  - Binary size and build time grow.
- **Verification:** the same canary check as plan 1.

### 3. Run a WebAssembly build of the model

Compile an embedding runtime to WebAssembly and run it with wazero, a pure-Go WebAssembly runtime,
so the host stays pure Go.

- **Pros**
  - Pure-Go host and one artifact. The WebAssembly module is sandboxed.
- **Cons**
  - No official nomic WebAssembly build exists. We would have to build and maintain one.
  - Slower than native code, perhaps several times slower, which matters less for queries.
  - The module adds the same size problem as the weights in plan 1, plus the runtime.
- **Verification:** the same canary check.

### 4. Ship a small static embedding model

Use a static (distilled) embedding model, which maps each token to a fixed vector and averages
them. Inference is a table lookup, so pure Go is trivial and the model is small, often tens of
megabytes.

- **Pros**
  - Smallest and fastest, and easy to implement in pure Go.
  - The binary can carry it, or it can be a small download.
- **Cons**
  - Its vector space is different from nomic's, so the database needs a second set of vectors
    made by the Python pipeline, stored under a new model name in `chunk_embeddings`. That grows
    the database, and the database must be rebuilt.
  - Lower retrieval quality than nomic, which the owner would have to accept or measure.
  - The canary check does not apply; a separate evaluation set would be needed.
- **Verification:** a labelled set of questions with expected passages, scored for recall, run
  against both models.

### 5. Keyword search with synonym expansion, no vectors

Expand each question with synonyms, then run keyword search. Synonyms come from a curated table
that the Python pipeline already has in progress (union-county-records #139).

- **Pros**
  - No model, no weights, no vectors. The smallest possible executable, and it always works.
  - Deterministic, so results are easy to explain and test.
- **Cons**
  - No semantic matching. A question that shares no words with the passage finds nothing.
  - The quality depends on how complete the synonym table is, and someone must maintain it.
- **Verification:** the same question set as plan 4, scored for recall.

## Recommendation

Plan 1 as the default, with plan 5 as the fallback when the weights are missing.

Plan 1 is the only plan that keeps the stored vectors valid, gives the same answers as the Python
tool, and checks itself against the canary in the database. Plan 5 is cheap and needs no
engineering, so it is a sound fallback. Plan 4 is worth measuring only if the weights are too big
to ship.

Concretely:

1. Port the nomic BERT forward pass and tokenizer to Go, with a test that matches the canary
   vector against the stored `canary_vector` to 0.999.
2. Decide how the weights arrive (owner decision 1) and check the chosen precision with the canary.
3. Keep the Ollama path. Use the in-process embedder when the weights are present, Ollama when
   the user names it, and keyword search otherwise.

## Owner decisions

1. **Weights in the binary or beside it.** Embedding about 140 to 270 MB in the executable keeps
   "one file", at the cost of a large binary. A separate download keeps the binary small, at the
   cost of a second file to fetch and check.
2. **Precision.** 16-bit matches the reference weights exactly. 8-bit halves the size, but changes
   the vectors slightly, so the canary must still pass.
3. **Exactness or quality.** Plan 1 keeps the stored vectors exact. Plan 4 would need a second
   vector set and accepts a quality trade-off.
4. **Synonyms.** Whether plan 5's table is maintained as data in the Python project, or only as a
   fallback list in this tool.

## Not proposed

- A hosted embedding API as the default. It needs a network connection and a key, and it sends
  every question to a third party. CLAUDE.md requires the default path to be free and local.
  It could be an explicit opt-in later.
