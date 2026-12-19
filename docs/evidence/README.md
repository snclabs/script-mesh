# Verification record — 0.2.0

Linux x86-64 (Ubuntu 26.04, Go 1.27.5), 2026-12-19. "PASS" means the check
ran and passed. What did not run is listed at the end.

| Check | Result |
|---|---|
| `gofmt -l .` empty, `go vet ./...` | PASS |
| Map (`internal/mesh`): promotion after `promote_after` sightings; a template proven from two requests and run for a third, unseen value; no template without proof; an alias proven by identical steps; a failure handled by the AI becoming a conditional branch; shared nodes; unsafe values refused; pipelines stored directly and extended under a condition; unfinished runs teaching nothing | PASS |
| Map, fixes of 0.2.0: one failure reason gives one condition whatever names, numbers and request values its message carries, another reason another condition; a learned repair not replayed for another failure; a branch for an exit code as a whole, used only where no trusted branch fits; `..` in a slot value refused; a repeated word proving no template; continuations seen once dropped after 30 days; secrets cut from outputs, scripts with a secret refused, scripts that read one from the environment accepted; three pipelines sharing five steps drawn once, with marks where they part; steps counted without reported tokens | PASS |
| Sessions (`internal/session`), with real scripts: the same request taken over on the third run with tokens credited; a proven template across runs; `same_as` and the remembered wording; hand-over at a new situation, the AI's steps, rejoining, and the branch run by ScriptMesh the third time; destructive scripts held until a go-ahead; failed runs changing nothing | PASS |
| Sessions, fixes of 0.2.0, with real scripts: a loop that ends runs to the end, one that does not is handed over after `max_repeats` and not restarted by `mesh_continue`; a secret in an output absent from the answer, the run file, the map and the log, and a run with a secret in a script not learned; files 0600, directory 0700; a repair replayed for the same failure with other numbers and not for another failure; three kinds of request sharing work, a conflict repaired in each, a failed health check learned as a branch of one pipeline and replayed for a new service; abandoned runs removed | PASS |
| MCP (`internal/mcp`): initialize with instructions, notifications unanswered, twelve tools with schemas, a full exchange of an AI client, teach and extend, errors as readable results | PASS |
| Runner and store: exit codes, missing shell, timeout, output kept to its end, destructive patterns; 20 concurrent updates all kept, configuration errors, run ids | PASS |
| Race detector, all packages | PASS |
| Real binary by hand (`scripts/smoke.sh`): exit codes 3 and 0, scripts really run, explain, graph, stats with step counts, a script with a secret refused, file mode 600, teach with a new value, unsafe value, forget | PASS |
| Real binary over MCP (`scripts/demo.py`): see [demo.md](demo.md) | PASS |
| Real binary over MCP, several pipelines (`scripts/demo_shared.py`): see [shared.md](shared.md) | PASS |
| The six Mermaid diagrams of `README.md` and `README.ko.md` parsed and rendered with Mermaid 10.9.1 in a browser | PASS |
| Cross-builds: linux, darwin, windows × amd64, arm64 | PASS |

## Not run

| Check | Why |
|---|---|
| A run with a real AI model connected over MCP | the demo client is a script that makes the calls an AI would make |
| Tests on macOS and Windows | cross-built only; the tests that use `sh` scripts are skipped on Windows |
| How the diagrams look on github.com | rendered locally with Mermaid, not viewed on GitHub itself |
| Secret patterns against real tool outputs | tested with written examples; the match is by pattern and can miss a secret of another shape |
| The `claude mcp add` command and JSON client configuration in the README | written from the MCP convention, not executed here |
