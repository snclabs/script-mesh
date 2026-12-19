| Request | Situation | Steps run | AI tool calls |
|---|---|---|---|
| the AI stores three pipelines and the conflict branch |  |  | 6 |
| test api |  | 3 by ScriptMesh | 1 |
| build web |  | 4 by ScriptMesh | 1 |
| deploy api to staging |  | 7 by ScriptMesh | 1 |
| build api | merge conflict | 5 by ScriptMesh | 1 |
| test web | merge conflict | 4 by ScriptMesh | 1 |
| deploy api to prod | health check fails (new) | 7 by ScriptMesh, 2 by the AI | 4 |
| deploy web to prod | health check fails (new) | 7 by ScriptMesh, 2 by the AI | 4 |
| deploy billing to prod | health check fails | 9 by ScriptMesh | 1 |

The whole map after these runs, as `mesh_graph` draws it:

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

Map: 3 intents, 10 steps (5 shared by several pipelines), 26 of 26 edges trusted. Steps: 46 run by ScriptMesh from the map, 4 decided by the AI.
