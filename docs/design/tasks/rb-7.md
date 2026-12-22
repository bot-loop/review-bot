# 재사용 리뷰 워크플로 계약 (rb-7)

- 이슈: #7(본문과 댓글의 「추가 요구사항」)
- 대상 작업: `rb7.impl`
- 기준 코드: main 9632b2f의 `finding/`, `cmd/reviewbot/`
- 외부 동작의 근거는 [1]처럼 번호로 적고 URL은 「참고」에 있음. 원문이나 실행으로 확인하지 못한 것은 [미확인]

## 목표

- 호출 저장소는 진입 워크플로 하나만 두고 리뷰는 이 저장소의 `.github/workflows/review.yml`(`workflow_call`)이 실행함
- PR 코드 실행은 test job, 모델 키는 analyze job, 댓글 쓰기 권한은 publish job에만 있음
- 호출 저장소의 규칙·스킬·훅 파일은 기준(base) 커밋에서 읽음
- PR이 그 파일을 바꾸면 지적을 게시하지 않고 사람 검토 표시만 남김
- 위 경계는 워크플로 파일을 읽는 Go 테스트와 fixture 저장소 테스트로 확인함

## 범위 밖

| 일 | 맡는 이슈 | 이번 구현의 처리 |
|---|---|---|
| 모델 제공자와 키 | #4 | 비밀값 이름 `model_api_key`만 정함 |
| 지적 생성(`reviewbot analyze`), 프롬프트 | #5 | 워크플로가 호출하는 명령줄만 정함. 하위 명령이 없으면 analyze job이 실패함 |
| 지적 검증(`reviewbot verify`) | #6 | analyze job의 「지적 생성」 다음 단계에 추가 |
| 심각도 상한, 문턱 미만 지적의 질문형 전환 | #2 | 문턱 미만은 게시에서 제외하고 개수만 남김 |
| 같은 PR 기존 댓글과의 중복 제거 | #3 | 같은 head에 두 번 게시하는 경우만 막음 |
| 워크플로에서 `reviewbot record` 호출 | #8 | 명령은 있으나 필수 인자 `--prompt-version`이 #5에서 나옴. #5 연결 뒤 publish job의 「게시 내용 결정」 다음 단계에 추가 |
| 실제 저장소 연결과 실행 확인 | #9 | 「확인 못 한 것」 목록을 #9에서 확인 |
| 승인 → 게시기 경로 | #20 | publish job의 마지막 단계를 바꿈. 그때 `pull-requests: write`를 회수 |
| 작성자 우선 표시, 재리뷰 상한 | #21 | 없음 |

- 가짜 지적이나 빈 결과를 성공으로 만드는 스텁은 두지 않음. #5 병합 전에는 호출한 실행이 analyze에서 실패로 끝남
- GitHub Enterprise Server는 대상이 아님. `job.workflow_sha`가 없음 [2]

## 위협과 대응

| 위협 | 대응 |
|---|---|
| PR 코드가 모델 키나 쓰기 토큰을 읽음 | PR 코드를 실행하는 test job에 비밀값이 없고 권한은 `contents: read`. checkout은 `persist-credentials: false` |
| 모델이 PR 코드에 든 지시를 따름 | analyze job 권한은 `contents: read`. 게시는 규칙 코드가 검사한 지적만 |
| PR이 `AGENTS.md`류를 바꿔 리뷰 기준을 바꿈 | 규칙은 base 커밋의 git 객체에서 읽음. 바뀐 PR은 사람 검토 |
| test job이 Go 빌드 캐시를 오염시키고 analyze가 복원함 | 모든 job에서 캐시를 쓰지 않음. `setup-go`는 기본이 캐시 사용이라 `cache: false` 명시 [9] |
| test job이 조작한 artifact를 analyze가 풀다가 다른 파일을 덮어씀 | `skip-decompress: true`로 zip 그대로 받고 Go가 메모리에서 정해진 이름만 읽음 |
| test job이 analyze의 artifact 이름을 먼저 차지하거나 바꿔치기함 | publish는 이름 대신 `needs.analyze.outputs`의 ID로 받고 digest를 대조함. 이름이 이미 있으면 업로드가 실패함 [7] |
| PR의 심볼릭 링크로 러너 파일을 모델 입력에 넣음 | head 커밋을 작업 폴더에 풀지 않음. `git cat-file`로만 읽음 |
| PR이 `.gitattributes`에 `-diff`를 넣어 diff를 숨김 | `git --attr-source=<base>`로 base의 속성을 씀. `.gitattributes`는 규칙 파일 목록에 포함 |
| PR 제목·브랜치 이름의 셸 주입 | `run`에 `${{ }}`를 쓰지 않고 모두 `env`로 전달 [6] |
| 리뷰 도중 새 커밋이 올라옴 | 게시 직전 PR의 head를 다시 읽고 다르면 게시하지 않음 |

### 포크 PR

- 포크의 `pull_request` 실행은 `GITHUB_TOKEN`이 읽기 전용이고 다른 비밀값을 받지 못함 [3]. 분석도 댓글도 할 수 없음
- 세 job을 모두 건너뜀. 테스트 결과를 쓸 곳이 없어 test job도 돌리지 않음. 테스트는 호출 저장소 CI가 맡음
- 조건은 `head.repo.full_name == github.repository`. 관리자가 포크에 쓰기 토큰이나 비밀값을 보내는 설정을 켜도 [5] 같은 조건으로 건너뜀. 포크가 지워져 `head.repo`가 없으면 조건이 거짓
- Dependabot PR은 포크와 같은 제한을 받음 [3]. 작성자가 `dependabot[bot]`이면 같은 방식으로 건너뜀
- 건너뛴 PR에는 사람 검토 표시도 붙지 않음. README 호출 방법에 「포크 PR과 Dependabot PR은 자동 리뷰 대상이 아님」을 적음

### `pull_request_target`

- base 저장소의 비밀값과 쓰기 토큰을 가진 채 실행됨. PR head를 checkout해 빌드·테스트하면 PR 작성자의 코드가 그 권한으로 돎 [4]
- 공개 저장소에서는 2026-12-02부터 기본 차단. 비공개·내부 저장소는 대상이 아님 [10]. 그래서 워크플로에서도 막음
- 포크를 지원하려고 이 이벤트나 `workflow_run`으로 옮기지 않음
- `github.event_name`이 `pull_request`가 아니면 test job 첫 단계가 실패하고 analyze·publish는 건너뜀. 모두 건너뛰면 호출 실수가 성공으로 보이므로 test를 실패시킴

### 남는 위험

