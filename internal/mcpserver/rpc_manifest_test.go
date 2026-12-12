package mcpserver

import (
	"bytes"
	"flag"
	"os"
	"testing"
)

var updateRPCManifest = flag.Bool("update-rpc-manifest", false, "rewrite rpc/methods.json")

const rpcManifestPath = "../../rpc/methods.json"

// TestRPCManifestIsCurrent checks that every method ServeJSON answers is in the parameter table,
// that the table has no method the server lacks, and that rpc/methods.json is the manifest built
// from them. Run `go test ./internal/mcpserver -run RPCManifest -update-rpc-manifest` after a
// method or parameter changes, then copy the file to the parity test in union-county-records.
func TestRPCManifestIsCurrent(t *testing.T) {
	served := (&service{}).rpcMethods()
	for name := range served {
		if _, ok := rpcParamTypes[name]; !ok {
			t.Errorf("RPC method %q is served but not in rpcParamTypes", name)
		}
	}
	for name := range rpcParamTypes {
		if _, ok := served[name]; !ok {
			t.Errorf("rpcParamTypes lists %q, which ServeJSON does not answer", name)
		}
	}
	want, err := RPCManifestJSON()
	if err != nil {
		t.Fatal(err)
	}
	if *updateRPCManifest {
		if err := os.WriteFile(rpcManifestPath, want, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(rpcManifestPath)
	if err != nil {
		t.Fatalf("read %s: %v (run with -update-rpc-manifest to create it)", rpcManifestPath, err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s is stale; run with -update-rpc-manifest", rpcManifestPath)
	}
}
