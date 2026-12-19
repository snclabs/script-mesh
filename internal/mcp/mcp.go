// Package mcp serves ScriptMesh to an AI over the Model Context Protocol:
// JSON-RPC 2.0 messages, one per line, on standard input and output.
//
// The AI stays in charge of the work. It hands a request to ScriptMesh
// (mesh_run), ScriptMesh runs the part its map knows and says where the map
// ends, the AI does the rest through mesh_exec or reports it with
// mesh_record, and mesh_finish adds the run to the map. The AI can read the
// layout of what ScriptMesh will do (mesh_explain, mesh_graph) and store
// pipelines it recognizes itself (mesh_teach, mesh_extend).
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"time"

	"github.com/snclabs/script-mesh/internal/mesh"
	"github.com/snclabs/script-mesh/internal/session"
)

// Instructions is sent to the AI when it connects.
const Instructions = `ScriptMesh shares shell work with you and remembers it as a map of pipelines, so that work you have done before costs you no planning next time.

For a request that needs shell commands:
1. Call mesh_run with the user's request, worded as they gave it. ScriptMesh runs every step its map knows and returns what it ran, with outputs.
   - status "done": the request is finished. Report the result; do not run the steps again.
   - status "handoff" or "unknown": the map ends here. Do the remaining steps yourself, each with mesh_exec (ScriptMesh runs and records it). If you ran commands with your own tools, report them with mesh_record instead.
   - status "blocked": the next script looks destructive. Ask the user, then mesh_continue with allow_destructive true.
2. After your own steps, when the reply says status "ready", call mesh_continue: ScriptMesh runs the rest it knows.
3. When the request is done call mesh_finish (success true/false, and the tokens you spent if you know). The steps you did are then in the map; after they were seen often enough, ScriptMesh does them alone.

A step's "cond" says how it ended. A failure carries more than its exit code, because one code covers many reasons: exit:1:~3fa2c1 stands for one error message, so a repair learned for one failure is not replayed for another. Give a step "checks" (a label and a pattern) to name an outcome yourself.
Outputs are returned with what looks like a secret cut out. Do not write a secret into a script (use "$NAME" from the environment): such a script, and the run it is in, is not remembered.

mesh_explain shows, without running anything, the layout of what ScriptMesh would do for a request: the steps, the branch taken for each outcome, and where it hands over to you. mesh_graph draws the map.
When you recognize a request as one of the known intents (mesh_intents) in other words, pass same_as and params to mesh_run.
When you know a sequence of scripts is routine, store it at once with mesh_teach; store what follows a step under a condition with mesh_extend.`

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	call        func(ctx context.Context, args json.RawMessage) (any, error)
}

