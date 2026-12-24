# ucr-embed

A small C++ program around [llama.cpp](https://github.com/ggml-org/llama.cpp) that turns a question into a vector, so that `ucr` can do vector and hybrid search without an Ollama server. `ucr` starts it for one question and talks to it over stdin and stdout. The protocol is in `internal/embed/helper.go`.

It is a separate program because the website host limits each process to 1 GiB of address space, and `ucr` with the model inside does not fit. `ucr` itself stays pure Go: `go build` and `make check` need no C++ compiler.

## Build

```sh
helper/ucr-embed/build.sh dist
```

This needs git, CMake and a C++ compiler. It fetches the llama.cpp commit named in `llama.cpp.version`. The Linux build is static, and needs the static C and C++ libraries (`glibc-static` and `libstdc++-static` on Red Hat systems). On x86-64 the program needs AVX2, and says so on a processor without it.

## Try it

```sh
echo '{"text":"search_query: bike lane"}' | dist/ucr-embed --model nomic-embed-text-v1.5.f16.gguf
```

`--threads N` uses more than one thread. The default is one, because the website host limits the threads of the whole account.

## Changing llama.cpp

The stored vectors came from Ollama. A llama.cpp release that changes the tokenizer or the pooling would rank passages wrongly without any error. After changing `llama.cpp.version`, compare the vectors with the ones Ollama made:

```sh
UCR_EMBED_TEST_HELPER=$PWD/dist/ucr-embed UCR_EMBED_TEST_MODEL=/path/to/model.gguf \
  go test -v -run RealHelper ./internal/embed
```

CI does this on every platform when `helper/` or `internal/embed/` changes.