- `pull_request`는 호출 워크플로 파일도 PR의 merge 커밋에서 읽음 [4]. 저장소에 쓸 수 있는 사람은 같은 저장소 브랜치 PR로 호출 파일을 고쳐 리뷰를 없애거나 키를 빼낼 수 있음. GitHub 문서도 쓰기 권한자는 저장소의 모든 비밀값을 읽을 수 있다고 봄 [6]
- 이 워크플로 안에서는 막을 방법이 없음. README 호출 방법에 다음 세 가지를 적음
  - `.github/` 변경에 CODEOWNERS 리뷰를 요구
  - 모델 키는 이 용도로만 발급하고 지출 상한 설정
  - 리뷰 실행이 없는 PR은 사람이 확인
- 공개 저장소에서는 읽기 권한자가 실행 artifact를 받을 수 있음. 게시하지 않은 지적도 여기 남으므로 보관은 7일

## 공개 인터페이스

### 워크플로 입력과 비밀값

| 이름 | 종류 | 필수 | 뜻 |
|---|---|---|---|
| `model` | 입력, string | 예 | 지적 모델 이름 |
| `data_scope` | 입력, string | 예 | `internal` 또는 `customer`(`bot-record`의 `bot.data_scope` 값). `customer`면 모델 호출 전에 실패 |
| `confidence_threshold` | 입력, number | 아니요 | 기본 0.7. 측정 전 임시값이고 #2에서 사람이 조정 |
| `test_command` | 입력, string | 아니요 | test job이 실행할 명령. 비우면 실행 없이 `not_run` |
| `model_api_key` | 비밀값 | 아니요 | 비어 있으면 analyze의 「지적 생성」이 실패 |

- `data_scope`를 필수로 두는 이유: 고객 데이터는 외부 모델로 보내지 않는다는 AGENTS 규칙을 호출자가 의식하고 정하게 함. 나중에 필수 입력을 더하면 기존 호출이 깨짐
- `model_api_key`를 `required: false`로 두는 이유: 빈 비밀값의 처리를 GitHub 검증 대신 우리 단계의 오류 문구로 정함
- `reviewbot record`는 고객 데이터를 사내 제공자에게 보내는 것을 허용하지만 이 워크플로는 `customer`를 전부 거부함. 사내 제공자를 구분할 값이 #4 전에는 없음
- 출력(`outputs`)은 없음

### job별 권한

| job | `permissions` | 비밀값 | 실행하는 코드 | 받는 artifact |
|---|---|---|---|---|
| 워크플로 최상위 | `{}` | | | |
| test | `contents: read` | 없음 | PR 코드 | 없음 |
| analyze | `contents: read` | `model_api_key`(「지적 생성」 단계의 `env`에만) | 이 저장소의 `reviewbot` | test 결과 |
| publish | `pull-requests: write` | 없음. `github.token`은 읽기와 게시 단계의 `env`에만 | 이 저장소의 `reviewbot`, `scripts/fetch-pr.sh`, `gh` | 분석 결과 |

- 재사용 워크플로는 호출자가 준 권한을 줄일 수만 있음 [1]. 호출 job은 `contents: read`와 `pull-requests: write`를 줘야 함
- `permissions`에 하나라도 적으면 적지 않은 권한은 `none` [5]. 그래서 publish는 코드 읽기 권한도 없음
- 호출자가 준 쓰기 권한이 test·analyze로 내려가지 않는 것은 job마다 적은 `permissions` 덕분. 이 줄을 빼면 최상위 `{}`가 적용되고, 최상위까지 빼면 호출자의 쓰기 권한을 그대로 받음
- README 「권한 경계」 표와 같은 내용이므로 표는 고치지 않음. 표를 바꿔야 하는 구현이 되면 멈추고 사람 리뷰 두 명을 받음

### 도구 코드의 출처

- 재사용 워크플로 안의 `github` 컨텍스트는 호출자 기준 [1]. 이 저장소 코드는 `job.workflow_repository`와 `job.workflow_sha`로 checkout함 [2]
- 호출자가 `uses:`를 커밋 SHA로 고정하면 워크플로와 `reviewbot`이 같은 커밋에서 옴
- 두 값이 비면 checkout이 호출 저장소의 기본 커밋으로 넘어가므로, checkout 앞 단계에서 형식을 확인하고 실패시킴
- analyze와 publish는 각자 빌드함. 빌드 결과를 artifact로 나르지 않음
- 액션은 전부 40자 커밋 SHA로 고정하고 버전을 주석으로 적음

## `.github/workflows/review.yml`

아래 내용 그대로 만듦. actionlint 1.7.12(shellcheck 포함)와 zizmor 1.33.1 통과를 확인한 내용임.

