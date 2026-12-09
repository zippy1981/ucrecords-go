package mcpserver

import (
	"encoding/json"
	"reflect"
	"strings"
)

// rpcParamTypes gives the input struct of each RPC method. A nil type means the method takes no
// parameters. rpc/methods.json is written from this table and rpcMethods; TestRPCManifestIsCurrent
// fails when the file, the table and the method map disagree.
var rpcParamTypes = map[string]reflect.Type{
	"ping":             nil,
	"search_passages":  reflect.TypeOf(SearchInput{}),
	"report_meetings":  reflect.TypeOf(ReportInput{}),
	"list_governments": reflect.TypeOf(GovernmentsInput{}),
}

// ManifestParam is one parameter of an RPC method, named as it is on the wire.
type ManifestParam struct {
	Name     string `json:"name"`
	Optional bool   `json:"optional"`
}

// ManifestMethod is one RPC method and its parameters.
type ManifestMethod struct {
	Name   string          `json:"name"`
	Params []ManifestParam `json:"params"`
}

// RPCManifest is the file rpc/methods.json: the methods ServeJSON answers, sorted by name.
type RPCManifest struct {
	Methods []ManifestMethod `json:"methods"`
}

// rpcManifest builds the manifest from the parameter table. A field is optional when its json tag
// says omitempty.
func rpcManifest() RPCManifest {
	names := make([]string, 0, len(rpcParamTypes))
	for name := range rpcParamTypes {
		names = append(names, name)
	}
	sortStrings(names)
	out := RPCManifest{Methods: []ManifestMethod{}}
	for _, name := range names {
		m := ManifestMethod{Name: name, Params: []ManifestParam{}}
		if t := rpcParamTypes[name]; t != nil {
			for i := 0; i < t.NumField(); i++ {
				tag := t.Field(i).Tag.Get("json")
				if tag == "" || tag == "-" {
					continue
				}
				parts := strings.Split(tag, ",")
				m.Params = append(m.Params, ManifestParam{
					Name:     parts[0],
					Optional: contains(parts[1:], "omitempty"),
				})
			}
		}
		out.Methods = append(out.Methods, m)
	}
	return out
}

// RPCManifestJSON is the manifest as written to rpc/methods.json, with a final newline.
func RPCManifestJSON() ([]byte, error) {
	b, err := json.MarshalIndent(rpcManifest(), "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

func contains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
