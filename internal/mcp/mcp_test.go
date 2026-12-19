package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/snclabs/script-mesh/internal/session"
	"github.com/snclabs/script-mesh/internal/store"
)

type client struct {
	t   *testing.T
	srv *Server
	id  int
}

// rpc sends one request and returns the decoded result.
func (c *client) rpc(method string, params any) map[string]any {
	c.t.Helper()
	c.id++
	p, _ := json.Marshal(params)
	line := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":%q,"params":%s}`+"\n", c.id, method, p)
	var out bytes.Buffer
	if err := c.srv.Serve(context.Background(), strings.NewReader(line), &out); err != nil {
		c.t.Fatal(err)
	}
	var res struct {
		Result map[string]any `json:"result"`
		Error  *rpcError      `json:"error"`
	}
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		c.t.Fatalf("%v: %s", err, out.String())
	}
	if res.Error != nil {
		c.t.Fatalf("%s: %s", method, res.Error.Message)
	}
	return res.Result
}

// tool calls a tool and decodes the JSON text it returns.
func (c *client) tool(name string, args any) (map[string]any, bool) {
	c.t.Helper()
	res := c.rpc("tools/call", map[string]any{"name": name, "arguments": args})
	text := res["content"].([]any)[0].(map[string]any)["text"].(string)
	isErr, _ := res["isError"].(bool)
	out := map[string]any{}
	if !isErr {
		if err := json.Unmarshal([]byte(text), &out); err != nil {
			c.t.Fatalf("%s returned %q", name, text)
		}
	} else {
		out["error"] = text
	}
	return out, isErr
}

// An AI client connects, reads the tools, shares a request with ScriptMesh
// three times, and reads the layout of what ScriptMesh will do.
func TestAnAIClient(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "mesh"))
	svc, err := session.New(st)
	if err != nil {
		t.Fatal(err)
	}
	svc.Runner.Dir = t.TempDir()
	c := &client{t: t, srv: New(svc, "test")}

	init := c.rpc("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t"}})
	if init["protocolVersion"] != "2025-06-18" || !strings.Contains(init["instructions"].(string), "mesh_run") {
		t.Fatalf("initialize: %v", init)
	}
	// A notification gets no answer.
	var out bytes.Buffer
	c.srv.Serve(context.Background(), strings.NewReader(`{"jsonrpc":"2.0","method":"notifications/initialized"}`+"\n"), &out)
	if out.Len() != 0 {
		t.Fatalf("a notification was answered: %s", out.String())
	}
	tools := c.rpc("tools/list", map[string]any{})["tools"].([]any)
	names := map[string]bool{}
	for _, tl := range tools {
		m := tl.(map[string]any)
		names[m["name"].(string)] = true
		if m["inputSchema"].(map[string]any)["type"] != "object" || m["description"] == "" {
			t.Fatalf("tool %v lacks a schema or description", m["name"])
		}
	}
	for _, n := range []string{"mesh_run", "mesh_exec", "mesh_record", "mesh_continue", "mesh_finish", "mesh_explain", "mesh_graph", "mesh_intents", "mesh_teach", "mesh_extend", "mesh_forget", "mesh_stats"} {
		if !names[n] {
			t.Fatalf("tool %s missing", n)
		}
	}

	req := "check the service"
	for round := 1; round <= 2; round++ {
		run, _ := c.tool("mesh_run", map[string]any{"request": req})
		if run["status"] == "done" {
			t.Fatalf("round %d: done before it was learned", round)
		}
		id := run["run_id"]
		ex, _ := c.tool("mesh_exec", map[string]any{"run_id": id, "script": "echo status ok", "name": "status"})
		if ex["ran"].([]any)[0].(map[string]any)["by"] != "ai" {
			t.Fatalf("exec: %v", ex)
		}
		c.tool("mesh_record", map[string]any{"run_id": id, "steps": []any{map[string]any{"script": "echo logs", "exit": 0, "output": "logs"}}})
		c.tool("mesh_finish", map[string]any{"run_id": id, "success": true, "tokens": 800})
	}
	// The layout, before running: two steps, complete, with a diagram.
	plan, _ := c.tool("mesh_explain", map[string]any{"request": req})
	if plan["complete"] != true || len(plan["steps"].([]any)) != 2 || !strings.Contains(plan["diagram"].(string), "status") {
		t.Fatalf("explain: %v", plan)
	}
	run, _ := c.tool("mesh_run", map[string]any{"request": req})
	ran := run["ran"].([]any)
	if run["status"] != "done" || len(ran) != 2 || ran[0].(map[string]any)["by"] != "scriptmesh" {
		t.Fatalf("third run: %v", run)
	}
	if saved := run["learned"].(map[string]any)["saved_tokens"].(float64); saved != 800 {
		t.Fatalf("saved %v", saved)
	}

	// The AI stores a pipeline itself, and what follows a failure.
	taught, isErr := c.tool("mesh_teach", map[string]any{"request": "ship {pkg}", "trust": true,
		"steps": []any{map[string]any{"script": "echo pack {{pkg}}", "name": "pack"}, map[string]any{"script": "echo upload {{pkg}}", "name": "upload"}}})
	if isErr || taught["template"] != "ship {pkg}" {
		t.Fatalf("teach: %v", taught)
	}
	nodes := taught["nodes"].([]any)
	if _, isErr := c.tool("mesh_extend", map[string]any{"intent": taught["intent"], "after": nodes[1], "when": "exit:1",
		"steps": []any{map[string]any{"script": "echo retry later"}}, "then": "END", "trust": true}); isErr {
		t.Fatal("extend failed")
	}
	run, _ = c.tool("mesh_run", map[string]any{"request": "ship tools"})
	if run["status"] != "done" || !strings.Contains(fmt.Sprint(run["ran"]), "upload tools") {
		t.Fatalf("taught pipeline: %v", run)
	}
	g, _ := c.tool("mesh_graph", map[string]any{})
	if !strings.Contains(g["mermaid"].(string), "flowchart TD") || !strings.Contains(g["mermaid"].(string), "exit:1") {
		t.Fatalf("graph: %v", g["mermaid"])
	}
	in, _ := c.tool("mesh_intents", map[string]any{})
	if len(in["intents"].([]any)) != 2 {
		t.Fatalf("intents: %v", in)
	}
	stats, _ := c.tool("mesh_stats", map[string]any{})
	if stats["replayed_runs"].(float64) != 2 || stats["saved_tokens"].(float64) != 800 {
		t.Fatalf("stats: %v", stats)
	}
	// Errors are results the AI can read.
	if e, isErr := c.tool("mesh_exec", map[string]any{"run_id": "r_00000000", "script": "echo x"}); !isErr || !strings.Contains(e["error"].(string), "no run") {
		t.Fatalf("error result: %v", e)
	}
	if f, _ := c.tool("mesh_forget", map[string]any{"intent": taught["intent"]}); f["forgotten"] != true {
		t.Fatal("forget")
	}
}
