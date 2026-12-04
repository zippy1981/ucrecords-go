#!/bin/sh
# Downloads the files the spike needs into the current folder:
#   ort-wasm-simd.wasm   ONNX Runtime 1.17.1 single-threaded build (from the onnxruntime-web npm package)
#   model.onnx           all-MiniLM-L6-v2 (sentence-transformers, Apache-2.0), a copy for the host
#   hub/sentence-transformers/all-MiniLM-L6-v2/   the same model's tokenizer and model, for the Node tools
set -eu
work=$(mktemp -d)
(cd "$work" && npm pack onnxruntime-web@1.17.1 >/dev/null && tar xzf onnxruntime-web-1.17.1.tgz)
cp "$work/package/dist/ort-wasm-simd.wasm" ./ort-wasm-simd.wasm
rm -rf "$work"
hub=hub/sentence-transformers/all-MiniLM-L6-v2
mkdir -p "$hub/onnx"
base=https://huggingface.co/sentence-transformers/all-MiniLM-L6-v2/resolve/main
curl -fsSL -o "$hub/onnx/model.onnx" "$base/onnx/model.onnx"
curl -fsSL -o "$hub/tokenizer.json" "$base/tokenizer.json"
curl -fsSL -o "$hub/tokenizer_config.json" "$base/tokenizer_config.json"
curl -fsSL -o "$hub/config.json" "$base/config.json"
cp "$hub/onnx/model.onnx" model.onnx
echo "fetched ort-wasm-simd.wasm, model.onnx and the tokenizer into $(pwd)"
