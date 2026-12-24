# Spike: all-MiniLM-L6-v2 inside a Go program, via WebAssembly and wazero

Question: can `ucr` embed a query with the small model without a server, as a single pure-Go binary?
This spike answers it for the runtime and the model. It is not part of the `ucr` binary.

## Result

| Check | Result |
| --- | --- |
| The model runs in wazero | Yes. Vectors match the Node reference: cosine 1.0000000, max difference 2e-8 (short text) and 6e-8 (164 tokens). |
| The Node reference matches Ollama's `all-minilm` | Yes: cosine 0.99998 or better on the same texts. |
| Speed, query-length text (12 tokens) | About 41 embeddings a second, roughly 25 ms per query. Fine for a query. |
| Speed, chunk-length text (164 tokens) | About 2.9 a second with the SIMD build. Ollama does about 16.6 chunks a second on the NUC, so a full index build in wazero would take about 14 hours instead of 2.4. Not a build path. |
| Binary size | The runtime module is about 10 MB. The model is 90 MB (fp32); a quantised model would be smaller. |
| Dependency | `github.com/tetratelabs/wazero` v1.12.0, pure Go, no cgo. |

Recommendation: use the WebAssembly path for the **query** only, in `ucr`. The index stays built by
the Python pipeline with Ollama. Keep Ollama as the default for queries when it is running, as the
plan says, and use wazero when it is not.

## What it took

ONNX Runtime's threaded WebAssembly build cannot run in wazero, because it needs shared memory.
The single-threaded build of ONNX Runtime 1.17.1 (`ort-wasm-simd.wasm`) can. Running it needed:

1. The imports, by name, from the module's own import section (`importNames`). Names are
   specific to the build. The host must not assume them.
2. `emscripten_memcpy_big` (import `I`) must really copy. A no-op stub lets the runtime read
   garbage, which showed up as "Invalid model" errors.
3. `emscripten_resize_heap` (import `s`) must grow the module's memory.
4. Import `k` must return 1. Returning 0 made the run abort inside the runtime. The meaning of `k`
   is not documented here; it is a finding of the spike, and the value is a property of this build.
5. The C API is driven the way onnxruntime-web's glue does it (`host/main.go`). The export names
   were read from the glue (`_OrtInit` is export `M`, and so on); they are specific to 1.17.1.

Things that were not the problem: the model bytes (checked back from memory), the tokenizer
(ids come from transformers.js in `tools/tokenize.mjs`), and the session options.

## Not done

- **Tokenizer in Go.** The spike takes token ids from Node. A WordPiece tokenizer in Go would be
  the next piece; its output must match `tokenizer.json` exactly, and should be tested against the
  Node ids for a set of texts.
- **Quantised model.** Speed would improve; quality would need the relevance set to check.
- **Threads.** The single-threaded build is the only one wazero can run.

## Reproduce

```sh
cd spike/wazero-ort/tools
npm install                     # ONNX Runtime Web 1.22 and transformers.js, for the reference
sh fetch.sh                     # ort-wasm-simd.wasm (1.17.1) and the MiniLM model, into this folder
node tokenize.mjs               # ids.json
node reference.mjs              # reference vectors (ref-vectors.json)
cd ../../.. && go run ./spike/wazero-ort/host -wasm spike/wazero-ort/tools/ort-wasm-simd.wasm \
    -model spike/wazero-ort/tools/model.onnx -ids spike/wazero-ort/tools/ids.json \
    -ref spike/wazero-ort/tools/ref-vectors.json -bench 30
```

`fetch.sh` writes the model and tokenizer under `tools/hub/`, where the Node tools read them.
