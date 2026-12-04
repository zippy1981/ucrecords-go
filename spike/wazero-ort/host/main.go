// Command host runs all-MiniLM-L6-v2 inside a Go program, using ONNX Runtime's WebAssembly build
// hosted by wazero. It is a spike, not part of the ucr binary.
//
// The module is the single-threaded ONNX Runtime 1.17.1 build (ort-wasm-simd.wasm or ort-wasm.wasm),
// from the onnxruntime-web npm package. The host supplies the functions the module imports,
// drives the C API the way onnxruntime-web's glue does, and prints how close each vector is to a
// reference vector computed by the same runtime in Node (tools/reference.mjs).
//
//	go run ./spike/wazero-ort/host -wasm ort-wasm-simd.wasm -model model.onnx \
//	    -ids ids.json -ref ref.json [-bench 100]
package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

// The module's C API, by the export names the 1.17.1 glue maps to (see the spike README).
const (
	expInit           = "M"  // _OrtInit(numThreads, logLevel)
	expLastError      = "N"  // _OrtGetLastError(&code, &message)
	expSessionOptions = "O"  // _OrtCreateSessionOptions(...)
	expCreateSession  = "T"  // _OrtCreateSession(model, length, options)
	expInOutCount     = "V"  // _OrtGetInputOutputCount(session, &in, &out)
	expInputName      = "W"  // _OrtGetInputName(session, i)
	expOutputName     = "X"  // _OrtGetOutputName(session, i)
	expCreateTensor   = "Z"  // _OrtCreateTensor(type, data, bytes, dims, rank, location)
	expRunOptions     = "aa" // _OrtCreateRunOptions(severity, verbosity, terminate, tag)
	expRun            = "ja" // _OrtRun(session, inNames, inTensors, inCount, outNames, outCount, outs, opts)
	expTensorData     = "_"  // _OrtGetTensorData(tensor, &type, &data, &dims, &rank)
	expMalloc         = "ma" // malloc
	expCtors          = "L"  // __wasm_call_ctors
)

// Import names of the module that need behaviour. Every other import is a no-op returning zero.
// The names are those of the 1.17.1 single-threaded build.
const (
	impCopy   = "I" // emscripten_memcpy_big(dest, src, count)
	impThrow  = "a" // __cxa_throw: a C++ exception the host must not hide
	impGrow   = "s" // emscripten_resize_heap(requested) -> ok
	impOneNow = "k" // reports one (the runtime needs this to run; see README)
)

type ortIDs struct {
	Text          string  `json:"text"`
	InputIDs      []int64 `json:"input_ids"`
	AttentionMask []int64 `json:"attention_mask"`
	TokenTypeIDs  []int64 `json:"token_type_ids"`
}

type runtime struct {
	ctx context.Context
	mod api.Module
}

func (r *runtime) call(name string, args ...uint64) uint64 {
	f := r.mod.ExportedFunction(name)
	if f == nil {
		panic("missing export " + name)
	}
	res, err := f.Call(r.ctx, args...)
	if err != nil {
		panic(fmt.Sprintf("%s: %v", name, err))
	}
	if len(res) == 0 {
		return 0
	}
	return res[0]
}

func (r *runtime) malloc(n int) uint32 { return uint32(r.call(expMalloc, uint64(n))) }

func (r *runtime) write(p uint32, b []byte) {
	if !r.mod.Memory().Write(p, b) {
		panic("write out of range")
	}
}

func (r *runtime) read(p, n uint32) []byte {
	b, ok := r.mod.Memory().Read(p, n)
	if !ok {
		panic("read out of range")
	}
	return b
}

func (r *runtime) read32(p uint32) uint32 { return binary.LittleEndian.Uint32(r.read(p, 4)) }

func (r *runtime) cstring(p uint32) string {
	var out []byte
	for i := uint32(0); ; i++ {
		b := r.read(p+i, 1)
		if b[0] == 0 {
			break
		}
		out = append(out, b[0])
	}
	return string(out)
}

func (r *runtime) newCString(s string) uint32 {
	p := r.malloc(len(s) + 1)
	r.write(p, append([]byte(s), 0))
	return p
}

func (r *runtime) lastError() string {
	code, msg := r.malloc(4), r.malloc(4)
	r.call(expLastError, uint64(code), uint64(msg))
	return fmt.Sprintf("ORT error %d: %s", r.read32(code), r.cstring(r.read32(msg)))
}

func u32s(vals ...uint32) []byte {
	out := make([]byte, 4*len(vals))
	for i, v := range vals {
		binary.LittleEndian.PutUint32(out[4*i:], v)
	}
	return out
}

