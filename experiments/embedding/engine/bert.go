package engine

import (
	"fmt"
	"math"
	"runtime"
	"sync"
)

// Encoder runs the all-MiniLM-L6-v2 forward pass on the CPU, in float32.
type Encoder struct {
	Tok      *Tokenizer
	dim      int
	heads    int
	maxLen   int
	tokEmb   []float32 // [vocab][dim]
	posEmb   []float32 // [maxLen][dim]
	typeEmb  []float32 // [2][dim]: token type 0 is used
	embNormW []float32
	embNormB []float32
	layers   []layer
}

type layer struct {
	q, k, v      linear
	attnOut      linear
	attnNormW    []float32
	attnNormB    []float32
	ffnUp, ffnDn linear
	outNormW     []float32
	outNormB     []float32
}

// linear is y = W x + b with W stored as out rows of in columns.
type linear struct {
	w, b    []float32
	in, out int
}

// NewEncoder assembles the encoder from a GGUF file's tensors and metadata.
func NewEncoder(g *GGUF) (*Encoder, error) {
	get := func(name string) (*Tensor, error) {
		t, ok := g.Tensors[name]
		if !ok {
			return nil, fmt.Errorf("tensor %s is missing", name)
		}
		return t, nil
	}
	intMeta := func(key string) (int, error) {
		switch v := g.Meta[key].(type) {
		case uint32:
			return int(v), nil
		case int32:
			return int(v), nil
		case uint64:
			return int(v), nil
		}
		return 0, fmt.Errorf("metadata %s is missing", key)
	}
	dim, err := intMeta("bert.embedding_length")
	if err != nil {
		return nil, err
	}
	heads, err := intMeta("bert.attention.head_count")
	if err != nil {
		return nil, err
	}
	blocks, err := intMeta("bert.block_count")
	if err != nil {
		return nil, err
	}
	maxLen, err := intMeta("bert.context_length")
	if err != nil {
		return nil, err
	}
	rawTokens, ok := g.Meta["tokenizer.ggml.tokens"].([]any)
	if !ok {
		return nil, fmt.Errorf("tokenizer.ggml.tokens is missing")
	}
	tokens := make([]string, len(rawTokens))
	for i, v := range rawTokens {
		tokens[i], _ = v.(string)
	}
	special := func(key string) int32 {
		switch v := g.Meta[key].(type) {
		case uint32:
			return int32(v)
		}
		return -1
	}
	e := &Encoder{
		Tok:    NewTokenizer(tokens, special("tokenizer.ggml.bos_token_id"), special("tokenizer.ggml.eos_token_id"), special("tokenizer.ggml.unknown_token_id")),
		dim:    dim,
		heads:  heads,
		maxLen: maxLen,
	}
	load := func(name string) ([]float32, error) {
		t, err := get(name)
		if err != nil {
			return nil, err
		}
		return t.Data, nil
	}
	if e.tokEmb, err = load("token_embd.weight"); err != nil {
		return nil, err
	}
	if e.posEmb, err = load("position_embd.weight"); err != nil {
		return nil, err
	}
	if e.typeEmb, err = load("token_types.weight"); err != nil {
		return nil, err
	}
	if e.embNormW, err = load("token_embd_norm.weight"); err != nil {
		return nil, err
	}
	if e.embNormB, err = load("token_embd_norm.bias"); err != nil {
		return nil, err
	}
	for i := 0; i < blocks; i++ {
		p := func(s string) string { return fmt.Sprintf("blk.%d.%s", i, s) }
		var l layer
		if l.q, err = loadLinear(g, p("attn_q")); err != nil {
			return nil, err
		}
		if l.k, err = loadLinear(g, p("attn_k")); err != nil {
			return nil, err
		}
		if l.v, err = loadLinear(g, p("attn_v")); err != nil {
			return nil, err
		}
		if l.attnOut, err = loadLinear(g, p("attn_output")); err != nil {
			return nil, err
		}
		if l.attnNormW, err = load(p("attn_output_norm.weight")); err != nil {
			return nil, err
		}
		if l.attnNormB, err = load(p("attn_output_norm.bias")); err != nil {
			return nil, err
		}
		if l.ffnUp, err = loadLinear(g, p("ffn_up")); err != nil {
			return nil, err
		}
		if l.ffnDn, err = loadLinear(g, p("ffn_down")); err != nil {
			return nil, err
		}
		if l.outNormW, err = load(p("layer_output_norm.weight")); err != nil {
			return nil, err
		}
		if l.outNormB, err = load(p("layer_output_norm.bias")); err != nil {
			return nil, err
		}
		e.layers = append(e.layers, l)
	}
	return e, nil
}

func loadLinear(g *GGUF, prefix string) (linear, error) {
	w, ok := g.Tensors[prefix+".weight"]
	if !ok {
		return linear{}, fmt.Errorf("tensor %s.weight is missing", prefix)
	}
	b, ok := g.Tensors[prefix+".bias"]
	if !ok {
		return linear{}, fmt.Errorf("tensor %s.bias is missing", prefix)
	}
	return linear{w: w.Data, b: b.Data, in: w.Dims[0], out: w.Dims[1]}, nil
}

