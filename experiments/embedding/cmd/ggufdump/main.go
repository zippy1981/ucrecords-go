// Command ggufdump prints the metadata keys and tensor shapes of a GGUF file (no weights).
package main

import (
	"fmt"
	"os"
	"sort"

	"github.com/zippy1981/ucrecords-go/experiments/embedding/engine"
)

func main() {
	g, err := engine.ReadGGUF(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	var keys []string
	for k := range g.Meta {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := g.Meta[k]
		if arr, ok := v.([]any); ok {
			fmt.Printf("meta %s: array of %d\n", k, len(arr))
			continue
		}
		fmt.Printf("meta %s: %v\n", k, v)
	}
	var names []string
	for n := range g.Tensors {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Printf("tensor %s %v\n", n, g.Tensors[n].Dims)
	}
}