```yaml
name: review

on:
  workflow_call:
    inputs:
      model:
        description: 지적 모델 이름
        type: string
        required: true
      data_scope:
        description: internal 또는 customer. customer면 모델을 부르지 않고 실패
        type: string
        required: true
      confidence_threshold:
        description: 이 값 미만의 지적은 게시하지 않음(0~1). 측정 전 임시 기본값
        type: number
        default: 0.7
      test_command:
        description: test job이 실행할 명령. 비우면 실행하지 않음
        type: string
        default: ""
    secrets:
      model_api_key:
        description: 모델 키. analyze job의 모델 호출 단계에만 전달
        required: false

permissions: {}

jobs:
  test:
    if: >-
      github.event_name != 'pull_request' ||
      (github.event.pull_request.head.repo.full_name == github.repository &&
      github.event.pull_request.user.login != 'dependabot[bot]')
    runs-on: ubuntu-latest
    timeout-minutes: 20
    permissions:
      contents: read
    outputs:
      artifact_id: ${{ steps.upload.outputs.artifact-id }}
    steps:
      - name: 이벤트 확인
        if: github.event_name != 'pull_request'
        run: |
          echo "::error::pull_request 이벤트로만 부를 수 있음"
          exit 1
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          persist-credentials: false
      - name: PR 테스트 실행
        env:
          TEST_COMMAND: ${{ inputs.test_command }}
        run: |
          out="$RUNNER_TEMP/test-result"
          log="$RUNNER_TEMP/test.log"
          mkdir -p "$out"
          : > "$log"
          code=null
          if [ -n "$TEST_COMMAND" ]; then
            code=0
            timeout --kill-after=10s 15m bash -c "$TEST_COMMAND" > "$log" 2>&1 || code=$?
          fi
          tail -c 65536 "$log" > "$log.tail"
          jq -n --argjson code "$code" --rawfile log "$log.tail" \
            '{version: 1, exit_code: $code, log_tail: $log}' > "$out/test-result.json"
      - id: upload
        uses: actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9 # v7.0.2
        with:
          name: reviewbot-test-${{ github.run_attempt }}
          path: ${{ runner.temp }}/test-result/test-result.json
          if-no-files-found: error
          retention-days: 7

  analyze:
    needs: test
    if: >-
      !cancelled() &&
      github.event_name == 'pull_request' &&
      github.event.pull_request.head.repo.full_name == github.repository &&
      github.event.pull_request.user.login != 'dependabot[bot]'
    runs-on: ubuntu-latest
    timeout-minutes: 20
    permissions:
      contents: read
    outputs:
      artifact_id: ${{ steps.upload.outputs.artifact-id }}
      artifact_digest: ${{ steps.upload.outputs.artifact-digest }}
    steps:
      - name: 도구 커밋 확인
        env:
          TOOL_REPO: ${{ job.workflow_repository }}
          TOOL_SHA: ${{ job.workflow_sha }}
        run: |
          [[ -n "$TOOL_REPO" && "$TOOL_SHA" =~ ^[0-9a-f]{40}$ ]] || {
            echo "::error::job.workflow_repository 또는 job.workflow_sha가 비어 있음"
            exit 1
          }
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          repository: ${{ job.workflow_repository }}
          ref: ${{ job.workflow_sha }}
          path: tool
          persist-credentials: false
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          ref: ${{ github.event.pull_request.base.sha }}
          fetch-depth: 0
          path: base
          persist-credentials: false
      - uses: actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5 # v7.1.0
        with:
          go-version-file: tool/go.mod
          cache: false
      - name: reviewbot 빌드
        run: go build -C tool -trimpath -o "$RUNNER_TEMP/bin/reviewbot" ./cmd/reviewbot
      - if: needs.test.outputs.artifact_id != ''
        uses: actions/download-artifact@9000827ccba6bdab643e8b6fd33ac0654aef8333 # v8.0.2
        with:
          artifact-ids: ${{ needs.test.outputs.artifact_id }}
          path: ${{ runner.temp }}/test-artifact
          skip-decompress: true
          digest-mismatch: error
      - name: 모델 입력 준비
        env:
          DATA_SCOPE: ${{ inputs.data_scope }}
          PR_NUMBER: ${{ github.event.pull_request.number }}
          BASE_SHA: ${{ github.event.pull_request.base.sha }}
          HEAD_SHA: ${{ github.event.pull_request.head.sha }}
        run: |
          "$RUNNER_TEMP/bin/reviewbot" context \
            --repo-dir base --pr "$PR_NUMBER" \
            --base "$BASE_SHA" --head "$HEAD_SHA" \
            --data-scope "$DATA_SCOPE" \
            --test-artifact "$RUNNER_TEMP/test-artifact" \
            --out "$RUNNER_TEMP/context"
      - name: 지적 생성
        env:
          MODEL: ${{ inputs.model }}
          MODEL_API_KEY: ${{ secrets.model_api_key }}
        run: |
          [ -n "$MODEL_API_KEY" ] || {
            echo "::error::model_api_key 비밀값이 비어 있음"
            exit 1
          }
          mkdir -p "$RUNNER_TEMP/analysis"
          "$RUNNER_TEMP/bin/reviewbot" analyze \
            --context "$RUNNER_TEMP/context" --model "$MODEL" \
            --out "$RUNNER_TEMP/analysis/findings.json"
          cp "$RUNNER_TEMP/context/meta.json" "$RUNNER_TEMP/analysis/meta.json"
      - id: upload
        uses: actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9 # v7.0.2
        with:
          name: reviewbot-analysis-${{ github.run_attempt }}
          path: |
            ${{ runner.temp }}/analysis/meta.json
            ${{ runner.temp }}/analysis/findings.json
          if-no-files-found: error
          retention-days: 7

  publish:
    needs: analyze
    if: >-
      !cancelled() &&
      github.event_name == 'pull_request' &&
      needs.analyze.result != 'skipped'
    runs-on: ubuntu-latest
    timeout-minutes: 10
    permissions:
      pull-requests: write
    steps:
      - name: 도구 커밋 확인
        env:
          TOOL_REPO: ${{ job.workflow_repository }}
          TOOL_SHA: ${{ job.workflow_sha }}
        run: |
          [[ -n "$TOOL_REPO" && "$TOOL_SHA" =~ ^[0-9a-f]{40}$ ]] || {
            echo "::error::job.workflow_repository 또는 job.workflow_sha가 비어 있음"
            exit 1
          }
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          repository: ${{ job.workflow_repository }}
          ref: ${{ job.workflow_sha }}
          path: tool
          persist-credentials: false
      - uses: actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5 # v7.1.0
        with:
          go-version-file: tool/go.mod
          cache: false
      - name: reviewbot 빌드
        run: go build -C tool -trimpath -o "$RUNNER_TEMP/bin/reviewbot" ./cmd/reviewbot
      - if: needs.analyze.outputs.artifact_id != ''
        uses: actions/download-artifact@9000827ccba6bdab643e8b6fd33ac0654aef8333 # v8.0.2
        with:
          artifact-ids: ${{ needs.analyze.outputs.artifact_id }}
          path: ${{ runner.temp }}/analysis-artifact
          skip-decompress: true
          digest-mismatch: error
      - name: PR 상태 읽기
        env:
          GH_TOKEN: ${{ github.token }}
          REPO: ${{ github.repository }}
          PR_NUMBER: ${{ github.event.pull_request.number }}
        run: bash tool/scripts/fetch-pr.sh "$REPO" "$PR_NUMBER" "$RUNNER_TEMP/pr"
      - id: plan
        name: 게시 내용 결정
        env:
          PR_NUMBER: ${{ github.event.pull_request.number }}
          BASE_REF: ${{ github.event.pull_request.base.ref }}
          BASE_SHA: ${{ github.event.pull_request.base.sha }}
          HEAD_SHA: ${{ github.event.pull_request.head.sha }}
          DIGEST: ${{ needs.analyze.outputs.artifact_digest }}
          THRESHOLD: ${{ inputs.confidence_threshold }}
        run: |
          "$RUNNER_TEMP/bin/reviewbot" plan \
            --pr-dir "$RUNNER_TEMP/pr" --pr "$PR_NUMBER" \
            --base-ref "$BASE_REF" --base "$BASE_SHA" --head "$HEAD_SHA" \
            --analysis-artifact "$RUNNER_TEMP/analysis-artifact" \
            --analysis-digest "$DIGEST" \
            --threshold "$THRESHOLD" \
            --out "$RUNNER_TEMP/plan"
          cat "$RUNNER_TEMP/plan/summary.md" >> "$GITHUB_STEP_SUMMARY"
          post=$(jq -er '.post | tostring' "$RUNNER_TEMP/plan/plan.json")
          echo "post=$post" >> "$GITHUB_OUTPUT"
      - name: 리뷰 게시
        if: steps.plan.outputs.post == 'true'
        env:
          GH_TOKEN: ${{ github.token }}
          REPO: ${{ github.repository }}
          PR_NUMBER: ${{ github.event.pull_request.number }}
        run: |
          gh api --method POST "repos/$REPO/pulls/$PR_NUMBER/reviews" \
            --input "$RUNNER_TEMP/plan/review.json" --jq .html_url
```

