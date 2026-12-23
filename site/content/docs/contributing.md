---
title: 기여하기
weight: 14
---

이 페이지는 코드와 문서를 수정하고 반영하는 절차를 설명하며, 사람과 AI 에이전트(Claude Code, Codex) 모두에 동일한 규칙을 적용합니다.

## 개발 환경

| 도구 | 버전 | 용도 |
|---|---|---|
| Go | 1.25 이상 | 빌드와 테스트 |
| Node | 22에서 테스트함 | npm 패키지 테스트 |
| `xmllint` | | XSD 검사(없으면 일부 Go 테스트를 건너뜀) |
| Hugo extended | 0.157.0에서 확인함 | 문서 사이트 미리보기 |

## 저장소 구조

| 경로 | 내용 |
|---|---|
| `cmd/ddi-xlsx/` | CLI 진입점(파일 입출력은 이곳에서만 처리) |
| `cmd/ddi-xlsx-server/` | 내부 Kubernetes 배포용 문서 서빙 및 S3 패키지 제출 HTTP 서버 |
| `ddi/` | 트리 모델과 XML·JSON 읽기·쓰기 |
| `workbook/` | 트리와 xlsx 간의 변환 |
| `kosac/` | 재단 코드북 엔진(하위 패키지는 [재단 코드북 엔진](/docs/kosac) 참고) |
| `internal/schema/` | `codebook.xsd`에서 생성한 규칙 표와 생성기(`gen/`) |
| `internal/datapackage/` | 코드북 메타 추출, CSV·xlsx→wide·long Parquet(`DECIMAL(38,17)`) 변환, `_MANIFEST.json` 생성 |
| `internal/s3upload/` | S3 호환(SigV4) 단일·멀티파트 업로더 |
| `deploy/k8s/` | 컨테이너 이미지 빌드·`walla-helm` 연동 스펙 및 대시보드 `proxy.ts` 예제 |
| `wasm/` | WebAssembly 진입점 |
| `npm/` | npm 패키지 |
| `xsd/ddi-codebook-2.5/` | 함께 넣어 둔 DDI Codebook 2.5 XSD |
| `testdata/` | 테스트 fixture |
| `docs/superpowers/` | 설계 문서(`specs/`)와 구현 계획(`plans/`) |
| `site/` | 이 문서 사이트(Hugo, Hextra 테마)와 [브라우저에서 실행](playground.md) 페이지 |

## 작업 절차

{{% steps %}}

### 브랜치 만들기

`main`에서 새 브랜치를 만듭니다.

```bash
git switch -c my-change main
```

### 코드와 테스트 고치기

동작을 변경했다면 해당 동작을 검증하는 테스트도 추가하세요. 큰 기능을 다룰 때는 먼저 `docs/superpowers/specs/`의 설계 문서를 확인하세요.

### 문서 고치기