// importNames returns the module's imported function names, in import order, from its binary.
func importNames(wasm []byte) []string {
	uleb := func(i int) (uint64, int) {
		var r uint64
		var s uint
		for {
			x := wasm[i]
			i++
			r |= uint64(x&0x7f) << s
			s += 7
			if x&0x80 == 0 {
				return r, i
			}
		}
	}
	var names []string
	for i := 8; i < len(wasm); {
		id := wasm[i]
		i++
		size, j := uleb(i)
		end := j + int(size)
		if id == 2 {
			n, k := uleb(j)
			for ; n > 0; n-- {
				ml, k2 := uleb(k)
				k = k2 + int(ml)
				nl, k3 := uleb(k)
				name := string(wasm[k3 : k3+int(nl)])
				k = k3 + int(nl)
				kind := wasm[k]
				k++
				switch kind {
				case 0:
					_, k = uleb(k)
					names = append(names, name)
				case 1:
					k++
					flags := wasm[k]
					k++
					_, k = uleb(k)
					_ = flags
				case 2:
					flags := wasm[k]
					k++
					_, k = uleb(k)
					if flags&1 != 0 {
						_, k = uleb(k)
					}
				case 3:
					k += 2
				}
			}
			return names
		}
		i = end
	}
	return names
}

// hostFunction is the behaviour of one import.
func hostFunction(name string, count *int) api.GoModuleFunc {
	return func(ctx context.Context, m api.Module, stack []uint64) {
		switch name {
		case impCopy:
			dst, src, n := uint32(stack[0]), uint32(stack[1]), uint32(stack[2])
			data, ok := m.Memory().Read(src, n)
			if !ok || !m.Memory().Write(dst, data) {
				panic("memcpy out of range")
			}
		case impThrow:
			panic("a C++ exception was thrown inside the runtime")
		case impGrow:
			want := uint32(stack[0])
			pages := (want - m.Memory().Size() + 65535) / 65536
			if _, ok := m.Memory().Grow(pages); ok {
				stack[0] = 1
			} else {
				stack[0] = 0
			}
		case impOneNow:
			stack[0] = 1
		default:
			*count++
			for i := range stack {
				stack[i] = 0
			}
		}
	}
}

func main() {
	wasmPath := flag.String("wasm", "ort-wasm-simd.wasm", "the ONNX Runtime 1.17.1 single-threaded module")
	modelPath := flag.String("model", "model.onnx", "all-MiniLM-L6-v2 ONNX model")
	idsPath := flag.String("ids", "ids.json", "tokenised texts from tools/tokenize.mjs")
	refPath := flag.String("ref", "ref.json", "reference vectors from tools/reference.mjs")
	bench := flag.Int("bench", 0, "also time this many embeddings of the last text")
	flag.Parse()

	ctx := context.Background()
	wasm := mustRead(*wasmPath)
	rt := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfig())
	defer rt.Close(ctx)
	compiled, err := rt.CompileModule(ctx, wasm)
	must(err)

	var stubbed int
	host := rt.NewHostModuleBuilder("a")
	for i, name := range importNames(wasm) {
		def := compiled.ImportedFunctions()[i]
		host.NewFunctionBuilder().WithGoModuleFunction(hostFunction(name, &stubbed), def.ParamTypes(), def.ResultTypes()).Export(name)
	}
	_, err = host.Instantiate(ctx)
	must(err)
	mod, err := rt.InstantiateModule(ctx, compiled, wazero.NewModuleConfig())
	must(err)
	r := &runtime{ctx: ctx, mod: mod}

	if f := mod.ExportedFunction(expCtors); f != nil {
		_, err = f.Call(ctx)
		must(err)
	}
	if rc := r.call(expInit, 1, 2); rc != 0 {
		panic(fmt.Sprintf("OrtInit returned %d", rc))
	}
	opts := r.call(expSessionOptions, 99, 1, 1, 0, 0, 0, uint64(r.newCString("ucr")), 2, 0, 0)
	if opts == 0 {
		panic("CreateSessionOptions: " + r.lastError())
	}
	model := mustRead(*modelPath)
	mp := r.malloc(len(model))
	r.write(mp, model)
	sess := r.call(expCreateSession, uint64(mp), uint64(len(model)), opts)
	if sess == 0 {
		panic("CreateSession: " + r.lastError())
	}
	s := &session{rt: r, sess: uint32(sess)}
	s.readNames()

	var inputs []ortIDs
	must(json.Unmarshal(mustRead(*idsPath), &inputs))
	var ref struct {
		Vectors [][]float64 `json:"vectors"`
	}
	must(json.Unmarshal(mustRead(*refPath), &ref))
	for k, in := range inputs {
		vec := s.embed(in)
		maxDiff, cos := compare(vec, ref.Vectors[k])
		fmt.Printf("%q: %d tokens, dims %d, cosine vs reference %.7f, max abs diff %.1e\n",
			in.Text, len(in.InputIDs), len(vec), cos, maxDiff)
	}
	if *bench > 0 {
		in := inputs[len(inputs)-1]
		start := time.Now()
		for i := 0; i < *bench; i++ {
			s.embed(in)
		}
		el := time.Since(start)
		fmt.Printf("bench: %d embeddings of %d tokens in %s = %.1f per second\n",
			*bench, len(in.InputIDs), el.Round(time.Millisecond), float64(*bench)/el.Seconds())
	}
	fmt.Printf("import calls with no behaviour (returned zero): %d\n", stubbed)
}

