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

How a step ended is its condition. A success is `exit:0`. A failure is told
apart by more than its exit code, because one code covers many reasons and
a repair for one is wrong for another:

1. **A check.** The AI can give a step checks
   (`{label: "conflict", pattern: "CONFLICT"}`): the first pattern that
   matches the output names the outcome, `exit:1:conflict`. Checks stay with
   the node, and apply to successes too (`exit:0:empty`).
2. **The error message.** Without a matching check, a failure gets a
   signature made from the last three lines of its output, with what changes
   from run to run taken out: quoted names become `Q`, paths and file names
   `P`, numbers and ids `N`, and the values of the request's slots `V`. The
   condition is `exit:1:~3fa2c1`, six hex digits of the signature's hash.
   The node keeps the text, so plans and drawings show what the branch is
   for.
3. **The exit code alone**, `exit:1`, when the step printed nothing.

A failure whose condition has no trusted edge goes to the AI. The AI can
also store a branch for an exit code as a whole (`mesh_extend` with
`when: "exit:1"`): it is used for every failure with that code that has no
branch of its own.

If a failure's message differs on every run in a way the signature does not
remove, its branch is never seen twice and stays with the AI. A check with a
pattern for the stable part of the message fixes that.

## Loops

A pipeline may come back to a step: check, repair, check again. One run
runs the same script at most `max_repeats` times (3 by default); after
that ScriptMesh stops replaying and hands the run to the AI, with the
outputs so far. `max_steps` bounds the run as a whole.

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
what was spent. Whether or not tokens are reported, every finished run
counts its steps as decided by the AI or run by ScriptMesh from the map
(`scriptmesh stats`, `mesh_stats`): the second number is the planning the
AI did not have to do.

## Files

| File | Content |
|---|---|
| `mesh.json` | nodes, intents with their edges and counts, aliases |
| `scriptmesh.json` | configuration |
| `pending/<run>.json` | runs in progress, shared between the AI and ScriptMesh |
| `runs.jsonl` | one line per finished run: request, steps, outputs' ends, tokens |

Step outputs are kept only as their last 4 KB, after what looks like a
secret was cut out: private key blocks, tokens with a known shape (cloud
access keys, source-host tokens, API keys, signed web tokens), `Bearer` and
`Basic` values, passwords in URLs, and the values given to names such as
`password`, `token`, `secret` or `api_key`. This is a pattern match, not a
guarantee: treat the directory like a shell history all the same. The files
are created readable by their owner only (0600, directories 0700).

Scripts are kept as written, since they are run again. A script with a
secret written into it is therefore not kept: `mesh_teach` and `mesh_extend`
refuse it, and a run in which the AI executed one is finished without being
added to the map. A script that reads the secret when it runs
(`"$API_TOKEN"`, `$(cat key)`) is kept like any other.

## Forgetting

- A continuation that never became trusted and was not seen for 30 days is
  dropped when its intent is next learned, with the nodes nothing uses any
  more. Scripts that differ on every run (a date, an id from an earlier
  output) would otherwise pile up.
- A run in progress that nobody touched for 7 days is removed when the next
  run starts.
- `mesh_forget` removes an intent.
