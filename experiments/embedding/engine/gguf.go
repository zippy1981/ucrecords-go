// Package engine is an experiment: a pure-Go BERT sentence encoder that reads the all-MiniLM-L6-v2
// weights from a GGUF file (the file Ollama stores) and embeds text without cgo or a server.
package engine

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
)

// Value types of GGUF metadata.
const (
	ggufUint8 = iota
	ggufInt8
	ggufUint16
	ggufInt16
	ggufUint32
	ggufInt32
	ggufFloat32
	ggufBool
	ggufString
	ggufArray
	ggufUint64
	ggufInt64
	ggufFloat64
)

// Tensor data types that this reader decodes.
const (
	ggmlF32 = 0
	ggmlF16 = 1
)

// GGUF is a parsed GGUF file: its metadata and its tensors, decoded to float32.
type GGUF struct {
	Meta    map[string]any
	Tensors map[string]*Tensor
}

// Tensor is one weight tensor. Dims are in GGML order: Dims[0] is the fastest-varying axis, so a
// linear layer's weight with out rows of in columns has Dims == [in, out].
type Tensor struct {
	Dims []int
	Data []float32
}

type tensorInfo struct {
	name   string
	dims   []int
	typ    uint32
	offset uint64
}

// ReadGGUF reads a whole GGUF file. Only F32 and F16 tensors are supported; the MiniLM file is F16.
func ReadGGUF(path string) (*GGUF, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<20)

	var magic [4]byte
	if _, err := io.ReadFull(r, magic[:]); err != nil {
		return nil, err
	}
	if string(magic[:]) != "GGUF" {
		return nil, fmt.Errorf("%s is not a GGUF file", path)
	}
	var version uint32
	if err := binary.Read(r, binary.LittleEndian, &version); err != nil {
		return nil, err
	}
	if version < 2 || version > 3 {
		return nil, fmt.Errorf("unsupported GGUF version %d", version)
	}
	var nTensors, nKV uint64
	if err := binary.Read(r, binary.LittleEndian, &nTensors); err != nil {
		return nil, err
	}
	if err := binary.Read(r, binary.LittleEndian, &nKV); err != nil {
		return nil, err
	}

	meta := map[string]any{}
	for i := uint64(0); i < nKV; i++ {
		key, err := readString(r)
		if err != nil {
			return nil, err
		}
		var typ uint32
		if err := binary.Read(r, binary.LittleEndian, &typ); err != nil {
			return nil, err
		}
		val, err := readValue(r, typ)
		if err != nil {
			return nil, fmt.Errorf("metadata %s: %w", key, err)
		}
		meta[key] = val
	}

	infos := make([]tensorInfo, 0, nTensors)
	for i := uint64(0); i < nTensors; i++ {
		var ti tensorInfo
		name, err := readString(r)
		if err != nil {
			return nil, err
		}
		ti.name = name
		var nDims uint32
		if err := binary.Read(r, binary.LittleEndian, &nDims); err != nil {
			return nil, err
		}
		for d := uint32(0); d < nDims; d++ {
			var dim uint64
			if err := binary.Read(r, binary.LittleEndian, &dim); err != nil {
				return nil, err
			}
			ti.dims = append(ti.dims, int(dim))
		}
		if err := binary.Read(r, binary.LittleEndian, &ti.typ); err != nil {
			return nil, err
		}
		if err := binary.Read(r, binary.LittleEndian, &ti.offset); err != nil {
			return nil, err
		}
		infos = append(infos, ti)
	}

	// Tensor data starts at the next multiple of the alignment after the header.
	align := uint64(32)
	if a, ok := meta["general.alignment"].(uint32); ok {
		align = uint64(a)
	}
	pos, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, err
	}
	// The buffered reader is ahead of the file position; compute the header length from what was read.
	headerEnd := pos - int64(r.Buffered())
	dataStart := (uint64(headerEnd) + align - 1) / align * align

	out := &GGUF{Meta: meta, Tensors: map[string]*Tensor{}}
	for _, ti := range infos {
		n := 1
		for _, d := range ti.dims {
			n *= d
		}
		size := int64(n)
		switch ti.typ {
		case ggmlF32:
			size *= 4
		case ggmlF16:
			size *= 2
		default:
			return nil, fmt.Errorf("tensor %s: type %d is not supported", ti.name, ti.typ)
		}
		raw := make([]byte, size)
		if _, err := f.ReadAt(raw, int64(dataStart+ti.offset)); err != nil {
			return nil, fmt.Errorf("tensor %s: %w", ti.name, err)
		}
		data := make([]float32, n)
		if ti.typ == ggmlF32 {
			for i := range data {
				data[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[4*i:]))
			}
		} else {
			for i := range data {
				data[i] = float16ToFloat32(binary.LittleEndian.Uint16(raw[2*i:]))
			}
		}
		out.Tensors[ti.name] = &Tensor{Dims: ti.dims, Data: data}
	}
	return out, nil
}