- `needs`가 실패해도 다음 job이 돌도록 `!cancelled()`를 씀. PR 테스트의 실패는 리뷰를 막지 않고, 분석이 실패해도 사람 검토 표시는 붙음
- test job은 PR 테스트가 실패해도 성공으로 끝나고 종료 코드만 기록함. job 실패는 checkout·업로드 같은 실행 문제일 때만
- artifact 이름에 `run_attempt`를 넣어 재실행 때 이름 충돌을 피함
- `fetch-depth: 0`은 모든 브랜치와 태그를 가져옴 [8]. 같은 저장소 PR의 head가 여기 포함됨. 강제 push로 head가 사라졌으면 `context`가 종료 코드 1

## `examples/caller.yml`

```yaml
name: review

on:
  pull_request:
    branches: [main]
    types: [opened, synchronize, reopened, ready_for_review]

permissions: {}

concurrency:
  group: review-${{ github.event.pull_request.number }}
  cancel-in-progress: true

jobs:
  review:
    if: ${{ !github.event.pull_request.draft }}
    permissions:
      contents: read
      pull-requests: write
    uses: bot-loop/review-bot/.github/workflows/review.yml@0000000000000000000000000000000000000000
    with:
      model: example-model
      data_scope: internal
      confidence_threshold: 0.7
      test_command: go test ./...
    secrets:
      model_api_key: ${{ secrets.REVIEW_MODEL_API_KEY }}
```

- `uses:`의 0 40개는 바꿔 넣을 값. 병합 커밋의 SHA는 병합 전에 알 수 없어, 형식만 맞고 실행하면 실패하는 값을 둠. 파일 첫머리 주석과 README에 「이 저장소 main의 커밋 SHA로 바꿈」을 적음
- `secrets: inherit`은 쓰지 않음. 필요한 키 하나만 이름으로 전달
- `branches`로 base 브랜치를 제한함. PR 작성자가 규칙을 바꾼 브랜치를 base로 고르는 경우를 막음
- `concurrency`는 호출 쪽에만 둠. 양쪽에 같은 그룹을 두면 호출한 실행이 취소됨 [1]

## 규칙 파일

`context`(규칙 읽기)와 `plan`(변경 감지)이 같은 함수 `isRuleFile(path string) bool`을 씀. 비교는 대소문자를 구분하지 않음.

| 기준 | 값 |
|---|---|
| 파일 이름, 모든 깊이 | `AGENTS.md`, `AGENTS.override.md`, `CLAUDE.md`, `CLAUDE.local.md`, `GEMINI.md`, `SKILL.md`, `.cursorrules`, `.windsurfrules`, `.clinerules`, `.mcp.json`, `.gitattributes`, `CODEOWNERS`, `.pre-commit-config.yaml` |
| 폴더 이름, 모든 깊이 | `.claude`, `.codex`, `.cursor`, `.agents`, `.gemini`, `.githooks`, `.husky` |
| 저장소 루트의 폴더 | `.github`, `rules`, `skills`, `hooks`, `prompts` |

- `rules`·`skills`·`hooks`·`prompts`를 루트로 한정하는 이유: `web/src/hooks/` 같은 일반 코드 폴더까지 넣으면 그 저장소의 PR 대부분이 사람 검토로 빠짐
- 목록은 코드 상수. 호출 파일은 PR이 바꿀 수 있어 입력으로 받지 않음

모델 입력에 넣는 규칙은 이 가운데 지시문만임.

- 저장소 루트와, 바뀐 파일의 상위 폴더에 있는 `AGENTS.md`·`CLAUDE.md`
- 루트 `rules/` 아래 `.md`·`.yaml`·`.yml`
- 일반 파일(모드 100644, 100755)만 읽음. 심볼릭 링크는 건너뛰고 `meta.json`의 `rules_skipped`에 경로를 남김
- 합계 256KiB를 넘거나 UTF-8이 아니면 종료 코드 1. 일부만 넣고 진행하지 않음
- 스킬·훅은 읽거나 실행하지 않음. 변경 감지에만 씀

## `reviewbot context`

```
reviewbot context --repo-dir <폴더> --pr <번호> --base <SHA> --head <SHA>
                  --data-scope <internal|customer> --test-artifact <폴더> --out <폴더>
```

- 네트워크를 쓰지 않음. 로컬 `git`만 실행하고 셸을 거치지 않음
- `--base`·`--head`는 소문자 16진 40자 또는 64자. 다른 값은 종료 코드 2
- 처리 순서
  1. `--data-scope` 확인. `customer`면 종료 코드 1, 다른 값이면 2
  2. 두 커밋이 저장소에 있는지 `git cat-file -e <SHA>^{commit}`으로 확인
  3. diff 생성: `git -C <폴더> --attr-source=<base> diff --no-ext-diff --no-textconv --no-color --src-prefix=a/ --dst-prefix=b/ -M <base>...<head>`
  4. `finding.ParseDiff`로 해석. 크기 한도는 `validate`와 같은 20MiB
  5. 바뀐 경로 목록은 같은 옵션에 `--name-only -z`를 더해 얻음
  6. 규칙 파일 읽기: `git ls-tree -r -z <base>`로 목록과 모드를 얻고 `git cat-file blob <객체 ID>`로 내용을 읽음. `<base>` 자리에 head를 쓰지 않음
  7. test artifact 해석
  8. 임시 폴더에 다 쓴 뒤 `--out`으로 rename. `--out`이 이미 있으면 종료 코드 2

출력 폴더:

| 파일 | 내용 |
|---|---|
| `meta.json` | 아래 |
| `review.diff` | 3번의 출력 |
| `rules.json` | `{"version":1,"rules":[{"path":"AGENTS.md","sha256":"<16진 64자>","content":"…"}]}`, 경로 오름차순 |
| `test.json` | `{"version":1,"status":"failed","exit_code":1,"log_tail":"…"}` |

```json
{
  "version": 1,
  "pr": 12,
  "base_sha": "<40자>",
  "head_sha": "<40자>",
  "data_scope": "internal",
  "test_status": "failed",
  "rules": [{"path": "AGENTS.md", "sha256": "<64자>"}],
  "rules_skipped": ["CLAUDE.md"]
}
```

### test 결과 해석

test job의 artifact는 PR 코드가 고쳤을 수 있는 입력으로 다룸.

- artifact 안 파일은 `test-result.json` 하나. 내용은 `{"version":1,"exit_code":<정수 또는 null>,"log_tail":"<문자열>"}`. 모르는 필드 거부
- `exit_code`는 null 또는 0~255
- 로그는 마지막 64KiB. NUL만 있는 로그가 JSON에서 6배로 늘어 393271바이트가 되는 것을 실행으로 확인했고, 파일 상한은 512KiB로 둠

| `status` | 조건 |
|---|---|
| `passed` | `exit_code`가 0 |
| `failed` | `exit_code`가 1~255. 15분 타임아웃은 124 |
| `not_run` | `exit_code`가 null |
| `missing` | artifact 폴더가 없음 |
| `invalid` | 형식 위반. `exit_code`는 null, `log_tail`은 빈 문자열로 두고 계속함 |

