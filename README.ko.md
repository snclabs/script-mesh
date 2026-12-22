# ScriptMesh

**AI가 실행하는 스크립트 파이프라인의 지도. 같은 일을 AI가 두 번 계획하지 않게 합니다.**

[웹사이트](https://snclabs.github.io/script-mesh/) · [English](README.md)

AI는 요청을 수행할 때 셸 스크립트를 하나씩 실행하고, 직전 결과를 보고 다음 단계를
정합니다. 전에 해 본 요청이라면 이 계획 과정은 매번 같고, 매번 토큰이 듭니다.

ScriptMesh는 그 작업을 AI와 나눠서 합니다. 어떤 요청에 어떤 스크립트가 실행됐는지
기록해서 결과별 분기를 가진 파이프라인 그래프로 저장하고, 그 뒤로는 그래프가 아는
구간을 직접 실행합니다. AI는 그래프가 끝나는 곳, 즉 새 요청이나 아는 요청의 새
상황에서만 필요합니다. 거기서 AI가 한 일은 그래프에 추가되고, 충분히 반복되면
ScriptMesh의 몫이 됩니다.

```mermaid
sequenceDiagram
    participant U as 사용자
    participant A as AI
    participant S as ScriptMesh
    U->>A: "문서 패키징해 줘"
    A->>S: mesh_run(요청)
    Note over S: 지도가 아는 단계를 모두 실행,<br/>결과마다 분기
    alt 지도가 끝까지 안다
        S-->>A: done + 결과
    else 새 상황에서 지도가 끝난다
        S-->>A: handoff: 실행한 것, 멈춘 지점
        A->>S: mesh_exec(스크립트) ... AI가 직접 하는 단계
        S-->>A: ready: 나머지는 지도가 안다
        A->>S: mesh_continue
        S-->>A: done + 결과
    end
    Note over S: 이번 실행을 지도에 추가
    A->>U: 결과
```

## 지도는 이렇게 생겼습니다

아래 데모를 마친 뒤 요청 하나의 지도입니다. 실선은 AI 없이 ScriptMesh가 실행하고,
지도에 없는 방식으로 실패한 단계는 AI에게 넘깁니다.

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

- **지점**(노드)은 스크립트 하나입니다. 여러 파이프라인이 같은 스크립트를 쓰면 지점은
  하나이고, 그래서 지도가 그물(mesh) 모양이 됩니다.
- **인텐트**는 요청의 종류입니다. 예: `deploy {p1} to {p2}`. 시작부터 끝까지 지점들을
  지나는 자기 경로를 갖습니다.
- **간선**은 "이 지점이 이렇게 끝난 뒤 저 지점이 이어졌다"는 기록입니다. 성공은
  `exit:0`입니다. 실패는 종료 코드만으로 구분하지 않습니다. 같은 코드에도 원인이
  여럿이기 때문입니다. AI가 붙인 라벨(`exit:1:conflict`)이 있으면 그것으로, 없으면
  오류 메시지(`exit:1:~3fa2c1`)로 구분합니다. 그래서 한 지점에서 여러 갈래로
  분기하고, 어떤 실패에 대해 배운 복구 절차를 다른 실패에 쓰지 않습니다.
- 간선마다 본 횟수를 셉니다. `promote_after`번(기본 2) 본 간선은 **신뢰**되어 AI 없이
  실행됩니다.

## 같은 작업을 하다가 갈라지는 모습

종류가 다른 요청도 앞부분은 같은 작업으로 시작하고 뒤에서 갈라지는 경우가 많습니다.
지도에서 지점은 몇 개의 파이프라인이 쓰든 하나이므로, 파이프라인들은 같은 구간을
함께 지나가다가 달라지는 곳에서 갈라집니다. 아래는 세 종류의 요청
`test {svc}`, `build {svc}`, `deploy {svc} to {env}`입니다. 셋 다 먼저 pull, 의존성
설치, 테스트를 하고, 그다음 ③은 끝나고, ①은 빌드하고, ②는 빌드 후 이미지를 만들어
배포하고 상태를 확인합니다.

```mermaid
flowchart TD
  S_i_6968045328(["① build {svc}"])
  S_i_754934f225(["② deploy {svc} to {env}"])
  S_i_e76c574c69(["③ test {svc}"])
  n_b77014c0ae["git pull"]
  n_8fd637f786["의존성 설치"]
  n_9fd05238b3["리베이스"]
  n_91d3d25858["테스트"]
  n_4ebe1e0f80["빌드"]
  n_3633aacdaa["이미지 생성"]
  n_8f9592e3ac["배포"]
  n_6cf87e0cdd["상태 확인"]
  n_c0cc05dbb4["롤백"]
  n_4dcef5079c["팀에 알림"]
  E_i_6968045328(["완료 ①"])
  E_i_754934f225(["완료 ②"])
  E_i_e76c574c69(["완료 ③"])
  classDef shared stroke-width:3px
  class n_b77014c0ae,n_8fd637f786,n_9fd05238b3,n_91d3d25858,n_4ebe1e0f80 shared
  S_i_6968045328 --> n_b77014c0ae
  n_b77014c0ae -->|"성공"| n_8fd637f786
  n_b77014c0ae -->|"exit:1:conflict (충돌)"| n_9fd05238b3
  n_8fd637f786 -->|"성공"| n_91d3d25858
  n_9fd05238b3 -->|"성공"| n_8fd637f786
  n_91d3d25858 -->|"성공 ①②"| n_4ebe1e0f80
  n_4ebe1e0f80 -->|"성공 ①"| E_i_6968045328
  S_i_754934f225 --> n_b77014c0ae
  n_4ebe1e0f80 -->|"성공 ②"| n_3633aacdaa
  n_3633aacdaa -->|"성공"| n_8f9592e3ac
  n_8f9592e3ac -->|"성공"| n_6cf87e0cdd
  n_6cf87e0cdd -->|"성공"| E_i_754934f225
  n_6cf87e0cdd -->|"exit:1 · health check failed: V on V answers N"| n_c0cc05dbb4
  n_c0cc05dbb4 -->|"성공"| n_4dcef5079c
  n_4dcef5079c -->|"성공"| E_i_754934f225
  S_i_e76c574c69 --> n_b77014c0ae
  n_91d3d25858 -->|"성공 ③"| E_i_e76c574c69
```

- **굵은 테두리**는 여러 파이프라인이 함께 쓰는 지점입니다. 한 번만 그립니다.
- **화살표의 ①②③**은 갈라지는 곳을 뜻합니다. 같은 지점이 같은 결과로 끝났는데
  ③은 거기서 끝나고 ①②는 빌드로 이어집니다.
- **충돌 분기**는 공유 구간에 있습니다. 어떤 요청이든 병합 충돌을 만나면 리베이스한
  뒤 `의존성 설치`에서 원래 파이프라인으로 돌아옵니다.
- **상태 확인 실패 분기**는 배포 파이프라인에만 있습니다. 누가 저장한 것이 아니라,
  AI가 두 번 처리(롤백, 팀에 알림)한 뒤 분기가 된 것입니다. 라벨은 그 분기가 뜻하는
  오류 메시지이고, 요청 값은 `V`, 숫자는 `N`으로 바뀌어 있습니다. 종료 코드가 같아도
  다른 실패는 이 분기가 아니므로 AI에게 넘어갑니다.

이 그래프는 `scripts/demo_shared.py`를 실행한 뒤 `scriptmesh graph`가 출력한 것이고,
라벨만 한글로 바꿨습니다. 데모에서 프로젝트의 도구는 대역 스크립트가 맡았습니다
([docs/evidence/shared.md](docs/evidence/shared.md)).

| 요청 | 상황 | 실행한 단계 | AI 도구 호출 |
|---|---|---|---|
| `test api` | | ScriptMesh 3개 | 1 |
| `build web` | | ScriptMesh 4개 | 1 |
| `deploy api to staging` | | ScriptMesh 7개 | 1 |
| `build api` | 병합 충돌 | ScriptMesh 5개 | 1 |
| `deploy api to prod` | 상태 확인 실패, 처음 | ScriptMesh 7개, AI 2개 | 4 |
| `deploy web to prod` | 상태 확인 실패, 두 번째 | ScriptMesh 7개, AI 2개 | 4 |
| `deploy billing to prod` | 상태 확인 실패 | **ScriptMesh 9개** | **1** |

## 얼마나 줄어드나

`scripts/demo.py`는 실제 바이너리에 MCP로 연결해 AI 역할을 하면서, 같은 요청에서 AI
쪽이 해야 하는 일을 셉니다([docs/evidence/demo.md](docs/evidence/demo.md)).

| 실행 | 실행한 단계 | AI 도구 호출 | 주고받은 토큰(추정) |
|---|---|---|---|
| 1. 처음 | AI가 5개 | 7 | 623 |
| 2. 두 번째 (패턴 확인) | AI가 5개 | 7 | 982 |
| 3. 세 번째 | **ScriptMesh가 5개** | **1** | **218** |
| 4. 새 상황: 파일이 없음 | ScriptMesh 4개, AI 2개 | 4 | 796 |
| 5. 같은 상황 다시 | ScriptMesh 4개, AI 2개 | 4 | 878 |
| 6. 같은 상황 세 번째 | **ScriptMesh가 6개** | **1** | **256** |

토큰 열은 도구 호출과 결과의 바이트 수를 4로 나눈 값입니다. 단계 사이에 AI가 하는
추론은 포함하지 않았고, 재실행에서는 그것도 없어지므로 실제 차이는 더 큽니다. 데모의
"AI"는 스크립트이며, 실제 모델로 돌린 기록은 아직 없습니다.

## 두 요청이 같다고 판단하는 방법

ScriptMesh는 요청이 비슷하다고 짐작하지 않습니다. 요청이 파이프라인에 연결되는 경우는
세 가지뿐입니다.

1. **같은 문장.** 대소문자, 공백, 끝 문장부호는 무시합니다.
2. **증명된 템플릿.** `deploy api to staging`을 알고 있을 때 `deploy web to prod`를
   AI가 수행했더니, 그 스크립트가 알던 스크립트에서 `api`→`web`, `staging`→`prod`만
   바뀐 것이었습니다. 이것으로 `deploy {p1} to {p2}`가 증명되고, 한 번도 본 적 없는
   `deploy billing to qa`도 AI 없이 실행됩니다. 스크립트에 넣는 값은 단순한 이름(문자,
   숫자, `. _ : / @ = + , -`)일 때만 허용하고, 그 밖의 값은 재실행하지 않습니다.
3. **표현만 다르고 하는 일이 같음.** AI가 `run all tests`를 `run the tests`와 똑같은
   단계로 수행했다면 그 표현을 같은 요청으로 기억합니다. AI가 직접 알려 줄 수도
   있습니다(`same_as`).

AI는 자기가 아는 것을 바로 저장할 수도 있습니다. 파이프라인 전체는 `mesh_teach`
(템플릿 `ship {pkg}`도 가능), 어떤 지점 뒤에 조건별로 이어지는 스크립트는
`mesh_extend`입니다.

## AI에 연결하기

ScriptMesh는 MCP 서버입니다(표준 입출력의 JSON-RPC).

```bash
sh scripts/build.sh                                   # dist/host/scriptmesh
claude mcp add scriptmesh -- /path/to/scriptmesh mcp --dir /path/to/project/.scriptmesh
```

JSON으로 설정하는 클라이언트라면:

```json
{"mcpServers": {"scriptmesh": {"command": "/path/to/scriptmesh", "args": ["mcp", "--dir", "/path/to/project/.scriptmesh"]}}}
```

연결하면 작업을 어떻게 나누는지 AI에게 안내가 전달됩니다. 도구는 다음과 같습니다.

| 도구 | AI가 하는 일 |
|---|---|
| `mesh_run` | 요청을 넘깁니다. ScriptMesh가 지도가 아는 구간을 실행하고 어디서 끝나는지 알려 줍니다 |
| `mesh_exec` | 자기가 정한 스크립트 하나를 다음 단계로 실행합니다(ScriptMesh가 실행하고 기록) |
| `mesh_record` | 자기 도구로 이미 실행한 단계를 알려 줍니다 |
| `mesh_continue` | 나머지를 지도가 알 때 ScriptMesh가 이어서 실행하게 합니다 |
| `mesh_finish` | 실행을 끝냅니다. 지도에 추가됩니다 |
| `mesh_explain` | 요청에 대해 ScriptMesh가 할 일의 구성도를 봅니다: 단계, 분기, 넘겨받을 지점, 다이어그램 |
| `mesh_graph`, `mesh_intents`, `mesh_stats` | 지도 전체와 절감량을 봅니다 |
| `mesh_teach`, `mesh_extend`, `mesh_forget` | 파이프라인을 직접 저장하거나 지웁니다 |

자세한 내용: [docs/mcp.md](docs/mcp.md). 지도가 학습하는 방식:
[docs/how-it-works.md](docs/how-it-works.md)

## 직접 실행

같은 절차를 셸에서도 쓸 수 있습니다. AI 없이 써 보는 방법이기도 합니다.

```bash
scriptmesh run "make a report"           # 종료 코드 3: 아직 모르는 요청. 실행 ID 출력
scriptmesh exec r_1a2b3c -- "echo data > report.txt"
scriptmesh exec r_1a2b3c -- "wc -c report.txt"
scriptmesh finish r_1a2b3c --tokens 500
# ... 한 번 더 반복한 뒤:
scriptmesh run "make a report"           # 종료 코드 0: 두 단계를 지도에서 실행
scriptmesh explain "make a report"       # 분기별 파이프라인
scriptmesh graph                         # Mermaid
scriptmesh stats
```

## 안전장치

- 성공적으로 끝난 실행만 지도를 바꿉니다. 실패한 실행은 아무것도 바꾸지 않습니다.
- 지점은 같은 자리에서 `promote_after`번 본 뒤, 또는 AI가 `trust`로 저장한 경우에만
  AI 없이 실행됩니다.
- 파괴적으로 보이는 스크립트(`rm -rf`, `git push --force`, `DROP TABLE`,
  `kubectl delete` 등)는 명시적인 허락(`allow_destructive`) 없이는 지도에서도, AI
  요청으로도 실행하지 않습니다. 설정으로 허용한 경우는 예외입니다.
- 지도에 없는 조건은 짐작하지 않고 AI에게 돌려줍니다. 종료 코드는 같지만 오류
  메시지가 다른 실패도 여기에 해당합니다.
- 파이프라인은 반복될 수 있습니다(확인, 복구, 다시 확인). 한 실행에서 같은 스크립트로
  `max_repeats`번 넘게 돌아오면 계속 돌지 않고 멈춰서 AI에게 넘깁니다.
- 비밀값으로 보이는 것(비밀번호, 토큰, 키, URL 안의 인증 정보)은 단계 출력에서 지운
  뒤에 돌려주고 저장합니다. 비밀값이 직접 적힌 스크립트는 AI가 요청하면 실행은
  하지만 그 스크립트와 그 실행은 기억하지 않습니다. 환경 변수에서 읽는 스크립트
  (`"$API_TOKEN"`)는 기억합니다. 지도 파일은 소유자만 읽을 수 있습니다.
- ScriptMesh는 실행한 사용자의 권한으로 스크립트를 실행합니다. 샌드박스가 아닙니다.

## 설정

지도 폴더의 `scriptmesh.json`(`scriptmesh init`이 만듭니다):

| 설정 | 기본값 | |
|---|---|---|
| `promote_after` | 2 | AI 없이 실행하기까지 필요한 관찰 횟수 |
| `max_steps` | 50 | 한 실행의 최대 단계 수(파이프라인은 반복될 수 있음) |
| `max_repeats` | 3 | 한 실행에서 같은 스크립트를 몇 번까지 실행하고 AI에게 넘길지 |
| `step_timeout_seconds` | 600 | 이보다 오래 걸리는 스크립트는 중단 |
| `shell` | `["sh", "-c"]` (Windows는 `cmd /C`) | 스크립트 실행 방법 |
| `work_dir` | scriptmesh를 시작한 폴더 | 스크립트 실행 위치 |
| `allow_destructive` | false | 파괴적으로 보이는 스크립트를 묻지 않고 실행 |

지도는 사람이 읽을 수 있는 JSON 파일 `mesh.json`이고, 끝난 실행은 `runs.jsonl`에
기록됩니다. 한 번만 보고 30일 동안 다시 보지 못한 이어짐은 지우고, 7일 동안 끝내지
않은 실행도 지웁니다.

## 상태

버전 0.2.0. 표준 라이브러리만 사용하며 의존성이 없습니다. Linux·macOS·Windows용으로
빌드됩니다. 테스트와 데모는 Linux에서 실행했고, macOS와 Windows에서는 실행하지
않았으며, 실제 AI 모델로 돌린 기록은 없습니다([docs/evidence](docs/evidence/README.md)).

## 라이선스

Apache License 2.0.
