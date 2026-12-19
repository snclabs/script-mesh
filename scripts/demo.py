#!/usr/bin/env python3
"""Plays an AI client against the real scriptmesh binary over MCP (stdio).

The "AI" here is a script: it makes the tool calls an AI would make. For each
run of the same request it counts what the AI side had to do: tool calls,
bytes it wrote (its tool calls) and bytes it had to read (the results). Bytes
divided by four is a rough token count of that exchange; the AI's own
reasoning is not counted, so the real difference is larger.

    sh scripts/build.sh && python3 scripts/demo.py
"""
import json, os, subprocess, sys, tempfile

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
BIN = os.path.join(ROOT, "dist", "host", "scriptmesh")


class Client:
    def __init__(self, home, work):
        env = dict(os.environ, SCRIPTMESH_HOME=home)
        self.p = subprocess.Popen([BIN, "mcp"], stdin=subprocess.PIPE, stdout=subprocess.PIPE, cwd=work, env=env, text=True)
        self.n = 0
        self.calls = self.sent = self.read = 0
        self.rpc("initialize", {"protocolVersion": "2025-06-18", "capabilities": {}, "clientInfo": {"name": "demo", "version": "1"}})
        self.p.stdin.write(json.dumps({"jsonrpc": "2.0", "method": "notifications/initialized"}) + "\n")
        self.p.stdin.flush()

    def rpc(self, method, params):
        self.n += 1
        line = json.dumps({"jsonrpc": "2.0", "id": self.n, "method": method, "params": params}, ensure_ascii=False)
        self.p.stdin.write(line + "\n")
        self.p.stdin.flush()
        return line, self.p.stdout.readline()

    def tool(self, tool_name, **args):
        name = tool_name
        sent, got = self.rpc("tools/call", {"name": name, "arguments": args})
        res = json.loads(got)["result"]
        text = res["content"][0]["text"]
        self.calls += 1
        self.sent += len(json.dumps({"name": name, "arguments": args}, ensure_ascii=False).encode())
        self.read += len(text.encode())
        if res.get("isError"):
            sys.exit("tool error: " + text)
        return json.loads(text)

    def take(self):
        c = (self.calls, self.sent, self.read)
        self.calls = self.sent = self.read = 0
        return c

    def close(self):
        self.p.stdin.close()
        self.p.wait()


rows = []


def row(label, who, c):
    calls, sent, read = c
    rows.append((label, who, calls, sent, read, (sent + read) // 4))


def who(reports):
    by = [s["by"] for r in reports for s in r.get("ran", [])]
    return "%d by ScriptMesh, %d by the AI" % (by.count("scriptmesh"), by.count("ai"))


STEPS = ["test -f notes.txt", "mkdir -p out", "cp notes.txt out/notes.txt", "tar czf docs.tgz out", "wc -c docs.tgz"]
REQUEST = "package the docs"

with tempfile.TemporaryDirectory() as tmp:
    home, work = os.path.join(tmp, "mesh"), os.path.join(tmp, "project")
    os.makedirs(work)
    notes = os.path.join(work, "notes.txt")
    open(notes, "w").write("release notes\n")
    ai = Client(home, work)

    # Runs 1 and 2: the map does not know the request; the AI does every step.
    for n in (1, 2):
        reps = [ai.tool("mesh_run", request=REQUEST)]
        for s in STEPS:
            reps.append(ai.tool("mesh_exec", run_id=reps[0]["run_id"], script=s))
        ai.tool("mesh_finish", run_id=reps[0]["run_id"], success=True)
        row("%d. %s" % (n, "first time" if n == 1 else "second time (confirms the pattern)"), who(reps), ai.take())

    # Run 3: one call; ScriptMesh runs the whole pipeline.
    rep = ai.tool("mesh_run", request=REQUEST)
    assert rep["status"] == "done", rep
    row("3. third time", who([rep]), ai.take())

    # Runs 4 and 5: a new situation (the notes file is missing). ScriptMesh
    # runs the check, it fails, the map has no branch: the AI repairs it,
    # runs the next step, and ScriptMesh takes the rest.
    for n in (4, 5):
        os.remove(notes)
        rep = ai.tool("mesh_run", request=REQUEST)
        assert rep["status"] == "handoff", rep
        reps = [rep]
        reps.append(ai.tool("mesh_exec", run_id=rep["run_id"], script="printf 'draft\\n' > notes.txt", name="write placeholder notes"))
        nxt = ai.tool("mesh_exec", run_id=rep["run_id"], script=STEPS[1])
        reps.append(nxt)
        assert nxt["status"] == "ready", nxt
        reps.append(ai.tool("mesh_continue", run_id=rep["run_id"]))
        assert reps[-1]["status"] == "done", reps[-1]
        row("%d. new situation: notes missing%s" % (n, "" if n == 4 else " (again)"), who(reps), ai.take())

    # Run 6: the same situation; the branch is on the map now.
    os.remove(notes)
    rep = ai.tool("mesh_run", request=REQUEST)
    assert rep["status"] == "done", rep
    row("6. notes missing, third time", who([rep]), ai.take())

    # The layout the AI can ask for, and the map as a diagram.
    plan = ai.tool("mesh_explain", request=REQUEST)
    graph = ai.tool("mesh_graph")
    stats = ai.tool("mesh_stats")
    ai.close()

print("| Run | Steps run | AI tool calls | Bytes the AI wrote | Bytes the AI read | ~tokens |")
print("|---|---|---|---|---|---|")
for r in rows:
    print("| %s | %s | %d | %d | %d | %d |" % r)
print()
print("Pipeline for %r after these runs (complete without the AI: %s):" % (REQUEST, plan["complete"]))
print()
print("```mermaid")
print(graph["mermaid"].rstrip())
print("```")
print()
print("Map: %(intents)d intent, %(nodes)d steps, %(trusted_edges)d of %(edges)d edges trusted; runs: %(ai_runs)d by the AI, %(assisted_runs)d shared, %(replayed_runs)d by ScriptMesh alone." % stats)