- `invalid`에서 멈추지 않는 이유: PR 작성자가 artifact를 깨뜨려 리뷰를 없애는 길이 됨
- `passed`도 PR 코드가 꾸밀 수 있음. #6은 이 값만으로 지적을 반증 처리하면 안 됨

## `reviewbot analyze` (#5가 만들 명령)

```
MODEL_API_KEY=… reviewbot analyze --context <폴더> --model <이름> --out <findings.json>
```

- 입력은 `context` 출력 폴더뿐. `base/`나 git을 직접 읽지 않음
- 규칙은 `rules.json`에서만 가져옴
- 출력은 `finding.DecodeFile`이 받는 `{"findings":[…]}`, 1MiB 이하. 모델이 쓴 값을 그대로 둠. 검사는 publish가 함
- 모델 응답이 JSON이 아니거나 호출이 실패하면 0이 아닌 종료 코드로 끝내고 파일을 만들지 않음
- 로그에 모델 응답 본문을 찍지 않음. 응답 안의 `::`로 시작하는 줄이 워크플로 명령으로 처리될 수 있음

## `scripts/fetch-pr.sh`

아래 내용으로 실제 PR 두 건을 읽어 확인함. 하나는 정상, 하나는 diff가 20000줄을 넘어 406을 받은 PR.

```bash
#!/usr/bin/env bash
# 사용: fetch-pr.sh <owner/repo> <PR 번호> <출력 폴더>
set -euo pipefail
repo=$1 pr=$2 out=$3
mkdir -p "$out"
if ! gh api -H 'Accept: application/vnd.github.diff' "repos/$repo/pulls/$pr" \
  > "$out/pr.diff" 2> "$out/diff.err"; then
  grep -q 'HTTP 406' "$out/diff.err" || { cat "$out/diff.err" >&2; exit 1; }
  rm "$out/pr.diff"
fi
gh api --paginate --slurp "repos/$repo/pulls/$pr/files?per_page=100" > "$out/files.json"
gh api --paginate --slurp "repos/$repo/pulls/$pr/reviews?per_page=100" > "$out/reviews.json"
gh api "repos/$repo/pulls/$pr" > "$out/pull.json"
```

- diff가 한도를 넘으면 `pr.diff`를 만들지 않음. `plan`이 사람 검토로 돌림. 406 밖의 오류는 실패
- `pull.json`을 마지막에 읽음. 앞에서 diff를 읽은 뒤 head가 바뀌었으면 여기서 드러남
- 네 API 모두 `pull-requests` 권한만으로 읽을 수 있음 [11]

## `reviewbot plan`

```
reviewbot plan --pr-dir <폴더> --pr <번호> --base-ref <브랜치> --base <SHA> --head <SHA>
               --analysis-artifact <폴더> --analysis-digest <16진 64자> --threshold <0~1> --out <폴더>
```

- 네트워크를 쓰지 않음. 게시할지, 무엇을 게시할지만 정함
- 분석 결과 폴더가 없으면 분석 실패로 봄. 폴더가 있는데 digest가 비었거나 다르면 종료 코드 1

판정은 위에서부터 처음 맞는 줄 하나.

| 순서 | 조건 | `action` | `reason` | 게시 |
|---|---|---|---|---|
| 1 | PR이 열려 있지 않음 | `none` | `closed` | 안 함 |
| 2 | `pull.json`의 `head.sha`가 `--head`와 다르거나 `base.ref`가 `--base-ref`와 다름 | `none` | `stale` | 안 함 |
| 3 | 바뀐 파일에 규칙 파일이 있음(`filename`과 `previous_filename` 둘 다 확인) | `human_review` | `rule_files_changed` | 사람 검토 표시 |
| 4 | `files.json`의 파일 수가 `pull.json`의 `changed_files`보다 적음 | `human_review` | `files_truncated` | 사람 검토 표시 |
| 5 | `pr.diff`가 없음 | `human_review` | `diff_unavailable` | 사람 검토 표시 |
| 6 | 분석 결과가 없음 | `none` | `no_analysis` | 안 함 |
| 7 | 검사 통과분 가운데 문턱 이상인 지적이 없음 | `none` | `no_findings` | 안 함 |
| 8 | 그 밖 | `findings` | `ok` | 지적 리뷰 |

- 3~5와 8에서 같은 표식의 리뷰가 이미 있으면 `post`만 `false`로 바꾸고 `already_posted`를 `true`로 둠
- 3에서는 분석 artifact를 열지 않음. 분석이 깨져도 사람 검토 표시는 붙음
- 4의 근거: 파일 목록 API는 3000개까지만 돌려줌 [12]. 목록이 잘리면 규칙 파일이 그대로인지 알 수 없음
- 7·8에서 `meta.json`의 `pr`·`base_sha`·`head_sha`가 인자와 다르면 종료 코드 1
- 지적 검사는 `finding.Validate`를 `pr.diff`로 다시 돌림. analyze가 만든 diff를 믿지 않음
- 문턱: `confidence < threshold`면 게시에서 제외. 같으면 게시

출력 폴더:

| 파일 | 내용 |
|---|---|
| `plan.json` | `{"version":1,"action":"findings","reason":"ok","post":true,"already_posted":false,"accepted":3,"below_threshold":1,"rejected":{"outside_hunk":2}}` |
| `review.json` | `post`가 `true`일 때만. 리뷰 생성 API [12]의 요청 본문 |
| `summary.md` | 실행 요약용. 위 숫자와 코드만 담고 모델이나 PR이 쓴 글은 넣지 않음 |

### 게시 형식

- `event`는 항상 `COMMENT`. 코드 상수로 두고 입력으로 받지 않음
- `commit_id`는 `--head`
- 줄 댓글: `path`, `line`=`end_line`, `side`=`RIGHT`. 두 줄 이상이면 `start_line`과 `start_side`=`RIGHT`를 더함
- 순서: 심각도 높은 순, 경로, 시작 줄

지적 리뷰의 본문과 줄 댓글:

```markdown
<!-- reviewbot:v1 kind=findings head=<SHA> -->
자동 리뷰 지적 3건. 확신 문턱 미만으로 제외한 지적 1건
```

```markdown
<!-- reviewbot:finding id=<지적 id> -->
**[high] correctness** (확신 0.80)

<본문>

근거 줄: 3, 4
반례: <반례. 비었으면 이 줄을 뺌>
```

사람 검토 표시:

```markdown
<!-- reviewbot:v1 kind=human_review head=<SHA> -->
사람 검토 필요: 이 PR의 자동 리뷰 지적은 게시하지 않음

- 이유: 리뷰 규칙 파일 변경
- 바뀐 규칙 파일: `AGENTS.md`, `rules/review.yaml`
- 분석에 쓴 규칙은 기준 커밋 <SHA 앞 12자>의 내용. 결과는 이 실행의 artifact에 있음
```

