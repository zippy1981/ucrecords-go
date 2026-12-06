import { AutoTokenizer, env } from "@huggingface/transformers";
import * as ort from "onnxruntime-web";
import fs from "node:fs";
env.localModelPath = "./hub/"; env.allowRemoteModels = false; env.cacheDir = "./cache";
const texts = ["bike lane", "The committee discussed the bike lane on Main Street."];
const tok = await AutoTokenizer.from_pretrained("sentence-transformers/all-MiniLM-L6-v2");
const sess = await ort.InferenceSession.create(fs.readFileSync("hub/sentence-transformers/all-MiniLM-L6-v2/onnx/model.onnx"), { executionProviders: ["wasm"] });
const out = [];
for (const t of texts) {
  const enc = tok(t, { return_tensor: true });
  const ids = enc.input_ids.data, mask = enc.attention_mask.data;
  const feeds = {
    input_ids: new ort.Tensor("int64", BigInt64Array.from(ids, BigInt), [1, ids.length]),
    attention_mask: new ort.Tensor("int64", BigInt64Array.from(mask, BigInt), [1, mask.length]),
    token_type_ids: new ort.Tensor("int64", new BigInt64Array(ids.length), [1, ids.length]),
  };
  const res = await sess.run(feeds);
  const h = res[Object.keys(res)[0]].data; const d = h.length / ids.length;
  const v = new Float32Array(d);
  let n = 0; for (let i = 0; i < ids.length; i++) { if (mask[i]) { n++; for (let j = 0; j < d; j++) v[j] += h[i*d+j]; } }
  let norm = 0; for (let j = 0; j < d; j++) { v[j] /= n; norm += v[j]*v[j]; } norm = Math.sqrt(norm);
  for (let j = 0; j < d; j++) v[j] /= norm;
  out.push(Array.from(v));
}
fs.writeFileSync("ref-vectors.json", JSON.stringify({ texts, vectors: out }));
console.log("dims", out[0].length, "tokens", texts.map(t => t.length));
