package asv

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// MCP (Model Context Protocol) server over stdio (newline-delimited JSON-RPC 2.0) and over
// HTTP (POST /mcp, one JSON-RPC message per request, JSON response; the "streamable HTTP"
// transport without server-sent events). The API token comes from the environment (stdio) or the
// Authorization header (HTTP); every tool call re-checks it, so revoking a token cuts off a running
// client at its next call.

// MCPProtocolVersions are the protocol revisions this server speaks (newest first).
var MCPProtocolVersions = []string{"2025-06-18", "2025-03-26", "2024-11-05"}

type rpcReq struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcErr struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResp struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  interface{}     `json:"result,omitempty"`
	Error   *rpcErr         `json:"error,omitempty"`
}

func schema(props map[string]interface{}, req ...string) map[string]interface{} {
	s := map[string]interface{}{"type": "object", "properties": props, "additionalProperties": false}
	if len(req) > 0 {
		s["required"] = req
	}
	return s
}

var str = map[string]interface{}{"type": "string"}

func mcpTools() []map[string]interface{} {
	kind := map[string]interface{}{"type": "string", "enum": []string{KindAccount, KindSecret, KindVariable}}
	return []map[string]interface{}{
		{"name": "list_items", "description": "List the accounts, secrets and variables stored in QuickLaunch (names and metadata, no values). Needs a token with the read scope.",
			"inputSchema": schema(map[string]interface{}{"kind": kind}), "annotations": map[string]bool{"readOnlyHint": true}},
		{"name": "get_item", "description": "Get one item with its value (password, secret or variable value). Needs the read scope. The read is audit-logged.",
			"inputSchema": schema(map[string]interface{}{"name": str}, "name"), "annotations": map[string]bool{"readOnlyHint": true}},
		{"name": "set_item", "description": "Create or replace an item. Omitted fields keep their current value. Needs the write scope.",
			"inputSchema": schema(map[string]interface{}{"name": str, "value": str, "kind": kind, "username": str, "url": str, "env": str, "note": str}, "name"),
			"annotations": map[string]bool{"destructiveHint": true}},
		{"name": "delete_item", "description": "Delete an item and its value. Needs the write scope.",
			"inputSchema": schema(map[string]interface{}{"name": str}, "name"), "annotations": map[string]bool{"destructiveHint": true}},
	}
}

// MCP answers JSON-RPC messages for one client.
type MCP struct {
	Ops     Ops
	Version string // QuickLaunch version for serverInfo
}

// Handle answers one message; nil for notifications.
func (m *MCP) Handle(token string, raw []byte) *rpcResp {
	var q rpcReq
	if err := json.Unmarshal(raw, &q); err != nil || q.JSONRPC != "2.0" {
		return &rpcResp{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcErr{-32700, "parse error"}}
	}
	if len(q.ID) == 0 { // notification
		return nil
	}
	ok := func(v interface{}) *rpcResp { return &rpcResp{JSONRPC: "2.0", ID: q.ID, Result: v} }
	bad := func(c int, msg string) *rpcResp { return &rpcResp{JSONRPC: "2.0", ID: q.ID, Error: &rpcErr{c, msg}} }
	switch q.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		json.Unmarshal(q.Params, &p)
		v := MCPProtocolVersions[0]
		for _, x := range MCPProtocolVersions {
			if x == p.ProtocolVersion {
				v = x
			}
		}
		return ok(map[string]interface{}{"protocolVersion": v, "capabilities": map[string]interface{}{"tools": map[string]bool{"listChanged": false}},
			"serverInfo":   map[string]string{"name": "quicklaunch", "title": "QuickLaunch Accounts, Secrets & Variables", "version": m.Version},
			"instructions": "Values are secrets of the user. Read only what the task needs and never repeat values back unless asked."})
	case "ping":
		return ok(map[string]interface{}{})
	case "tools/list":
		return ok(map[string]interface{}{"tools": mcpTools()})
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(q.Params, &p); err != nil {
			return bad(-32602, "bad params")
		}
		res, err := m.call(token, p.Name, p.Arguments)
		if err != nil {
			if errors.Is(err, errUnknownTool) {
				return bad(-32602, err.Error())
			}
			return ok(map[string]interface{}{"isError": true, "content": []map[string]string{{"type": "text", "text": err.Error()}}})
		}
		b, _ := json.Marshal(res)
		return ok(map[string]interface{}{"content": []map[string]string{{"type": "text", "text": string(b)}}, "structuredContent": res})
	}
	return bad(-32601, "method not found: "+q.Method)
}

var errUnknownTool = errors.New("unknown tool")

func (m *MCP) call(token, name string, args json.RawMessage) (interface{}, error) {
	var a struct {
		Name     string  `json:"name"`
		Kind     string  `json:"kind"`
		Value    *string `json:"value"`
		Username string  `json:"username"`
		URL      string  `json:"url"`
		Env      string  `json:"env"`
		Note     string  `json:"note"`
	}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &a); err != nil {
			return nil, fmt.Errorf("bad arguments")
		}
	}
	switch name {
	case "list_items":
		l, err := m.Ops.ListFor(token, a.Kind)
		if err != nil {
			return nil, err
		}
		if l == nil {
			l = []Item{}
		}
		return map[string]interface{}{"items": l}, nil
	case "get_item":
		return m.Ops.GetFor(token, a.Name)
	case "set_item":
		it, err := m.Ops.SetFor(token, a.Name, ItemInput{Value: a.Value, Kind: a.Kind, Username: a.Username, URL: a.URL, Env: a.Env, Note: a.Note})
		if err != nil {
			return nil, err
		}
		return map[string]interface{}{"item": it}, nil
	case "delete_item":
		if err := m.Ops.DeleteFor(token, a.Name); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, nil
	}
	return nil, fmt.Errorf("%w %q", errUnknownTool, name)
}

// ServeStdio runs the stdio transport until in closes.
func (m *MCP) ServeStdio(token string, in io.Reader, out io.Writer) error {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	enc := json.NewEncoder(out)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		if r := m.Handle(token, line); r != nil {
			if err := enc.Encode(r); err != nil {
				return err
			}
		}
	}
	return sc.Err()
}

// HTTPHandler serves POST /mcp (token in Authorization: Bearer qlat_…).
func (m *MCP) HTTPHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !originOK(r) {
			writeJSON(w, 403, map[string]string{"error": "origin"})
			return
		}
		if r.Method == http.MethodGet { // no server-initiated stream
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		tok := bearer(r)
		if _, err := m.Ops.E.Authenticate(tok, ""); err != nil {
			w.Header().Set("WWW-Authenticate", `Bearer realm="quicklaunch"`)
			writeJSON(w, 401, map[string]string{"error": "unauthorized", "message": err.Error()})
			return
		}
		b, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		if err != nil {
			w.WriteHeader(400)
			return
		}
		resp := m.Handle(tok, b)
		if resp == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		writeJSON(w, 200, resp)
	})
}
