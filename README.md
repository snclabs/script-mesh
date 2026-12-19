# ScriptMesh

**A map of the script pipelines your AI runs, so the AI does not have to plan the same work twice.**

[한국어](README.ko.md)

When an AI carries out a request it runs shell scripts, one after the other,
deciding each next step from the result of the last. For a request it has
carried out before, that planning is the same every time, and it costs tokens
every time.

ScriptMesh shares that work with the AI. It records which scripts were run
for which request, keeps them as a graph of pipelines with a branch for each
outcome, and from then on runs the part of a request the graph knows by
itself. The AI is only needed where the graph ends: a new request, or a new
situation in a known one. What the AI does there is added to the graph, and
becomes ScriptMesh's part once it has been seen often enough.

```mermaid
sequenceDiagram
    participant U as User
    participant A as AI
    participant S as ScriptMesh
    U->>A: "package the docs"
    A->>S: mesh_run(request)
    Note over S: runs every step the map knows,<br/>branching on each result
    alt the map reaches the end
        S-->>A: done + results
    else the map ends at a new situation
        S-->>A: handoff: what ran, where it stopped
        A->>S: mesh_exec(script) ... the AI's own steps
        S-->>A: ready: the map knows the rest
        A->>S: mesh_continue
        S-->>A: done + results
    end
    Note over S: the run is added to the map
    A->>U: result
```

## What the map looks like

After the demo below, the map of one request is this. Solid arrows are run by
ScriptMesh without the AI; a step that fails in a way the map has not seen is
handed to the AI.

```mermaid
flowchart TD
  S(["package the docs"]) --> n1["test -f notes.txt"]
  n1 -->|"ok"| n2["mkdir -p out"]
  n1 -->|"exit:1"| n6["write placeholder notes"]
  n6 -->|"ok"| n2
  n2 -->|"ok"| n3["cp notes.txt out/notes.txt"]
  n3 -->|"ok"| n4["tar czf docs.tgz out"]
  n4 -->|"ok"| n5["wc -c docs.tgz"]
  n5 -->|"ok"| E(["done"])
```

- A **step** (node) is one script. The same script used by several pipelines
  is one node, which is what makes the map a mesh.
- An **intent** is a kind of request, such as `deploy {p1} to {p2}`, with its
  own path through the steps from start to end.
- An **edge** says "after this step ended this way, that step came next".
  The way a step ended is its exit code, optionally with a label read from
  its output (`exit:1:conflict`), so one step can branch several ways.
- Every edge counts how often it was seen. It is **trusted**, and run without
  the AI, after `promote_after` sightings (2 by default).

## What it saves

`scripts/demo.py` plays an AI client against the real binary over MCP and
counts what the AI side has to do for the same request
([docs/evidence/demo.md](docs/evidence/demo.md)):

| Run | Steps run | AI tool calls | ~tokens exchanged |
|---|---|---|---|
| 1. first time | 5 by the AI | 7 | 623 |
| 2. second time (confirms the pattern) | 5 by the AI | 7 | 982 |
| 3. third time | **5 by ScriptMesh** | **1** | **218** |
| 4. new situation: a file is missing | 4 by ScriptMesh, 2 by the AI | 4 | 796 |
| 5. the same situation again | 4 by ScriptMesh, 2 by the AI | 4 | 878 |
| 6. the same situation, third time | **6 by ScriptMesh** | **1** | **256** |

The token column is the bytes of the tool calls and results divided by four.
It does not include the AI's own reasoning between steps, which a replayed
run also avoids, so the real difference is larger. The "AI" in the demo is a
script; no run with a real model is recorded here.

## How it decides that two requests are the same

ScriptMesh never guesses that requests are alike. A request matches a
pipeline in three ways only:

1. **The same words.** Case, spacing and final punctuation are ignored.
2. **A proven template.** `deploy api to staging` is known. Then
   `deploy web to prod` is carried out by the AI, and its scripts turn out to
   be the known scripts with `api`→`web` and `staging`→`prod`. That proves
   `deploy {p1} to {p2}`; `deploy billing to qa` is then run without the AI,
   although it was never seen. Values are put into scripts only when they are
   plain names (letters, digits, `. _ : / @ = + , -`); anything else is not
   replayed.