바뀐 동작을 `site/content/docs/`의 해당 페이지에 반영하세요. 자세한 기준은 아래 [문서 규칙](#문서-규칙)을 참고하세요.

### 검사 실행

아래 [검사 명령](#검사-명령)을 실행해 이상이 없는지 확인합니다.

### 커밋과 PR

커밋 메시지 규칙에 맞춰 커밋한 뒤 브랜치를 push하고 PR을 만드세요.

{{% /steps %}}

## 검사 명령

| 명령 | 실행 시점 |
|---|---|
| `go generate ./internal/schema` | XSD나 생성기(`internal/schema/gen/`)를 바꾼 다음 |
| `go vet ./...` | 항상 |
| `go test ./...` | 항상 |
| `scripts/build.sh` | 배포용 빌드, 또는 npm 테스트 전 |
| `node --test npm/test/*.test.mjs` | `npm/`이나 `wasm/`을 바꾼 다음 |
| `scripts/check-docs.sh` | push 전 |

- `internal/schema/table.go`는 자동 생성된 파일이므로 직접 수정하지 마세요.
- `xmllint`가 없으면 XSD 검사를 포함한 테스트를 통째로 건너뛰며 그 안의 golden 비교도 생략됩니다. 전체를 검증하려면 `xmllint`를 설치하세요.
- `scripts/build.sh`는 CLI 실행 파일 여섯 개를 `dist/`에, wasm을 `npm/ddi-xlsx.wasm`에 빌드하고 같은 Go 툴체인의 `wasm_exec.js`도 `npm/`에 복사합니다. wasm과 `wasm_exec.js`는 반드시 같은 Go 버전에서 나와야 합니다.
- npm 테스트는 wasm 파일을 필요로 하므로 먼저 `scripts/build.sh`를 실행해야 합니다.

## 라이선스

기여한 코드와 문서는 이 저장소의 라이선스인 Apache License 2.0으로 배포됩니다. 자세한 내용은 [라이선스](license.md)를 참고하세요.

## 커밋 메시지

- 제목은 한국어 한 줄로 변경 내용을 요약합니다.
- 필요하면 제목 앞에 `fix:`, `test:`, `docs:` 같은 접두어를 붙일 수 있습니다.
- 본문은 `- `로 시작하는 목록으로 작성해 변경 이유와 영향 범위를 적습니다.
- 문서를 수정할 필요가 없는 기능 코드 변경이라면 본문에 `[no-docs]`와 그 이유를 남깁니다.

```text
workbook 셀 읽기 코드를 한 함수로 합침

- read.go와 template.go에 같은 코드가 있었다.
- [no-docs] 동작은 바뀌지 않는다.
```

## PR

PR 설명에는 아래 내용을 포함하세요.

- 무엇을 바꾸었는지
- 어떻게 확인했는지(실행한 검사 명령)
- 바꾼 문서 페이지, 또는 `[no-docs]` 사유

CI는 PR마다 문서 검사와 사이트 빌드를 실행하며, `main`에 merge되면 사이트를 GitHub Pages에 자동 배포합니다.

## 문서 규칙

### 문서를 고쳐야 하는 변경

아래 경로의 파일(테스트 파일 제외)을 수정하면 문서도 같은 브랜치에서 함께 업데이트하세요.

| 경로 | 예 |
|---|---|
| `cmd/`, `ddi/`, `workbook/`, `kosac/`, `wasm/`의 `.go` 파일 | CLI 옵션, 변환 규칙, 오류 문구 |
| `npm/index.js`, `npm/index.d.ts` | SDK 함수 |
| `kosac/xsd/*.xsd` | kosac XSD 초안 |
| `kosac/template/*.xlsx` | 내장 양식 |
| `kosac/check/*.txt` | 내장 표준코드 목록 |

- 재단 코드북 관련 변경은 `site/content/docs/kosac/`의 해당 페이지에 반영하세요.
- 재단 검사 코드나 코드 목록 변경은 `site/content/docs/kosac/validation.md`에 반영하세요.
- WASM이나 npm API 변경은 `site/content/docs/npm.md`에 반영하세요.
- CLI·범용 DDI·편집용 Excel 변경은 `site/content/` 아래 해당 페이지나 `README.md`에 반영하세요.

### 문서 검사

`scripts/check-docs.sh`는 현재 `HEAD`를 기준 커밋(로컬은 `origin/main`, CI는 PR 대상 커밋 또는 푸시 직전의 `main`)과 비교합니다.
기능 코드를 바꿨는데 문서가 함께 추가·수정되지 않으면 검사가 실패합니다.

검사가 실패하면 아래 두 가지 중 하나를 진행하세요.

1. 바뀐 동작을 문서에 반영하고 커밋합니다.
2. 문서 수정이 불필요한 변경이라면 관련 기능 파일을 바꾼 커밋 메시지에 `[no-docs]` 한 줄을 넣고 다른 줄에 이유를 적습니다(테스트 파일만 바뀐 경우에는 문서 검사를 요구하지 않습니다).

검사는 아래 세 곳에서 실행됩니다.

| 실행 위치 | 실행 시점 | 설정 파일 |
|---|---|---|
| Claude Code | `git push`, `gh pr create` 전 | `.claude/settings.json` |
| Codex | `git push`, `gh pr create` 전 | `.codex/hooks.json` |
| GitHub Actions | PR 및 main 푸시 | `.github/workflows/docs.yml` |

에이전트 훅이 실패하면 push나 PR 생성이 중단되고 실패 이유가 출력됩니다.

{{< callout type="info" >}}
Codex는 신뢰한 프로젝트에서만 프로젝트 훅을 로드합니다. 처음 사용할 때는 Codex CLI에서 `/hooks`를 실행해 이 훅을 신뢰하도록 설정하세요.
{{< /callout >}}

### 쓰기 규칙

문서는 읽는 사람이 바로 이해할 수 있는 자연스러운 한국어로 씁니다.

- 설명은 `~합니다`, 절차의 지시는 `~하세요`로 통일합니다.
- 어색한 번역투(불필요한 지시어 남발, 조건절 뒤 기계적인 쉼표, 무생물 주어 직역)는 피하고 한국어 어순에 맞게 이어 씁니다.
- `~일 수도 있습니다`, `아마`, `보통`처럼 모호한 추측 대신 확인된 사실과 동작 조건을 씁니다.
- 세 가지 이상을 나열할 때는 목록이나 표로 정리합니다.
- 코드, 명령어, 파일 경로, 오류 문구 원문은 번역하거나 변형하지 않고 `코드`로 표기합니다.

한 개념에는 아래 표의 용어를 일관되게 사용합니다.

| 단어 | 뜻 |
|---|---|
| 검사 | 도구, 테스트, `xmllint`가 수행하는 자동 확인 |
| 확인 | 사람이 직접 눈으로 검토하는 일 |
| 워크북 | 도구가 읽고 쓰는 xlsx 파일 |
| 양식 | 빈 워크북(재단 양식은 KOSAC v3.2·v4.0·v4.2.3 xlsx) |
| 오류 | 도구가 입력을 거부하고 중단하는 결과 |
| 경고 | 도구가 알림을 남기되 변환은 끝까지 진행되는 결과 |

### 미리보기

`site/` 디렉터리에서 Hugo 개발 서버를 실행합니다.

```bash
cd site
hugo server
```

브라우저에서 `http://localhost:1313/ddi-xlsx/`를 여세요.

[브라우저에서 실행](playground.md) 페이지는 `npm/`의 SDK와 WASM을 사용합니다(`site/hugo.yaml`의 `mounts` 설정을 통해 `/playground/sdk/`로 서빙). 이 페이지를 로컬에서 미리 보려면 먼저 저장소 루트에서 `scripts/build.sh`를 실행하세요. CI에서는 사이트를 빌드할 때마다 WASM을 새로 빌드합니다.

플레이그라운드 화면 코드는 `site/layouts/_shortcodes/playground.html`과 `site/static/playground/`에 있으므로, SDK 함수를 추가하거나 변경했다면 이 화면에서도 정상 동작하는지 확인하세요.

### 새 페이지 추가

1. `site/content/docs/`에 Markdown 파일을 만드세요.
2. front matter에 `title`과 `weight`(사이드바 정렬 순서)를 적으세요.
3. 다른 페이지를 링크할 때는 상대 경로 `.md` 형식을 사용하세요(예: `[CLI 사용법](cli.md)`).