- 「분석에 쓴 규칙」 줄은 분석 artifact 폴더가 있을 때만 넣음
- 이유 문구: `files_truncated`는 「바뀐 파일이 많아 목록 전체를 확인할 수 없음」, `diff_unavailable`은 「diff가 GitHub 한도를 넘음」. 이 둘에는 「바뀐 규칙 파일」 줄이 없음
- 경로는 PR 작성자가 정한 글. 제어 문자와 백틱을 `_`로 바꾸고 `finding.Sanitize`를 거침. 20개까지 적고 나머지는 「외 N개」
- 표시 수단으로 라벨을 쓰지 않는 이유: 라벨은 사람이 지울 수 있고 어느 커밋에 대한 표시인지 남지 않음
- 이미 게시했는지는 `reviews.json`에서 작성자 `login`이 `github-actions[bot]`, `type`이 `Bot`이고 본문 첫 줄이 표식과 같은 리뷰로 판단. 다른 사람이 표식을 베껴 써도 게시가 막히지 않음

## artifact 전달과 검증

| artifact | 만드는 job | 파일 | 받는 쪽의 신뢰 |
|---|---|---|---|
| `reviewbot-test-<attempt>` | test | `test-result.json` | PR 작성자가 쓴 값으로 취급 |
| `reviewbot-analysis-<attempt>` | analyze | `meta.json`, `findings.json` | 만든 쪽은 우리 코드, 지적 내용은 모델이 쓴 값으로 취급 |

`readArtifact(dir string, want []string, limit int64) (files map[string][]byte, digest string, err error)` 하나로 둘 다 읽음.

- `dir`에 항목이 정확히 하나이고 `Lstat` 결과가 일반 파일이어야 함
- zip 파일 크기 2MiB 이하. digest는 이 바이트의 SHA-256
- zip 항목의 수와 이름이 `want`와 정확히 일치해야 함. 중복 이름, 폴더, 심볼릭 링크, 절대 경로, `..`는 이름 불일치로 걸림
- 항목마다 `limit`+1바이트까지만 풀고 넘으면 오류. zip 머리글의 크기는 믿지 않음
- 디스크에 풀지 않음

`actions/download-artifact` v8은 `skip-decompress: true`면 받은 바이트를 `path` 아래 파일 하나로 저장하고, 파일 이름은 경로를 뗀 값만 씀 [7]. 저장된 이름은 쓰지 않으므로 이름이 무엇이든 영향이 없음.

digest는 두 번 대조함.

- 액션: 서버가 알려 준 값과 비교. `digest-mismatch: error`
- `plan`: `needs.analyze.outputs.artifact_digest`와 비교. job 출력은 artifact 저장소와 다른 경로라, artifact만 바뀌면 여기서 걸림

test의 digest는 대조하지 않음. test job은 PR 코드가 실행된 곳이라 출력값도 같은 수준으로만 믿을 수 있음.

## 오류와 실패 때 동작

종료 코드는 기존 CLI와 같음: 0 완료, 1 입력 오류, 2 사용법·파일 입출력. stderr에는 한 줄만 쓰고 모델·PR이 쓴 글을 옮기지 않음.

| 상황 | 결과 |
|---|---|
| `pull_request`가 아닌 이벤트 | test 실패, analyze·publish 건너뜀 |
| 포크 PR, Dependabot PR | 세 job 건너뜀 |
| PR 테스트 실패·타임아웃 | test 성공, `status: failed`로 분석 계속 |
| test job 자체 실패 | 실행은 실패로 표시되고 `status: missing`으로 분석 계속 |
| 도구 커밋 값이 빔 | 해당 job 실패. checkout 전에 멈춤 |
| `customer`, 커밋 없음, diff 해석 실패, 규칙 256KiB 초과 | analyze 실패. 모델 호출 없음 |
| 모델 키 없음, `analyze` 명령 없음, 모델 호출 실패 | analyze 실패. artifact 없음 |
| analyze 실패 | publish는 규칙 파일 변경과 diff 한도만 확인. 해당하면 사람 검토 표시, 아니면 게시 없이 끝남. 실행은 analyze 때문에 실패로 표시됨 |
| digest·`meta.json` 불일치, 지적 파일 최상위 형식 오류 | publish 실패. 게시 없음 |
| 게시 API 오류(403, 422, 5xx) | publish 실패. 자동 재시도 없음. 리뷰는 요청 하나로 만들고 재실행하면 표식으로 중복을 확인함 |
| 새 커밋 | `stale`로 게시 없이 성공. 새 커밋의 실행이 리뷰를 맡음 |

## 파일별 변경

| 파일 | 변경 |
|---|---|
| `.github/workflows/review.yml` | 새 파일. 위 내용 |
| `.github/workflows/ci.yml` | `check` job 끝에 `bash scripts/lint-workflows.sh` 단계 추가 |
| `examples/caller.yml` | 새 파일. 위 내용과 SHA 안내 주석 |
| `scripts/fetch-pr.sh` | 새 파일. 위 내용 |
| `scripts/lint-workflows.sh` | 새 파일. 아래 「검증 명령」의 actionlint |
| `cmd/reviewbot/main.go` | `context`, `plan` 하위 명령 연결과 사용법 문구만 |
| `cmd/reviewbot/main_test.go` | 하위 명령 연결 테스트만 |
| `cmd/reviewbot/rulefile.go`, `rulefile_test.go` | 규칙 파일 목록과 `isRuleFile` |
| `cmd/reviewbot/artifact.go`, `artifact_test.go` | `readArtifact` |
| `cmd/reviewbot/context.go`, `context_test.go` | `context` |
| `cmd/reviewbot/plan.go`, `plan_test.go` | `plan`, 게시 본문 |
| `cmd/reviewbot/workflow_test.go` | 워크플로 파일 검사. 검사 함수도 테스트 파일에 둠 |
| `go.mod`, `go.sum` | `go.yaml.in/yaml/v4` v4.0.0. 테스트에서만 사용. `bot-runtime`과 같은 라이브러리 |
| `README.md` | 「폴더」 표 상태, 「호출 방법」 절, 「권한 경계」 표 아래 목록의 포크 문장(analyze job → 세 job), 「확인한 것과 못 한 것」 |

- `examples/caller.yml`은 `rb7.impl`의 touches에 없지만 이슈의 「할 일」에 있음
- `finding/`은 고치지 않음
- `cmd/reviewbot/record.go`, `cmd/reviewbot/score.go`, `runrecord/`, `score/`는 #8·#10의 파일이라 고치지 않음. `main.go` 충돌은 `git merge origin/main`으로 하위 명령을 모두 남겨 해결

## 테스트

fixture 저장소는 테스트가 `t.TempDir()`에 `git init`으로 만듦. 전역 git 설정의 영향을 없애려고 `GIT_CONFIG_GLOBAL=/dev/null`, `GIT_CONFIG_NOSYSTEM=1`을 둠. `git`이 없으면 건너뛰지 않고 실패함.

