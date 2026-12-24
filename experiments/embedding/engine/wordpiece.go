package engine

import (
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// Tokenizer is the uncased BERT WordPiece tokenizer that all-MiniLM-L6-v2 uses.
type Tokenizer struct {
	vocab map[string]int32
	cls   int32
	sep   int32
	unk   int32
}

// NewTokenizer builds a tokenizer from the GGUF token list and the special-token ids.
func NewTokenizer(tokens []string, cls, sep, unk int32) *Tokenizer {
	v := make(map[string]int32, len(tokens))
	for i, t := range tokens {
		v[t] = int32(i)
	}
	return &Tokenizer{vocab: v, cls: cls, sep: sep, unk: unk}
}

// Encode returns the token ids for text, with [CLS] and [SEP], truncated to maxLen.
func (t *Tokenizer) Encode(text string, maxLen int) []int32 {
	ids := []int32{t.cls}
	for _, word := range basicTokens(text) {
		ids = append(ids, t.wordPiece(word)...)
		if len(ids) >= maxLen-1 {
			ids = ids[:maxLen-1]
			break
		}
	}
	return append(ids, t.sep)
}

// wordPiece splits one word with greedy longest-match-first, as BERT does.
func (t *Tokenizer) wordPiece(word string) []int32 {
	runesW := []rune(word)
	if len(runesW) > 100 {
		return []int32{t.unk}
	}
	var out []int32
	start := 0
	for start < len(runesW) {
		end := len(runesW)
		found := int32(-1)
		for end > start {
			// GGUF vocabularies (llama.cpp) mark a word's first piece with "▁" and write the other
			// pieces bare; the original BERT form uses "##" on the other pieces. Accept either.
			piece := string(runesW[start:end])
			cands := []string{piece, "##" + piece}
			if start == 0 {
				cands = []string{"▁" + piece, piece}
			}
			for _, sub := range cands {
				if id, ok := t.vocab[sub]; ok {
					found = id
					break
				}
			}
			if found >= 0 {
				break
			}
			end--
		}
		if found < 0 {
			return []int32{t.unk}
		}
		out = append(out, found)
		start = end
	}
	return out
}

// basicTokens lower-cases, strips accents, and splits on whitespace and punctuation.
func basicTokens(text string) []string {
	stripped, _, err := transform.String(transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC),
		strings.ToLower(text))
	if err != nil {
		stripped = strings.ToLower(text)
	}
	var out []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for _, r := range stripped {
		switch {
		case unicode.IsSpace(r) || r == 0 || r == 0xfffd || unicode.IsControl(r):
			flush()
		case isPunct(r):
			flush()
			out = append(out, string(r))
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	return out
}

// PunctMode selects which characters end a word: "all" splits every punctuation character (the BERT
// rule), "basic" splits only the sentence punctuation. An experiment switch; see the report.
var PunctMode = "all"

func isPunct(r rune) bool {
	if PunctMode == "basic" {
		return strings.ContainsRune(".,;:!?()\"'", r) || r == 0x2018 || r == 0x2019 || r == 0x201c || r == 0x201d
	}
	if r < 128 {
		return (r >= 33 && r <= 47) || (r >= 58 && r <= 64) || (r >= 91 && r <= 96) || (r >= 123 && r <= 126)
	}
	return unicode.IsPunct(r)
}
