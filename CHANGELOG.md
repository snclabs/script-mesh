# Changelog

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
