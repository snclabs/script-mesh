# Verification record — 0.1.0

Linux x86-64 (Ubuntu 26.04, Go 1.27.5), 2026-12-19. "PASS" means the check
ran and passed. What did not run is listed at the end.

| Check | Result |
|---|---|
| `gofmt -l .` empty, `go vet ./...` | PASS |
| Map (`internal/mesh`): promotion after `promote_after` sightings; a template proven from two requests and run for a third, unseen value; no template without proof; an alias proven by identical steps; a failure handled by the AI becoming a conditional branch; shared nodes; unsafe values refused; pipelines stored directly and extended under a condition; unfinished runs teaching nothing | PASS |
| Sessions (`internal/session`), with real scripts: the same request taken over on the third run with tokens credited; a proven template across runs; `same_as` and the remembered wording; hand-over at a new situation, the AI's steps, rejoining, and the branch run by ScriptMesh the third time; destructive scripts held until a go-ahead; failed runs changing nothing | PASS |
| MCP (`internal/mcp`): initialize with instructions, notifications unanswered, twelve tools with schemas, a full exchange of an AI client, teach and extend, errors as readable results | PASS |
| Runner and store: exit codes, missing shell, timeout, output kept to its end, destructive patterns; 20 concurrent updates all kept, configuration errors, run ids | PASS |
| Race detector, all packages | PASS |
| Real binary by hand (`scripts/smoke.sh`): exit codes 3 and 0, scripts really run, explain, graph, stats, teach with a new value, unsafe value, forget | PASS |
| Real binary over MCP (`scripts/demo.py`): see [demo.md](demo.md) | PASS |
| Cross-builds: linux, darwin, windows × amd64, arm64 | PASS |

## Not run

| Check | Why |
|---|---|
| A run with a real AI model connected over MCP | the demo client is a script that makes the calls an AI would make |
| Tests on macOS and Windows | cross-built only; two tests use `sh` scripts and are skipped on Windows |
| The `claude mcp add` command and JSON client configuration in the README | written from the MCP convention, not executed here |
