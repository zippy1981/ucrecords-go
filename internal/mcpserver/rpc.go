package mcpserver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ServeJSON answers JSON-RPC 2.0 requests, one JSON object per line, read from in and answered on
// out in the same order. It offers the read-only tools of this package (search_passages,
// report_meetings, list_governments) and ping, and runs the same functions the MCP server runs. It
// is the transport for a process that is not an MCP client, such as a web app's CGI script.
//
// Requests without an id are notifications and get no reply. Errors use the JSON-RPC codes:
// -32700 parse error, -32600 invalid request, -32601 method not found, -32602 invalid params, and
// -32000 for a tool that failed. The loop never downloads: cfg.FetchURL is ignored. It returns when
// in ends, or with an error when a line is longer than rpcMaxLine.
func ServeJSON(ctx context.Context, cfg Config, in io.Reader, out io.Writer) error {
	cfg.FetchURL = ""
	svc := newService(cfg)
	methods := svc.rpcMethods()

	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64*1024), rpcMaxLine)
	enc := json.NewEncoder(out)
	for scanner.Scan() {
		if ctx.Err() != nil {
			return nil
		}
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		resp, reply := svc.handleRPC(ctx, methods, line)
		if !reply {
			continue
		}
		if err := enc.Encode(resp); err != nil {
			return fmt.Errorf("write response: %w", err)
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read request: %w", err)
	}
	return nil
}

// rpcMaxLine bounds one request. The largest request a tool takes is a question and a few filters.
const rpcMaxLine = 1 << 20

// rpcRequest is one JSON-RPC 2.0 request.
type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// rpcResponse is one JSON-RPC 2.0 response. Exactly one of Result and Error is set.
type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// JSON-RPC error codes used by ServeJSON.
const (
	codeParse          = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeToolFailed     = -32000
)

// rpcMethod runs one method on its raw params.
type rpcMethod func(ctx context.Context, params json.RawMessage) (any, error)

// paramError marks a params value that does not fit the method's input.
type paramError struct{ err error }

func (e paramError) Error() string { return e.err.Error() }

// typed adapts a tool function to an rpcMethod: the params are decoded into its input type, and
// its output is the result.
func typed[In, Out any](fn func(context.Context, *mcp.CallToolRequest, In) (*mcp.CallToolResult, Out, error)) rpcMethod {
	return func(ctx context.Context, params json.RawMessage) (any, error) {
		var in In
		if len(params) > 0 && !bytes.Equal(params, []byte("null")) {
			if err := json.Unmarshal(params, &in); err != nil {
				return nil, paramError{err}
			}
		}
		_, out, err := fn(ctx, nil, in)
		return out, err
	}
}

// searchForRPC is search_passages for ServeJSON. The web pages send mode "hybrid" as their
// default, so over RPC hybrid counts as not set: with no embedding model it falls back to keyword
// search and says so in the notice. An explicit "vector" still fails. The MCP tool and the CLI
// keep their own rule for an explicit hybrid.
func (s *service) searchForRPC(ctx context.Context, req *mcp.CallToolRequest, in SearchInput) (*mcp.CallToolResult, SearchResult, error) {
	if in.Mode == "hybrid" {
		in.Mode = ""
	}
	return s.searchPassages(ctx, req, in)
}

// rpcMethods lists the methods ServeJSON answers, bound to this service.
func (s *service) rpcMethods() map[string]rpcMethod {
	return map[string]rpcMethod{
		"ping": func(context.Context, json.RawMessage) (any, error) {
			return map[string]string{"version": s.cfg.Version}, nil
		},
		"search_passages":  typed(s.searchForRPC),
		"report_meetings":  typed(s.reportMeetings),
		"list_governments": typed(s.listGovernments),
	}
}

// handleRPC answers one request line. It reports false when the request is a notification.
func (s *service) handleRPC(ctx context.Context, methods map[string]rpcMethod, line []byte) (rpcResponse, bool) {
	var req rpcRequest
	if err := json.Unmarshal(line, &req); err != nil {
		return rpcFailure(nil, codeParse, "parse error: "+err.Error()), true
	}
	notification := len(req.ID) == 0
	if req.JSONRPC != "2.0" || req.Method == "" {
		return rpcFailure(req.ID, codeInvalidRequest, `invalid request: want "jsonrpc": "2.0" and a method`), !notification
	}
	method, ok := methods[req.Method]
	if !ok {
		return rpcFailure(req.ID, codeMethodNotFound, fmt.Sprintf("unknown method %q", req.Method)), !notification
	}
	result, err := method(ctx, req.Params)
	if notification {
		return rpcResponse{}, false
	}
	if err != nil {
		code := codeToolFailed
		if _, bad := err.(paramError); bad {
			code = codeInvalidParams
		}
		return rpcFailure(req.ID, code, err.Error()), true
	}
	return rpcResponse{JSONRPC: "2.0", ID: idOrNull(req.ID), Result: result}, true
}

// rpcFailure is an error response for id.
func rpcFailure(id json.RawMessage, code int, message string) rpcResponse {
	return rpcResponse{JSONRPC: "2.0", ID: idOrNull(id), Error: &rpcError{Code: code, Message: message}}
}

// idOrNull returns the request id, or null when the request had none.
func idOrNull(id json.RawMessage) json.RawMessage {
	if len(id) == 0 {
		return json.RawMessage("null")
	}
	return id
}