func readString(r io.Reader) (string, error) {
	var n uint64
	if err := binary.Read(r, binary.LittleEndian, &n); err != nil {
		return "", err
	}
	if n > 1<<24 {
		return "", fmt.Errorf("string of %d bytes is too long", n)
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return "", err
	}
	return string(b), nil
}

func readValue(r io.Reader, typ uint32) (any, error) {
	switch typ {
	case ggufUint8:
		var v uint8
		return v, binary.Read(r, binary.LittleEndian, &v)
	case ggufInt8:
		var v int8
		return v, binary.Read(r, binary.LittleEndian, &v)
	case ggufUint16:
		var v uint16
		return v, binary.Read(r, binary.LittleEndian, &v)
	case ggufInt16:
		var v int16
		return v, binary.Read(r, binary.LittleEndian, &v)
	case ggufUint32:
		var v uint32
		return v, binary.Read(r, binary.LittleEndian, &v)
	case ggufInt32:
		var v int32
		return v, binary.Read(r, binary.LittleEndian, &v)
	case ggufFloat32:
		var v float32
		return v, binary.Read(r, binary.LittleEndian, &v)
	case ggufBool:
		var v uint8
		err := binary.Read(r, binary.LittleEndian, &v)
		return v != 0, err
	case ggufString:
		return readString(r)
	case ggufUint64:
		var v uint64
		return v, binary.Read(r, binary.LittleEndian, &v)
	case ggufInt64:
		var v int64
		return v, binary.Read(r, binary.LittleEndian, &v)
	case ggufFloat64:
		var v float64
		return v, binary.Read(r, binary.LittleEndian, &v)
	case ggufArray:
		var elem uint32
		var n uint64
		if err := binary.Read(r, binary.LittleEndian, &elem); err != nil {
			return nil, err
		}
		if err := binary.Read(r, binary.LittleEndian, &n); err != nil {
			return nil, err
		}
		out := make([]any, 0, n)
		for i := uint64(0); i < n; i++ {
			v, err := readValue(r, elem)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	}
	return nil, fmt.Errorf("unknown metadata type %d", typ)
}

// float16ToFloat32 converts IEEE 754 half precision to single precision.
func float16ToFloat32(h uint16) float32 {
	sign := uint32(h>>15) & 1
	exp := uint32(h>>10) & 0x1f
	frac := uint32(h) & 0x3ff
	var bits uint32
	switch {
	case exp == 0 && frac == 0:
		bits = sign << 31
	case exp == 0:
		// Subnormal: normalise.
		e := uint32(127 - 15 + 1)
		for frac&0x400 == 0 {
			frac <<= 1
			e--
		}
		frac &= 0x3ff
		bits = sign<<31 | e<<23 | frac<<13
	case exp == 0x1f:
		bits = sign<<31 | 0xff<<23 | frac<<13
	default:
		bits = sign<<31 | (exp+127-15)<<23 | frac<<13
	}
	return math.Float32frombits(bits)
}
