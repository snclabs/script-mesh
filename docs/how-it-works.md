# How the map learns and runs

## A run, step by step

1. **Match.** The request is split into words. It matches an intent by a
   remembered wording, or by the template that fits with the fewest slots.
2. **Replay.** From `START`, ScriptMesh looks up the trusted edge for the
   current position and condition, runs that node's script, classifies how it
   ended, and repeats. Reaching `END` finishes the run.
3. **Hand over.** When there is no trusted edge for the position and
   condition, ScriptMesh stops and tells the AI what ran, how the last step
   ended, and (for a known intent) the layout of the pipeline around it.
4. **The AI's part.** Each script the AI runs through `mesh_exec`, or reports
   with `mesh_record`, becomes the next step of the run. After each one
   ScriptMesh says whether the map knows how to go on (`ready`); if so the AI
   calls `mesh_continue` and ScriptMesh takes the rest.
5. **Learn.** `mesh_finish` (or reaching `END`) adds the run to the map.

## What a finished run changes

For every step, in order: the node for its script is found or created, and
the edge *(previous node, how it ended) → this node* is counted once more.
The last step gets an edge to `END`. An edge whose count reaches
`promote_after` becomes trusted. Nothing else is inferred.

So a new situation becomes a branch in exactly the same way as the main
path: the failing step's condition (`exit:1`) gets an edge to the step the
AI ran next, and after it was seen often enough ScriptMesh follows it.

When several different continuations become trusted for one position and
condition, the one seen most often (then most recently) is followed.

## Conditions

How a step ended is `exit:<code>`. When one exit code can mean two things,
the AI can give the step checks (`{label: "conflict", pattern: "CONFLICT"}`):
the first pattern that matches the output adds its label,
`exit:1:conflict`. Checks stay with the node.

## Templates are proven, not guessed

A request with no match is carried out by the AI. When it is finished,
ScriptMesh looks for intents of the same length that differ in at most three
words, and walks the intent's trusted path alongside the run:

- every script of the run equals the intent's script with the differing
  words replaced, and every differing word shows in a script → the words are
  parameters: the intent becomes a template with slots (`{p1}`, `{p2}`), and
  its scripts get `{{p1}}`, `{{p2}}`;
- the scripts are identical → only the wording differs: the request is
  remembered as an alias of the intent;
- anything else → the request is its own intent.

A slot value is put into a script as text. It must be a plain name: letters,
digits and `. _ : / @ = + , -`, not starting with `-`, at most 200
characters. A request with any other value is not replayed; the AI does it.

## Token accounts

`mesh_finish` takes the tokens the AI spent on the run, when it knows them.
For each intent ScriptMesh keeps the average of the runs the AI did alone; a
run done by ScriptMesh alone, or shared, is credited with that average minus
what was spent. Without reported tokens the counts of runs and steps are
still kept (`scriptmesh stats`).

## Files

| File | Content |
|---|---|
| `mesh.json` | nodes, intents with their edges and counts, aliases |
| `scriptmesh.json` | configuration |
| `pending/<run>.json` | runs in progress, shared between the AI and ScriptMesh |
| `runs.jsonl` | one line per finished run: request, steps, outputs' ends, tokens |

Step outputs are kept only as their last 4 KB. They may contain whatever the
scripts print: treat the directory like a shell history.