type session struct {
	rt        *runtime
	sess      uint32
	inNames   []string
	outNames  []string
	inNamePs  uint32
	outNamePs uint32
}

// readNames fills in the input and output names the model declares.
func (s *session) readNames() {
	r := s.rt
	inCount, outCount := r.malloc(4), r.malloc(4)
	if rc := r.call(expInOutCount, uint64(s.sess), uint64(inCount), uint64(outCount)); rc != 0 {
		panic("GetInputOutputCount: " + r.lastError())
	}
	for i := uint32(0); i < r.read32(inCount); i++ {
		s.inNames = append(s.inNames, r.cstring(uint32(r.call(expInputName, uint64(s.sess), uint64(i)))))
	}
	for i := uint32(0); i < r.read32(outCount); i++ {
		s.outNames = append(s.outNames, r.cstring(uint32(r.call(expOutputName, uint64(s.sess), uint64(i)))))
	}
	// The name pointers are fixed for the session, so they are built once.
	s.inNamePs = r.malloc(4 * len(s.inNames))
	s.outNamePs = r.malloc(4 * len(s.outNames))
	inPtrs := make([]uint32, len(s.inNames))
	for i, n := range s.inNames {
		inPtrs[i] = r.newCString(n)
	}
	outPtrs := make([]uint32, len(s.outNames))
	for i, n := range s.outNames {
		outPtrs[i] = r.newCString(n)
	}
	r.write(s.inNamePs, u32s(inPtrs...))
	r.write(s.outNamePs, u32s(outPtrs...))
}

// embed runs the model on one tokenised text and returns the mean-pooled, normalised vector.
func (s *session) embed(in ortIDs) []float64 {
	r := s.rt
	n := len(in.InputIDs)
	feeds := map[string][]int64{"input_ids": in.InputIDs, "attention_mask": in.AttentionMask, "token_type_ids": in.TokenTypeIDs}
	dims := r.malloc(8)
	r.write(dims, u32s(1, uint32(n)))
	var tensors []uint32
	for _, name := range s.inNames {
		data := feeds[name]
		buf := make([]byte, 8*len(data))
		for i, v := range data {
			binary.LittleEndian.PutUint64(buf[i*8:], uint64(v))
		}
		dp := r.malloc(len(buf))
		r.write(dp, buf)
		h := r.call(expCreateTensor, 7, uint64(dp), uint64(len(buf)), uint64(dims), 2, 1) // int64, cpu
		if h == 0 {
			panic("CreateTensor: " + r.lastError())
		}
		tensors = append(tensors, uint32(h))
	}
	inTensors := r.malloc(4 * len(tensors))
	r.write(inTensors, u32s(tensors...))
	outTensors := r.malloc(4 * len(s.outNames))
	r.write(outTensors, make([]byte, 4*len(s.outNames)))
	runOpts := r.call(expRunOptions, 2, 0, 0, 0)
	if rc := r.call(expRun, uint64(s.sess), uint64(s.inNamePs), uint64(inTensors), uint64(len(tensors)),
		uint64(s.outNamePs), uint64(len(s.outNames)), uint64(outTensors), runOpts); rc != 0 {
		panic("Run: " + r.lastError())
	}
	slots := r.malloc(16)
	if rc := r.call(expTensorData, uint64(r.read32(outTensors)), uint64(slots), uint64(slots+4), uint64(slots+8), uint64(slots+12)); rc != 0 {
		panic("GetTensorData: " + r.lastError())
	}
	dataPtr, dimsPtr, rank := r.read32(slots+4), r.read32(slots+8), r.read32(slots+12)
	shape := make([]int, rank)
	for i := range shape {
		shape[i] = int(r.read32(dimsPtr + uint32(4*i)))
	}
	seq, hidden := shape[1], shape[2]
	raw := r.read(dataPtr, uint32(4*seq*hidden))
	vec := make([]float64, hidden)
	count := 0
	for t := 0; t < seq; t++ {
		if in.AttentionMask[t] == 0 {
			continue
		}
		count++
		for j := 0; j < hidden; j++ {
			vec[j] += float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[(t*hidden+j)*4:])))
		}
	}
	var norm float64
	for j := range vec {
		vec[j] /= float64(count)
		norm += vec[j] * vec[j]
	}
	norm = math.Sqrt(norm)
	for j := range vec {
		vec[j] /= norm
	}
	return vec
}

func compare(a, b []float64) (maxDiff, cos float64) {
	for i := range a {
		maxDiff = math.Max(maxDiff, math.Abs(a[i]-b[i]))
		cos += a[i] * b[i]
	}
	return maxDiff, cos
}

func mustRead(p string) []byte {
	b, err := os.ReadFile(p)
	must(err)
	return b
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
