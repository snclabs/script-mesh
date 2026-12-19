# MCP server

`scriptmesh mcp [--dir DIR]` speaks the Model Context Protocol on standard
input and output: JSON-RPC 2.0, one message per line. It implements
`initialize`, `ping`, `tools/list` and `tools/call`. The `initialize` result
carries instructions that tell the AI how the work is shared.

Every tool result is one JSON text. A tool's own failure is a result with
`isError: true` and a message, so the AI can read it and react.

## Tools

### mesh_run
`{request, same_as?, params?, allow_destructive?}` → a report.

```json
{"run_id": "r_1a2b3c4d5e6f", "status": "done", "intent": "i_0a1f8f0fff", "template": "package the docs",
 "ran": [{"node": "n_57af8976c8", "script": "test -f notes.txt", "exit": 0, "cond": "exit:0", "ms": 3, "by": "scriptmesh"}],
 "next": "Nothing: ScriptMesh ran this request to the end.",
 "learned": {"intent": "i_0a1f8f0fff", "mode": "replay", "saved_tokens": 0}}
```

| `status` | Meaning | The AI then |
|---|---|---|
| `done` | ScriptMesh reached the end | reports the result |
| `handoff` | the map ends after the steps in `ran` | does the rest: `mesh_exec` / `mesh_record`, then `mesh_finish` |
| `unknown` | the map does not know the request | does it all the same way |
| `blocked` | the next script looks destructive (`blocked_script`) | asks the user, then `mesh_continue` with `allow_destructive` |

With `handoff` and `blocked` the report carries `plan`: the layout of the
intent's pipeline (steps, branches with their conditions and whether each is
trusted, the main path; a branch for one error message carries `meaning`,
the message). Outputs of earlier successful steps are shortened to their
last 600 bytes; the last step keeps up to 4 KB. What looks like a secret is
cut out of every output.

A `handoff` can also mean that the pipeline came back to the same script
`max_repeats` times: `next` says so, and the AI decides how to go on.

### mesh_exec
`{run_id, script, name?, checks?, allow_destructive?}` → a report for that
one step, with `status` `active` (go on), `ready` (the map knows the rest:
call `mesh_continue`, or `mesh_finish` when the pipeline ends there) or
`blocked`.

### mesh_record
`{run_id, steps: [{script, exit, output?, name?, checks?}]}` → as
`mesh_exec`, for steps the AI ran with its own tools.

### mesh_continue
`{run_id, allow_destructive?}` → a report like `mesh_run`.

### mesh_finish
`{run_id, success, tokens?}` → a report with `learned`: the intent, whether
it is new, a template that was proven (`generalized`), an alias that was
added, new nodes, the edges that are now trusted (`promoted`), and tokens
saved. A run in which a script had a secret written into it is finished
without being added to the map; `next` says so.

### mesh_explain
`{request}` → the plan for a request without running anything, with a
Mermaid `diagram`. `known: false` when the map has no pipeline for it.

### mesh_graph, mesh_intents, mesh_stats
The whole map as Mermaid (optionally one `intent`), the list of intents, and
the counts. In the drawing of the whole map each pipeline has a mark (①, ②,
...); a step several pipelines share is drawn once with a thick border, and
where pipelines part after the same step and result, each arrow carries the
marks of those that take it.

### mesh_teach
`{request, steps: [{script, name?, checks?}], trust?}` stores a pipeline.
The request may be a template: `ship {pkg}` with scripts using `{{pkg}}`.

### mesh_extend
`{intent, after, when?, steps?, then?, trust?}` stores what follows node
`after` (or `START`) when it ends with `when` (default `exit:0`): the steps,
then `then` (a node id, `END`, or empty to hand over to the AI).

`when` for a failure is the `cond` reported for the step: `exit:1:conflict`
(a check), `exit:1:~3fa2c1` (one error message), or the exit code alone,
`exit:1`, which stands for every failure with that code that has no branch
of its own.

Neither tool stores a script with a secret written into it; the error says
so without repeating the secret.

### mesh_forget
`{intent}` removes an intent and the nodes only it used.
