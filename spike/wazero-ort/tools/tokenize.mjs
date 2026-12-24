import { AutoTokenizer, env } from "@huggingface/transformers";
import fs from "node:fs";
env.localModelPath = "./hub/"; env.allowRemoteModels = false; env.cacheDir = "./cache";
const texts = ["bike lane", "The committee discussed the bike lane on Main Street."];
const tok = await AutoTokenizer.from_pretrained("sentence-transformers/all-MiniLM-L6-v2");
const out = texts.map(t => { const e = tok(t, { return_tensor: true }); return { text: t, input_ids: Array.from(e.input_ids.data, Number), attention_mask: Array.from(e.attention_mask.data, Number), token_type_ids: Array.from(new Array(e.input_ids.data.length).fill(0)) }; });
fs.writeFileSync("ids.json", JSON.stringify(out)); console.log(out.map(o => o.input_ids.length));
