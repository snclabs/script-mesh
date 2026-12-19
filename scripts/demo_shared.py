#!/usr/bin/env python3
"""Several requests that share work and then part, against the real binary.

Three kinds of request do the same steps first (pull, install, test). Then
one is done, one builds, one builds and deploys. A merge conflict is repaired
the same way whichever request meets it; a failed health check, met in the
deploy pipeline only, is handled by the AI twice and is a branch of that
pipeline afterwards. The project's tools are played by a stand-in script
(./ci) whose behaviour depends on marker files; the "AI" is this script.

    sh scripts/build.sh && python3 scripts/demo_shared.py
"""
import json, os, subprocess, sys, tempfile

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
BIN = os.path.join(ROOT, "dist", "host", "scriptmesh")

CI = """#!/bin/sh
case "$1" in
pull) if [ -f conflict ]; then echo "CONFLICT (content): Merge conflict in go.sum"; exit 1; fi; echo "Already up to date." ;;
rebase) mv conflict resolved; echo "rebased" ;;
install|test|build|image) echo "$1 $2 ok" ;;
rollout) echo "rollout $2 -> $3" ;;
health) if [ -f unhealthy ]; then echo "health check failed: $2 on $3 answers 503"; exit 1; fi; echo "healthy" ;;
rollback) mv unhealthy recovered; echo "rolled back $2 on $3" ;;
notify) echo "told the team about $2" ;;
esac
"""


class Client:
    def __init__(self, home, work):
        self.p = subprocess.Popen([BIN, "mcp"], stdin=subprocess.PIPE, stdout=subprocess.PIPE, cwd=work,
                                  env=dict(os.environ, SCRIPTMESH_HOME=home), text=True)
        self.n = self.calls = 0
        self.rpc("initialize", {"protocolVersion": "2025-06-18", "capabilities": {}, "clientInfo": {"name": "demo", "version": "1"}})
        self.p.stdin.write(json.dumps({"jsonrpc": "2.0", "method": "notifications/initialized"}) + "\n")
        self.p.stdin.flush()

    def rpc(self, method, params):
        self.n += 1
        self.p.stdin.write(json.dumps({"jsonrpc": "2.0", "id": self.n, "method": method, "params": params}) + "\n")
        self.p.stdin.flush()
        return json.loads(self.p.stdout.readline())

    def tool(self, tool_name, **args):
        res = self.rpc("tools/call", {"name": tool_name, "arguments": args})["result"]
        text = res["content"][0]["text"]
        if res.get("isError"):
            sys.exit("tool error: " + text)
        self.calls += 1
        return json.loads(text)

    def take(self):
        c, self.calls = self.calls, 0
        return c


rows = []


def ran(reports):
    by = [s["by"] for r in reports for s in r.get("ran", [])]
    out = []
    if by.count("scriptmesh"):
        out.append("%d by ScriptMesh" % by.count("scriptmesh"))
    if by.count("ai"):
        out.append("%d by the AI" % by.count("ai"))
    return ", ".join(out)


with tempfile.TemporaryDirectory() as tmp:
    home, work = os.path.join(tmp, "mesh"), os.path.join(tmp, "project")
    os.makedirs(work)
    with open(os.path.join(work, "ci"), "w") as f:
        f.write(CI)
    os.chmod(os.path.join(work, "ci"), 0o755)
    mark = lambda name: open(os.path.join(work, name), "w").close()
    ai = Client(home, work)

    # The AI stores what it knows to be routine: three pipelines that begin
    # with the same steps, and what to do about a conflict in each of them.
    trunk = [{"script": "./ci pull", "name": "git pull", "checks": [{"label": "conflict", "pattern": "CONFLICT"}]},
             {"script": "./ci install {{svc}}", "name": "install"}, {"script": "./ci test {{svc}}", "name": "test"}]
    build = {"script": "./ci build {{svc}}", "name": "build"}
    for request, steps in [
        ("test {svc}", trunk),
        ("build {svc}", trunk + [build]),
        ("deploy {svc} to {env}", trunk + [build, {"script": "./ci image {{svc}}", "name": "image"},
                                           {"script": "./ci rollout {{svc}} {{env}}", "name": "roll out"},
                                           {"script": "./ci health {{svc}} {{env}}", "name": "health check"}]),
    ]:
        t = ai.tool("mesh_teach", request=request, steps=steps, trust=True)
        ai.tool("mesh_extend", intent=t["intent"], after=t["nodes"][0], when="exit:1:conflict",
                steps=[{"script": "./ci rebase", "name": "rebase"}], then=t["nodes"][1], trust=True)
    rows.append(("the AI stores three pipelines and the conflict branch", "", "", ai.take()))

    def alone(request, situation):
        rep = ai.tool("mesh_run", request=request)
        assert rep["status"] == "done", rep
        rows.append((request, situation, ran([rep]), ai.take()))

    alone("test api", "")
    alone("build web", "")
    alone("deploy api to staging", "")
    mark("conflict")
    alone("build api", "merge conflict")
    mark("conflict")
    alone("test web", "merge conflict")

    # A new situation in one pipeline: the health check fails. Twice the AI
    # rolls back and tells the team; ScriptMesh does the seven steps before.
    for service in ("api", "web"):
        mark("unhealthy")
        rep = ai.tool("mesh_run", request="deploy %s to prod" % service)
        assert rep["status"] == "handoff", rep
        reps = [rep,
                ai.tool("mesh_exec", run_id=rep["run_id"], script="./ci rollback %s prod" % service, name="roll back"),
                ai.tool("mesh_exec", run_id=rep["run_id"], script="./ci notify %s" % service, name="tell the team")]
        ai.tool("mesh_finish", run_id=rep["run_id"], success=True)
        rows.append(("deploy %s to prod" % service, "health check fails (new)", ran(reps), ai.take()))
    mark("unhealthy")
    alone("deploy billing to prod", "health check fails")

    graph = ai.tool("mesh_graph")["mermaid"]
    stats = ai.tool("mesh_stats")
    ai.p.stdin.close()
    ai.p.wait()

print("| Request | Situation | Steps run | AI tool calls |")
print("|---|---|---|---|")
for r in rows:
    print("| %s | %s | %s | %d |" % r)
print()
print("The whole map after these runs, as `mesh_graph` draws it:")
print()
print("```mermaid")
print(graph.rstrip())
print("```")
print()
print("Map: %(intents)d intents, %(nodes)d steps (%(shared_nodes)d shared by several pipelines), %(trusted_edges)d of %(edges)d edges trusted. "
      "Steps: %(steps_by_scriptmesh)d run by ScriptMesh from the map, %(steps_by_ai)d decided by the AI." % stats)