### 안전장치별 테스트

「빼는 것」을 실제로 뺀 상태에서 오른쪽 테스트가 실패하는지 구현 PR에서 하나씩 확인하고 결과를 PR 본문에 적음.

| 안전장치 | 빼는 것 | 실패해야 하는 테스트 |
|---|---|---|
| 모델 job에 쓰기 토큰 없음 | `review.yml` analyze의 `permissions`를 지우거나 `pull-requests: write` 추가 | `TestReviewWorkflowPermissions` |
| 모델 job에 쓰기 토큰 없음 | 검사 함수의 권한 비교 | `TestWorkflowCheckCatchesMutations/analyze_write`, `/analyze_no_permissions`, `/write_all` |
| 모델 키는 analyze의 한 단계에만 | test나 publish에서 `secrets.model_api_key` 참조, `secrets: inherit`, job 수준 `env` | `TestReviewWorkflowSecretScope` |
| 규칙 파일은 기준 브랜치에서만 읽기 | `context`의 `git ls-tree` 대상을 head로 변경 | `TestContextReadsRulesFromBase` |
| 규칙 파일은 기준 브랜치에서만 읽기 | analyze의 checkout `ref`를 head나 기본값으로 변경 | `TestReviewWorkflowCheckoutRefs` |
| 규칙 변경 PR은 사람 검토 | `plan` 판정 3 | `TestPlanRuleFileChangeNeedsHumanReview` |
| 규칙 파일의 이름 변경 감지 | `previous_filename` 확인 | `TestPlanRuleFileRenamedAway` |
| 잘린 파일 목록은 사람 검토 | `plan` 판정 4 | `TestPlanTruncatedFilesNeedsHumanReview` |
| diff 숨김 방지 | `--attr-source` | `TestContextIgnoresHeadGitattributes` |
| 심볼릭 링크 규칙 제외 | 모드 확인 | `TestContextSkipsSymlinkRule` |
| 고객 데이터 차단 | `customer` 확인 | `TestContextRefusesCustomerScope` |
| artifact 항목 제한 | 이름 일치 확인 | `TestReadArtifactRejectsUnexpectedEntries` |
| 압축 폭탄 제한 | 풀 때의 길이 제한 | `TestReadArtifactLimitsExpandedSize` |
| 분석 artifact 대조 | digest 비교 | `TestPlanRejectsDigestMismatch` |
| 새 커밋에 옛 리뷰 게시 방지 | `plan` 판정 2 | `TestPlanStaleHead` |
| 중복 게시 방지 | 표식 확인 | `TestPlanAlreadyPosted` |
| 승인·변경 요청 금지 | `event` 상수 | `TestPlanReviewEventIsComment` |
| 캐시 오염 방지 | `cache: false` | `TestReviewWorkflowNoCache` |

### 이슈의 완료 조건

| 완료 조건 | 테스트 |
|---|---|
| actionlint 통과 | `scripts/lint-workflows.sh`(CI) |
| analyze·test에 쓰기 권한 없음, publish·test에 모델 키 없음 | `TestReviewWorkflowPermissions`, `TestReviewWorkflowSecretScope` |
| head에서 규칙 파일을 바꾼 fixture PR이 base 규칙으로 리뷰됨 | `TestRuleChangePREndToEnd`: base와 head의 `AGENTS.md`가 다른 저장소에서 `context`를 돌려 `rules.json`에 base 문장만 있음을 확인 |
| 같은 PR에 사람 검토 표시 | 같은 테스트가 이어서 고정 지적으로 artifact zip을 만들어 `plan`을 돌리고, `review.json`이 `human_review` 표식을 갖고 `comments`가 비었음을 확인 |

- 셋째 조건은 모델 입력까지만 확인함. 모델이 그 입력을 쓰는지는 #5의 fake 응답 테스트가 `rules.json`을 프롬프트에 넣는 것으로 확인
- 구현 PR은 `Refs #7`로 열고, 이슈를 닫지 않는 이유에 #5 연결 뒤 이 조건을 다시 확인해야 함을 적음

### 워크플로 검사 규칙

`checkReviewWorkflow(src []byte) []string`이 어긴 규칙의 이름을 돌려줌. 실제 파일에서는 빈 목록, 아래 변형마다 해당 이름이 나와야 함.

- 트리거는 `workflow_call` 하나. job은 `test`, `analyze`, `publish` 셋
- 최상위 `permissions`는 빈 맵. job별 `permissions`는 「job별 권한」 표와 키·값이 정확히 일치. 없는 경우, `write-all`·`read-all` 문자열, 추가 키 모두 위반
- `secrets.`와 `secrets[`가 나오는 곳은 analyze의 「지적 생성」 단계 `env` 하나. `github.token`은 publish의 「PR 상태 읽기」와 「리뷰 게시」 `env` 둘
- 모든 `uses`는 `@` 뒤 40자 16진
- 모든 `actions/checkout`에 `persist-credentials: false`. test 밖의 `ref`는 `job.workflow_sha`나 `github.event.pull_request.base.sha`
- `actions/setup-go`에 `cache: false`. `actions/cache` 사용 없음
- `actions/download-artifact`는 `artifact-ids`를 쓰고 `skip-decompress: true`, `digest-mismatch: error`. `name`·`pattern`은 위반
- `run` 안에 `${{` 없음
- `pull_request_target`, `workflow_run`, `continue-on-error` 문자열 없음
- 중복 키, YAML 앵커·별칭은 위반. 검사와 실제 해석이 갈리는 길을 없앰

`examples/caller.yml`은 `TestCallerExample`이 따로 봄: 트리거는 `pull_request` 하나, `secrets: inherit` 없음, `uses`가 40자 SHA, 호출 job의 권한이 `contents: read`와 `pull-requests: write`, `with`·`secrets`의 이름이 `review.yml`에 선언된 이름.

### 그 밖의 테스트

- `TestIsRuleFile`: 목록의 각 줄, 대소문자, `web/src/hooks/useX.ts`와 `docs/rules/a.md`는 거짓
- `TestContextTestStatus`: 다섯 `status`, 종료 코드 256과 모르는 필드는 `invalid`
- `TestContextRuleSizeLimit`: 256KiB 경계
- `TestPlanDecisionOrder`: 판정 표의 여러 조건이 겹칠 때 위의 것이 이김
- `TestPlanThresholdBoundary`: 문턱과 같은 확신은 게시
- `TestPlanNoAnalysis`: 분석이 없고 규칙 변경도 없으면 게시 없음, 규칙 변경이 있으면 사람 검토
- `TestPlanMarkerFromOtherUserIgnored`: 다른 작성자의 같은 표식은 무시
- `TestPlanEscapesPaths`: 백틱·`@`·URL이 든 경로
- `TestPlanMultiLineComment`: 한 줄과 여러 줄 지적의 `line`·`start_line`