3. **Other wording, same work.** The AI carried out `run all tests` with
   exactly the steps of `run the tests`: the wording is remembered as that
   request. The AI can also say so directly (`same_as`).

The AI can store what it knows outright: `mesh_teach` for a whole pipeline
(also as a template, `ship {pkg}`), `mesh_extend` for what follows a step
under a condition.

## Connect it to your AI

ScriptMesh is an MCP server (JSON-RPC over standard input and output).

```bash
sh scripts/build.sh                                   # dist/host/scriptmesh
claude mcp add scriptmesh -- /path/to/scriptmesh mcp --dir /path/to/project/.scriptmesh
```

or, for clients configured with JSON:

```json
{"mcpServers": {"scriptmesh": {"command": "/path/to/scriptmesh", "args": ["mcp", "--dir", "/path/to/project/.scriptmesh"]}}}
```

On connecting, the AI is told how the work is shared. Its tools:

| Tool | The AI uses it to |
|---|---|
| `mesh_run` | hand over a request; ScriptMesh runs what the map knows and says where it ends |
| `mesh_exec` | run one script of its own as the next step (run and recorded by ScriptMesh) |
| `mesh_record` | report steps it ran with its own tools |
| `mesh_continue` | let ScriptMesh go on when the map knows the rest |
| `mesh_finish` | end the run; it is added to the map |
| `mesh_explain` | see the layout of what ScriptMesh would do for a request: steps, branches, hand-over points, diagram |
| `mesh_graph`, `mesh_intents`, `mesh_stats` | see the whole map and what it saved |
| `mesh_teach`, `mesh_extend`, `mesh_forget` | store or remove pipelines directly |

Details: [docs/mcp.md](docs/mcp.md). How the map learns:
[docs/how-it-works.md](docs/how-it-works.md).

## By hand

The same steps work from a shell, which is also how to try it without an AI:

```bash
scriptmesh run "make a report"           # exit 3: the map does not know it yet; prints a run id
scriptmesh exec r_1a2b3c -- "echo data > report.txt"
scriptmesh exec r_1a2b3c -- "wc -c report.txt"
scriptmesh finish r_1a2b3c --tokens 500
# ... once more, and then:
scriptmesh run "make a report"           # exit 0: both steps run from the map
scriptmesh explain "make a report"       # the pipeline, branch by branch
scriptmesh graph                         # Mermaid
scriptmesh stats
```

## Safety

- Only finished, successful runs change the map. A failed run changes nothing.
- A step is run without the AI only after it was seen `promote_after` times
  in the same place, or stored by the AI with `trust`.
- A script that looks destructive (`rm -rf`, `git push --force`,
  `DROP TABLE`, `kubectl delete`, …) is never run from the map, or for the
  AI, without an explicit go-ahead (`allow_destructive`), unless the
  configuration allows it.
- A condition the map has not seen is not guessed at: the work goes back to
  the AI.
- ScriptMesh runs scripts with the rights of the user who started it. It is
  a tool for the person or agent at the keyboard, not a sandbox.

## Configuration

`scriptmesh.json` in the map's directory (`scriptmesh init` writes it):

| Setting | Default | |
|---|---|---|
| `promote_after` | 2 | sightings before a step is run without the AI |
| `max_steps` | 50 | bound on one run (pipelines may loop) |
| `step_timeout_seconds` | 600 | a script running longer is stopped |
| `shell` | `["sh", "-c"]` (`cmd /C` on Windows) | how scripts are run |
| `work_dir` | where scriptmesh was started | where scripts run |
| `allow_destructive` | false | run destructive-looking scripts without asking |

The map is `mesh.json`, a readable JSON file; finished runs are logged in
`runs.jsonl`.

## Status

Version 0.1.0. Standard library only, no dependencies; builds for Linux,
macOS and Windows. Tests and the demo ran on Linux; nothing was run on macOS
or Windows, and no run with a real AI model is recorded
([docs/evidence](docs/evidence/README.md)).

## License

Apache License 2.0.
