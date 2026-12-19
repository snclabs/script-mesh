# Changelog

## 0.2.0 — 2026-12-19

Fixes found in a review of 0.1.0, and a clearer drawing of the map.

- **Failures are told apart by their error message.** A condition was the
  exit code (plus a check label, when the AI gave one), so a repair learned
  for one failure was replayed for any failure with the same code. A failure
  now carries a signature of its message (`exit:1:~3fa2c1`), with names,
  paths, numbers and the request's values taken out. `mesh_extend` with an
  exit code alone stores a branch for every other failure with that code.
  A branch learned by 0.1.0 under a bare exit code is used only for a
  failure that prints nothing; other failures go to the AI and are learned
  again.
- **Loops end.** A run that comes back to the same script more than
  `max_repeats` times (3) is handed to the AI instead of running to
  `max_steps`.
- **Secrets stay out.** What looks like a secret is cut out of outputs
  before they are returned or stored; a script with a secret written into
  it is not stored. The map's files are created for their owner only.
- A slot value with `..` is not put into a script.
- A request in which the same word changes at two places no longer proves a
  template with two independent slots.
- Steps are counted as decided by the AI or run by ScriptMesh, so the map
  shows what it saved even when the AI reports no tokens.
- Continuations seen once and not again for 30 days, and runs nobody
  finished for 7 days, are removed.
- The drawing of the whole map marks each pipeline (①, ②, ...), draws
  shared steps and arrows once, shows where pipelines part, reads from the
  start downwards, and labels a failure branch with its message.

## 0.1.0 — 2026-12-19

First release.

- A map of script pipelines: nodes (scripts, shared between pipelines),
  intents (request templates) and conditional edges counted per sighting and
  trusted after `promote_after`.
- Work shared with an AI over MCP: `mesh_run`, `mesh_exec`, `mesh_record`,
  `mesh_continue`, `mesh_finish`; the layout of what ScriptMesh will do with
  `mesh_explain` and `mesh_graph`; pipelines stored directly with
  `mesh_teach` and `mesh_extend`.
- Templates and aliases proven from finished runs; slot values limited to
  plain names.
- Destructive-looking scripts held until a go-ahead; only finished runs
  change the map.
- Token accounts per intent; Mermaid and text views; a command line with the
  same steps as the MCP tools.
