# ScriptMesh

**A map of the script pipelines your AI runs, so the AI does not have to plan the same work twice.**

[Website](https://snclabs.github.io/script-mesh/) · [한국어](README.ko.md)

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
  A success is `exit:0`. A failure is told apart by more than its exit
  code, because one code covers many reasons: by a label the AI gave it
  (`exit:1:conflict`), or else by its error message (`exit:1:~3fa2c1`). So
  one step can branch several ways, and a repair learned for one failure is
  not replayed for another.
- Every edge counts how often it was seen. It is **trusted**, and run without
  the AI, after `promote_after` sightings (2 by default).

## Shared work, then different work

Requests of different kinds often begin with the same work and part later.
In the map a step is one node however many pipelines use it, so pipelines
run together as far as they agree and split where they stop agreeing. Here
three kinds of request, `test {svc}`, `build {svc}` and
`deploy {svc} to {env}`, all pull, install and test first; then ③ is done,
① builds, and ② builds, makes an image, rolls it out and checks its health.

```mermaid
flowchart TD
  S_i_6968045328(["① build {svc}"])
  S_i_754934f225(["② deploy {svc} to {env}"])
  S_i_e76c574c69(["③ test {svc}"])
  n_b77014c0ae["git pull"]
  n_8fd637f786["install"]
  n_9fd05238b3["rebase"]
  n_91d3d25858["test"]
  n_4ebe1e0f80["build"]
  n_3633aacdaa["image"]
  n_8f9592e3ac["roll out"]
  n_6cf87e0cdd["health check"]
  n_c0cc05dbb4["roll back"]
  n_4dcef5079c["tell the team"]
  E_i_6968045328(["done ①"])
  E_i_754934f225(["done ②"])
  E_i_e76c574c69(["done ③"])
  classDef shared stroke-width:3px
  class n_b77014c0ae,n_8fd637f786,n_9fd05238b3,n_91d3d25858,n_4ebe1e0f80 shared
  S_i_6968045328 --> n_b77014c0ae
  n_b77014c0ae -->|"ok"| n_8fd637f786
  n_b77014c0ae -->|"exit:1:conflict"| n_9fd05238b3
  n_8fd637f786 -->|"ok"| n_91d3d25858
  n_9fd05238b3 -->|"ok"| n_8fd637f786
  n_91d3d25858 -->|"ok ①②"| n_4ebe1e0f80
  n_4ebe1e0f80 -->|"ok ①"| E_i_6968045328
  S_i_754934f225 --> n_b77014c0ae
  n_4ebe1e0f80 -->|"ok ②"| n_3633aacdaa
  n_3633aacdaa -->|"ok"| n_8f9592e3ac
  n_8f9592e3ac -->|"ok"| n_6cf87e0cdd
  n_6cf87e0cdd -->|"ok"| E_i_754934f225
  n_6cf87e0cdd -->|"exit:1 · health check failed: V on V answers N"| n_c0cc05dbb4
  n_c0cc05dbb4 -->|"ok"| n_4dcef5079c
  n_4dcef5079c -->|"ok"| E_i_754934f225
  S_i_e76c574c69 --> n_b77014c0ae
  n_91d3d25858 -->|"ok ③"| E_i_e76c574c69
```

- A **thick border** is a step several pipelines share. It is drawn once.
- **①②③ on an arrow** show where pipelines part: after the same step with
  the same result, ③ is done while ① and ② go on to build.
- The **conflict branch** sits in the shared part. Whichever request meets a
  merge conflict, the work is rebased and rejoins the pipeline at `install`.
- The **failed health check** belongs to the deploy pipeline only. Nobody
  stored it: the AI handled it twice (roll back, tell the team) and it
  became a branch. Its label is the error message it stands for, with the
  request's values as `V` and numbers as `N`; a different failure with the
  same exit code is not this branch and goes to the AI.

This is what `scriptmesh graph` printed after `scripts/demo_shared.py`, in
which a stand-in script plays the project's tools
([docs/evidence/shared.md](docs/evidence/shared.md)):

| Request | Situation | Steps run | AI tool calls |
|---|---|---|---|
| `test api` | | 3 by ScriptMesh | 1 |
| `build web` | | 4 by ScriptMesh | 1 |
| `deploy api to staging` | | 7 by ScriptMesh | 1 |
| `build api` | merge conflict | 5 by ScriptMesh | 1 |
| `deploy api to prod` | health check fails, first time | 7 by ScriptMesh, 2 by the AI | 4 |
| `deploy web to prod` | health check fails, second time | 7 by ScriptMesh, 2 by the AI | 4 |
| `deploy billing to prod` | health check fails | **9 by ScriptMesh** | **1** |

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
  the AI. That includes a failure with a known exit code and another error
  message.
- A pipeline may loop (check, repair, check again). When one run comes back
  to the same script more than `max_repeats` times, ScriptMesh stops and
  hands over instead of going round.
- What looks like a secret (passwords, tokens, keys, credentials in URLs) is
  cut out of step outputs before they are returned or stored. A script with
  a secret written into it is run when the AI asks, but neither it nor its
  run is remembered; a script that reads the secret from the environment
  (`"$API_TOKEN"`) is. The map's files are readable by their owner only.
- ScriptMesh runs scripts with the rights of the user who started it. It is
  a tool for the person or agent at the keyboard, not a sandbox.

## Configuration

`scriptmesh.json` in the map's directory (`scriptmesh init` writes it):

| Setting | Default | |
|---|---|---|
| `promote_after` | 2 | sightings before a step is run without the AI |
| `max_steps` | 50 | bound on one run (pipelines may loop) |
| `max_repeats` | 3 | how often one run may run the same script before ScriptMesh hands over |
| `step_timeout_seconds` | 600 | a script running longer is stopped |
| `shell` | `["sh", "-c"]` (`cmd /C` on Windows) | how scripts are run |
| `work_dir` | where scriptmesh was started | where scripts run |
| `allow_destructive` | false | run destructive-looking scripts without asking |

The map is `mesh.json`, a readable JSON file; finished runs are logged in
`runs.jsonl`. A continuation seen once and not again for 30 days is dropped,
and so is a run nobody finished for 7 days.

## Status

Version 0.2.0. Standard library only, no dependencies; builds for Linux,
macOS and Windows. Tests and the demo ran on Linux; nothing was run on macOS
or Windows, and no run with a real AI model is recorded
([docs/evidence](docs/evidence/README.md)).

## License

Apache License 2.0.