// Embed returns the L2-normalised mean-pooled embedding of text, as the model's sentence pipeline
// produces it (mean over all tokens, [CLS] and [SEP] included).
func (e *Encoder) Embed(text string) []float32 {
	ids := e.Tok.Encode(text, e.maxLen)
	n := len(ids)
	d := e.dim
	x := make([]float32, n*d)
	for p, id := range ids {
		row := x[p*d : (p+1)*d]
		te := e.tokEmb[int(id)*d : int(id)*d+d]
		pe := e.posEmb[p*d : p*d+d]
		ty := e.typeEmb[0:d]
		for i := range row {
			row[i] = te[i] + pe[i] + ty[i]
		}
		layerNorm(row, e.embNormW, e.embNormB)
	}
	for li := range e.layers {
		x = e.block(&e.layers[li], x, n)
	}
	out := make([]float32, d)
	for p := 0; p < n; p++ {
		for i := 0; i < d; i++ {
			out[i] += x[p*d+i]
		}
	}
	inv := 1 / float32(n)
	var norm float64
	for i := range out {
		out[i] *= inv
		norm += float64(out[i]) * float64(out[i])
	}
	scale := float32(1 / math.Sqrt(norm))
	for i := range out {
		out[i] *= scale
	}
	return out
}

// block runs one transformer layer (post-normalisation, as BERT is).
func (e *Encoder) block(l *layer, x []float32, n int) []float32 {
	d := e.dim
	q := l.q.apply(x, n)
	k := l.k.apply(x, n)
	v := l.v.apply(x, n)

	headDim := d / e.heads
	ctx := make([]float32, n*d)
	scale := float32(1 / math.Sqrt(float64(headDim)))
	scores := make([]float32, n)
	for h := 0; h < e.heads; h++ {
		off := h * headDim
		for i := 0; i < n; i++ {
			qi := q[i*d+off : i*d+off+headDim]
			maxS := float32(math.Inf(-1))
			for j := 0; j < n; j++ {
				kj := k[j*d+off : j*d+off+headDim]
				var s float32
				for t := range qi {
					s += qi[t] * kj[t]
				}
				s *= scale
				scores[j] = s
				if s > maxS {
					maxS = s
				}
			}
			var sum float32
			for j := range scores {
				scores[j] = float32(math.Exp(float64(scores[j] - maxS)))
				sum += scores[j]
			}
			out := ctx[i*d+off : i*d+off+headDim]
			for j := 0; j < n; j++ {
				w := scores[j] / sum
				vj := v[j*d+off : j*d+off+headDim]
				for t := range out {
					out[t] += w * vj[t]
				}
			}
		}
	}

	attn := l.attnOut.apply(ctx, n)
	for i := range attn {
		attn[i] += x[i]
	}
	for p := 0; p < n; p++ {
		layerNorm(attn[p*d:(p+1)*d], l.attnNormW, l.attnNormB)
	}

	ff := l.ffnUp.apply(attn, n)
	for i := range ff {
		ff[i] = gelu(ff[i])
	}
	out := l.ffnDn.apply(ff, n)
	for i := range out {
		out[i] += attn[i]
	}
	for p := 0; p < n; p++ {
		layerNorm(out[p*d:(p+1)*d], l.outNormW, l.outNormB)
	}
	return out
}

// apply computes y = x W^T + b for n rows of x. Rows are split across the CPUs.
func (l linear) apply(x []float32, n int) []float32 {
	y := make([]float32, n*l.out)
	workers := runtime.NumCPU()
	if n < 8 || workers < 2 {
		workers = 1
	}
	var wg sync.WaitGroup
	chunk := (n + workers - 1) / workers
	for start := 0; start < n; start += chunk {
		end := min(start+chunk, n)
		wg.Add(1)
		go func(start, end int) {
			defer wg.Done()
			for p := start; p < end; p++ {
				xi := x[p*l.in : (p+1)*l.in]
				yo := y[p*l.out : (p+1)*l.out]
				for o := 0; o < l.out; o++ {
					yo[o] = l.b[o] + dot(l.w[o*l.in:(o+1)*l.in], xi)
				}
			}
		}(start, end)
	}
	wg.Wait()
	return y
}

// dot is the inner product of two equal-length slices, unrolled four ways.
func dot(a, b []float32) float32 {
	var s0, s1, s2, s3 float32
	i := 0
	for ; i+4 <= len(a); i += 4 {
		s0 += a[i] * b[i]
		s1 += a[i+1] * b[i+1]
		s2 += a[i+2] * b[i+2]
		s3 += a[i+3] * b[i+3]
	}
	for ; i < len(a); i++ {
		s0 += a[i] * b[i]
	}
	return s0 + s1 + s2 + s3
}

func layerNorm(x, w, b []float32) {
	var mean float64
	for _, v := range x {
		mean += float64(v)
	}
	mean /= float64(len(x))
	var varc float64
	for _, v := range x {
		d := float64(v) - mean
		varc += d * d
	}
	varc /= float64(len(x))
	inv := 1 / math.Sqrt(varc+1e-12)
	for i, v := range x {
		x[i] = float32((float64(v)-mean)*inv)*w[i] + b[i]
	}
}

// GELUMode selects the activation: "erf" is the exact form BERT defines, "tanh" is the
// approximation llama.cpp uses. An experiment switch; see the report.
var GELUMode = "erf"

func gelu(x float32) float32 {
	if GELUMode == "tanh" {
		xf := float64(x)
		return float32(0.5 * xf * (1 + math.Tanh(math.Sqrt(2/math.Pi)*(xf+0.044715*xf*xf*xf))))
	}
	return float32(0.5 * float64(x) * (1 + math.Erf(float64(x)/math.Sqrt2)))
}