func obj(required []string, props map[string]any) map[string]any {
	s := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func str(desc string) map[string]any  { return map[string]any{"type": "string", "description": desc} }
func boolean(d string) map[string]any { return map[string]any{"type": "boolean", "description": d} }
func integer(d string) map[string]any { return map[string]any{"type": "integer", "description": d} }

var checksSchema = map[string]any{"type": "array", "description": "Optional output labels that tell apart two ways a step can end with the same exit code, e.g. {label: conflict, pattern: CONFLICT} (pattern is a regular expression on the output).",
	"items": obj([]string{"label", "pattern"}, map[string]any{"label": str("short name"), "pattern": str("regular expression")})}

var stepSchema = obj([]string{"script"}, map[string]any{"script": str("the shell script"), "name": str("short label for the step"), "checks": checksSchema})

// Server serves one session service.
type Server struct {
	Svc     *session.Service
	Version string
	tools   []tool
}

// New builds the server and its tools.
func New(svc *session.Service, version string) *Server {
	s := &Server{Svc: svc, Version: version}
	s.tools = []tool{
		{Name: "mesh_run", Description: "Hand a request to ScriptMesh. It runs every step its map knows for this request and reports what it ran and where the map ends. Always call this first for a request that needs shell commands.",
			InputSchema: obj([]string{"request"}, map[string]any{
				"request":           str("the user's request, as they worded it"),
				"same_as":           str("optional: the id of a known intent this request means (from mesh_intents)"),
				"params":            map[string]any{"type": "object", "description": "with same_as: the values of the intent's slots", "additionalProperties": map[string]any{"type": "string"}},
				"allow_destructive": boolean("the user agreed to scripts that look destructive"),
			}),
			call: func(ctx context.Context, a json.RawMessage) (any, error) {
				var in struct {
					Request          string            `json:"request"`
					SameAs           string            `json:"same_as"`
					Params           map[string]string `json:"params"`
					AllowDestructive bool              `json:"allow_destructive"`
				}
				if err := json.Unmarshal(a, &in); err != nil {
					return nil, err
				}
				return s.Svc.Begin(ctx, in.Request, session.BeginOptions{SameAs: in.SameAs, Params: in.Params, AllowDestructive: in.AllowDestructive})
			}},
		{Name: "mesh_exec", Description: "Run one script you decided on, as the next step of a run. ScriptMesh executes it, returns exit code and output, and records it so the step can be its own next time.",
			InputSchema: obj([]string{"run_id", "script"}, map[string]any{"run_id": str("from mesh_run"), "script": str("the shell script"), "name": str("short label for the step"), "checks": checksSchema,
				"allow_destructive": boolean("the user agreed to this destructive script")}),
			call: func(ctx context.Context, a json.RawMessage) (any, error) {
				var in struct {
					RunID            string       `json:"run_id"`
					Script           string       `json:"script"`
					Name             string       `json:"name"`
					Checks           []mesh.Check `json:"checks"`
					AllowDestructive bool         `json:"allow_destructive"`
				}
				if err := json.Unmarshal(a, &in); err != nil {
					return nil, err
				}
				return s.Svc.Exec(ctx, in.RunID, in.Script, in.Name, in.Checks, in.AllowDestructive)
			}},
		{Name: "mesh_record", Description: "Report steps you already ran with your own tools, in order, so they are part of the run.",
			InputSchema: obj([]string{"run_id", "steps"}, map[string]any{"run_id": str("from mesh_run"),
				"steps": map[string]any{"type": "array", "items": obj([]string{"script", "exit"}, map[string]any{"script": str("the script as run"), "exit": integer("its exit code"),
					"output": str("its output, or the end of it"), "name": str("short label"), "checks": checksSchema})}}),
			call: func(ctx context.Context, a json.RawMessage) (any, error) {
				var in struct {
					RunID string             `json:"run_id"`
					Steps []session.Recorded `json:"steps"`
				}
				if err := json.Unmarshal(a, &in); err != nil {
					return nil, err
				}
				return s.Svc.Record(in.RunID, in.Steps)
			}},
		{Name: "mesh_continue", Description: "Let ScriptMesh go on from where the run stands: it runs the steps its map knows from there.",
			InputSchema: obj([]string{"run_id"}, map[string]any{"run_id": str("from mesh_run"), "allow_destructive": boolean("the user agreed to scripts that look destructive")}),
			call: func(ctx context.Context, a json.RawMessage) (any, error) {
				var in struct {
					RunID            string `json:"run_id"`
					AllowDestructive bool   `json:"allow_destructive"`
				}
				if err := json.Unmarshal(a, &in); err != nil {
					return nil, err
				}
				return s.Svc.Continue(ctx, in.RunID, in.AllowDestructive)
			}},
		{Name: "mesh_finish", Description: "End a run. With success true the run is added to the map; steps seen often enough are run by ScriptMesh alone from then on.",
			InputSchema: obj([]string{"run_id", "success"}, map[string]any{"run_id": str("from mesh_run"), "success": boolean("the request was carried out"),
				"tokens": integer("tokens you spent on this request, if you know; used to report savings")}),
			call: func(ctx context.Context, a json.RawMessage) (any, error) {
				var in struct {
					RunID   string `json:"run_id"`
					Success bool   `json:"success"`
					Tokens  int64  `json:"tokens"`
				}
				if err := json.Unmarshal(a, &in); err != nil {
					return nil, err
				}
				return s.Svc.Finish(in.RunID, in.Success, in.Tokens)
			}},
		{Name: "mesh_explain", Description: "Show the layout of what ScriptMesh would do for a request, without running anything: its steps, the branch for each outcome, where it hands over to you, and a Mermaid diagram.",
			InputSchema: obj([]string{"request"}, map[string]any{"request": str("the request")}),
			call: func(ctx context.Context, a json.RawMessage) (any, error) {
				var in struct {
					Request string `json:"request"`
				}
				if err := json.Unmarshal(a, &in); err != nil {
					return nil, err
				}
				return s.Svc.Explain(in.Request)
			}},
		{Name: "mesh_graph", Description: "Draw the map as a Mermaid flowchart: every intent with its steps and conditional branches. Solid arrows are run by ScriptMesh, dotted ones are still being learned.",
			InputSchema: obj(nil, map[string]any{"intent": str("optional: only this intent")}),
			call: func(ctx context.Context, a json.RawMessage) (any, error) {
				var in struct {
					Intent string `json:"intent"`
				}
				json.Unmarshal(a, &in)
				m, err := s.Svc.Store.Load()
				if err != nil {
					return nil, err
				}
				var only *mesh.Intent
				if in.Intent != "" {
					if only = m.Intents[in.Intent]; only == nil {
						return nil, fmt.Errorf("no intent %s", in.Intent)
					}
				}
				return map[string]any{"mermaid": m.Mermaid(only, nil), "stats": m.Stats()}, nil
			}},
		{Name: "mesh_intents", Description: "List the kinds of request the map knows, with their templates, whether ScriptMesh can run them alone, and how often they ran.",
			InputSchema: obj(nil, map[string]any{}),
			call: func(ctx context.Context, a json.RawMessage) (any, error) {
				m, err := s.Svc.Store.Load()
				if err != nil {
					return nil, err
				}
				type row struct {
					ID       string `json:"id"`
					Template string `json:"template"`
					Complete bool   `json:"runs_alone"`
					Steps    int    `json:"steps"`
					AIRuns   int    `json:"ai_runs"`
					Replays  int    `json:"replays"`
				}
				rows := []row{}
				for _, it := range m.Intents {
					p := m.PlanFor(it, nil)
					rows = append(rows, row{it.ID, p.Template, p.Complete, len(p.Steps), it.AIRuns + it.Assisted, it.Replays})
				}
				sort.Slice(rows, func(i, j int) bool { return rows[i].Template < rows[j].Template })
				return map[string]any{"intents": rows}, nil
			}},
		{Name: "mesh_teach", Description: "Store a pipeline you know is routine: for this request, these scripts in this order (each continues when the one before succeeded). The request may be a template such as \"deploy {service} to {env}\" with scripts using {{service}} and {{env}}. With trust true ScriptMesh runs it alone from the next request on.",
			InputSchema: obj([]string{"request", "steps"}, map[string]any{"request": str("the request or a template of it"), "steps": map[string]any{"type": "array", "items": stepSchema},
				"trust": boolean("run it without you from now on (default false: it counts as one sighting)")}),
			call: func(ctx context.Context, a json.RawMessage) (any, error) {
				var in struct {
					Request string            `json:"request"`
					Steps   []mesh.TaughtStep `json:"steps"`
					Trust   bool              `json:"trust"`
				}
				if err := json.Unmarshal(a, &in); err != nil {
					return nil, err
				}
				var out map[string]any
				err := s.Svc.Store.Update(func(m *mesh.Mesh) error {
					it, ids, err := m.Teach(in.Request, in.Steps, in.Trust, time.Now())
					if err != nil {
						return err
					}
					out = map[string]any{"intent": it.ID, "template": mesh.TemplateString(it.Template), "nodes": ids, "plan": m.PlanFor(it, nil)}
					return nil
				})
				return out, err
			}},
		{Name: "mesh_extend", Description: "Store what follows a step: after node `after` of an intent ends with `when`, run these scripts, then go on at `then` (a node id, END, or empty to hand the rest to you).",
			InputSchema: obj([]string{"intent", "after"}, map[string]any{"intent": str("intent id"), "after": str("node id, or START"), "when": str("how that node ended; default exit:0. A failure: the cond reported for the step (exit:1:~3fa2c1 is one error message, exit:1:conflict a check of yours), or the exit code alone (exit:1) for every other failure with that code"),
				"steps": map[string]any{"type": "array", "items": stepSchema}, "then": str("node id to rejoin, END, or empty"), "trust": boolean("run it without you from now on")}),
			call: func(ctx context.Context, a json.RawMessage) (any, error) {
				var in struct {
					Intent, After, When, Then string
					Steps                     []mesh.TaughtStep
					Trust                     bool
				}
				if err := json.Unmarshal(a, &in); err != nil {
					return nil, err
				}
				var out map[string]any
				err := s.Svc.Store.Update(func(m *mesh.Mesh) error {
					ids, err := m.Extend(in.Intent, in.After, in.When, in.Steps, in.Then, in.Trust, time.Now())
					if err != nil {
						return err
					}
					out = map[string]any{"nodes": ids, "plan": m.PlanFor(m.Intents[in.Intent], nil)}
					return nil
				})
				return out, err
			}},
		{Name: "mesh_forget", Description: "Remove an intent and its pipeline from the map, for instance when it is wrong or out of date.",
			InputSchema: obj([]string{"intent"}, map[string]any{"intent": str("intent id")}),
			call: func(ctx context.Context, a json.RawMessage) (any, error) {
				var in struct {
					Intent string `json:"intent"`
				}
				if err := json.Unmarshal(a, &in); err != nil {
					return nil, err
				}
				ok := false
				err := s.Svc.Store.Update(func(m *mesh.Mesh) error { ok = m.Forget(in.Intent); return nil })
				return map[string]any{"forgotten": ok}, err
			}},
		{Name: "mesh_stats", Description: "What the map holds and what it saved: intents, steps, runs done by you, shared, and by ScriptMesh alone, steps you decided and steps ScriptMesh ran from the map, and tokens saved when you reported them.",
			InputSchema: obj(nil, map[string]any{}),
			call: func(ctx context.Context, a json.RawMessage) (any, error) {
				m, err := s.Svc.Store.Load()
				if err != nil {
					return nil, err
				}
				return m.Stats(), nil
			}},
	}
	return s
}

// Serve answers requests from in on out until in ends.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	enc := json.NewEncoder(out)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var req request
		if err := json.Unmarshal(line, &req); err != nil {
			enc.Encode(response{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{-32700, "parse error"}})
			continue
		}
		if len(req.ID) == 0 { // a notification: no answer
			continue
		}
		res := response{JSONRPC: "2.0", ID: req.ID}
		switch req.Method {
		case "initialize":
			var p struct {
				ProtocolVersion string `json:"protocolVersion"`
			}
			json.Unmarshal(req.Params, &p)
			if p.ProtocolVersion == "" {
				p.ProtocolVersion = "2025-06-18"
			}
			res.Result = map[string]any{"protocolVersion": p.ProtocolVersion, "capabilities": map[string]any{"tools": map[string]any{}},
				"serverInfo": map[string]any{"name": "scriptmesh", "version": s.Version}, "instructions": Instructions}
		case "ping":
			res.Result = map[string]any{}
		case "tools/list":
			res.Result = map[string]any{"tools": s.tools}
		case "tools/call":
			var p struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			json.Unmarshal(req.Params, &p)
			res.Result = s.call(ctx, p.Name, p.Arguments)
		default:
			res.Error = &rpcError{-32601, "method not found: " + req.Method}
		}
		if err := enc.Encode(res); err != nil {
			return err
		}
	}
	return sc.Err()
}

// call runs a tool. A tool's own failure is a result with isError, so the
// AI can read it and react.
func (s *Server) call(ctx context.Context, name string, args json.RawMessage) any {
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	for _, t := range s.tools {
		if t.Name != name {
			continue
		}
		v, err := t.call(ctx, args)
		if err != nil {
			return map[string]any{"content": []any{map[string]any{"type": "text", "text": "error: " + err.Error()}}, "isError": true}
		}
		b, _ := json.Marshal(v) // compact: every byte is a token for the AI
		return map[string]any{"content": []any{map[string]any{"type": "text", "text": string(b)}}}
	}
	return map[string]any{"content": []any{map[string]any{"type": "text", "text": "error: no tool " + name}}, "isError": true}
}
