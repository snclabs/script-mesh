| Run | Steps run | AI tool calls | Bytes the AI wrote | Bytes the AI read | ~tokens |
|---|---|---|---|---|---|
| 1. first time | 0 by ScriptMesh, 5 by the AI | 7 | 628 | 1866 | 623 |
| 2. second time (confirms the pattern) | 0 by ScriptMesh, 5 by the AI | 7 | 628 | 3301 | 982 |
| 3. third time | 5 by ScriptMesh, 0 by the AI | 1 | 66 | 807 | 218 |
| 4. new situation: notes missing | 4 by ScriptMesh, 2 by the AI | 4 | 366 | 2820 | 796 |
| 5. new situation: notes missing (again) | 4 by ScriptMesh, 2 by the AI | 4 | 366 | 3149 | 878 |
| 6. notes missing, third time | 6 by ScriptMesh, 0 by the AI | 1 | 66 | 960 | 256 |

Pipeline for 'package the docs' after these runs (complete without the AI: True):

```mermaid
flowchart TD
  S_i_0a1f8f0fff(["package the docs"])
  n_57af8976c8["test -f notes.txt"]
  n_04530fa001["mkdir -p out"]
  n_079b997c38["write placeholder notes"]
  n_c796c402b9["cp notes.txt out/notes.txt"]
  n_6f0430fe6b["tar czf docs.tgz out"]
  n_1f5ba38645["wc -c docs.tgz"]
  E_i_0a1f8f0fff(["done"])
  S_i_0a1f8f0fff --> n_57af8976c8
  n_57af8976c8 -->|"ok"| n_04530fa001
  n_57af8976c8 -->|"exit:1"| n_079b997c38
  n_04530fa001 -->|"ok"| n_c796c402b9
  n_079b997c38 -->|"ok"| n_04530fa001
  n_c796c402b9 -->|"ok"| n_6f0430fe6b
  n_6f0430fe6b -->|"ok"| n_1f5ba38645
  n_1f5ba38645 -->|"ok"| E_i_0a1f8f0fff
```

Map: 1 intent, 6 steps, 8 of 8 edges trusted; runs: 2 by the AI, 2 shared, 2 by ScriptMesh alone.