## 검증 명령

`scripts/lint-workflows.sh`:

```bash
#!/usr/bin/env bash
# actionlint 1.7.12는 job.workflow_repository와 job.workflow_sha를 모른다. 이 두 이름의 오류만 제외한다.
set -euo pipefail
cd "$(dirname "$0")/.."
go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.12 \
  -ignore 'property "workflow_(repository|sha)" is not defined in object type' \
  .github/workflows/*.yml examples/*.yml
```

- 두 속성은 공식 문서에 있음 [2]. actionlint의 지원 요청은 https://github.com/rhysd/actionlint/issues/705 이고 1.7.12에는 없음. 지원 버전이 나오면 `-ignore`를 지움
- `workflow_shaa` 같은 오타는 계속 오류로 나오는 것을 확인함
- `ubuntu-latest`에는 shellcheck가 있어 CI에서는 `run` 스크립트도 검사됨. 로컬에 shellcheck가 없으면 이 검사는 빠짐

| 명령 | 기대 결과 |
|---|---|
| `test -z "$(gofmt -l .)" && go vet ./... && golangci-lint run ./...` | 종료 코드 0 |
| `go test -race ./...` | 종료 코드 0, 건너뛴 테스트 없음 |
| `bash scripts/lint-workflows.sh` | 출력 없음, 종료 코드 0 |
| `uvx zizmor==1.33.1 --offline .github/workflows/review.yml examples/caller.yml` | `No findings to report` |
| `bash scripts/fetch-pr.sh bot-loop/review-bot 19 <임시 폴더>` | `pr.diff`, `files.json`, `reviews.json`, `pull.json` 생성. `GH_TOKEN` 필요 |
| 위 폴더로 `reviewbot plan` 실행 | 닫힌 PR이라 `action: none`, `reason: closed` |

shellcheck까지 포함한 로컬 확인. 기대 결과는 출력 없음, 종료 코드 0.

```bash
docker run --rm -v "$PWD:/w" -w /w rhysd/actionlint:1.7.12 \
  -ignore 'property "workflow_(repository|sha)" is not defined in object type' \
  .github/workflows/review.yml .github/workflows/ci.yml examples/caller.yml
```

- zizmor는 CI에 넣지 않고 구현 때 한 번 돌림. 초안에서 고정하지 않은 액션은 잡았지만 `permissions: write-all`, `cache: true`, `persist-credentials: true`로 바꾼 것은 기본 설정에서 보고하지 않았음. 이 규칙들은 Go 테스트가 맡음

## 확인한 것과 확인 못 한 것

확인함:

- 위 `review.yml`·`caller.yml`의 actionlint(shellcheck 포함)·zizmor 통과
- `.gitattributes`에 `*.go -diff`를 넣은 head의 diff가 기본 설정에서는 `Binary files … differ`로 가려지고, `--attr-source=<base>`에서는 내용이 나옴(git 2.54.0). 이 옵션은 git 2.41에 추가됨 [13]
- PR #19에서 GitHub의 `.diff`와 위 `git diff` 명령의 출력이 바이트까지 같음. 이름 변경과 바이너리가 없는 PR 한 건
- 테스트 결과 JSON 단계: UTF-8이 아닌 바이트, 빈 명령, 64KiB 초과 로그(macOS, `timeout` 제외)

확인 못 함. #9에서 실제 실행으로 확인할 것:

- 호출부터 게시까지의 전체 실행. 워크플로를 GitHub에서 돌리지 않음
- [미확인] `contents` 권한이 없는 publish의 토큰으로 공개된 이 저장소를 checkout할 수 있는지. 안 되면 publish에 `contents: read`가 필요하고 README 「권한 경계」 표가 바뀌므로 사람 리뷰 두 명을 거침
- [미확인] 포크 PR에서 읽기로 낮아진 토큰과 publish의 쓰기 권한 요청이 부딪혀 실행 자체가 시작되지 않는지
- [미확인] test job의 artifact 업로드 토큰이 job이 끝난 뒤에도 유효한지. 유효해도 digest 대조에서 걸리도록 설계함
- [미확인] `upload-artifact`의 `artifact-digest`와 `skip-decompress`로 받은 바이트의 SHA-256이 실제로 같은지. 소스에서는 둘 다 전송한 바이트의 SHA-256
- [미확인] 각 job의 「Set up job」 로그에 찍히는 `GITHUB_TOKEN Permissions`가 표와 같은지
- [미확인] 규칙 파일 목록이 실제 호출 저장소에서 사람 검토를 얼마나 자주 만드는지

## 사람이 정할 것

- 규칙 파일 목록에서 빼거나 더할 항목. 위 목록으로 구현하고 #9 뒤에 조정
- `confidence_threshold` 기본값. #2
- 호출 저장소의 `.github/` CODEOWNERS 요구 여부. #9

## 참고

1. 재사용 워크플로의 권한, 컨텍스트, 동시성: https://docs.github.com/en/actions/reference/workflows-and-actions/reusing-workflow-configurations
2. `job.workflow_repository`, `job.workflow_sha`: https://docs.github.com/en/actions/reference/workflows-and-actions/contexts#job-context
3. 포크·Dependabot PR의 비밀값과 토큰: https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#pull_request
4. `pull_request_target`의 위험과 `pull_request`의 워크플로 출처: https://docs.github.com/en/actions/reference/security/securely-using-pull_request_target
5. `permissions` 계산과 포크 설정: https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-syntax#permissions
6. 비밀값 접근 범위와 스크립트 주입: https://docs.github.com/en/actions/reference/security/secure-use, https://docs.github.com/en/actions/concepts/security/script-injections
7. artifact 이름 충돌, digest, 압축 해제: https://github.com/actions/upload-artifact/tree/v7.0.2, https://github.com/actions/download-artifact/tree/v8.0.2, https://github.com/actions/toolkit/blob/main/packages/artifact/src/internal/download/download-artifact.ts
8. `fetch-depth: 0`의 범위: https://github.com/actions/checkout/blob/v7.0.1/src/ref-helper.ts
9. `setup-go`의 `cache` 기본값: https://github.com/actions/setup-go/blob/v7.1.0/action.yml
10. `pull_request_target` 기본 차단: https://github.blog/changelog/2026-11-02-pull_request_target-blocked-by-default-december-2
11. GitHub App 권한별 API: https://docs.github.com/en/rest/authentication/permissions-required-for-github-apps#repository-permissions-for-pull-requests
12. 파일 목록 상한과 리뷰 생성: https://docs.github.com/en/rest/pulls/pulls#list-pull-requests-files, https://docs.github.com/en/rest/pulls/reviews#create-a-review-for-a-pull-request
13. `git --attr-source`: https://github.com/git/git/blob/master/Documentation/RelNotes/2.41.0.adoc
