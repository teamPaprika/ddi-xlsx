---
title: 브라우저 코드북 검사실
weight: 8
---

{{< callout type="info" >}}
문서 사이트의 [브라우저에서 실행](/docs/playground) 페이지에서 같은 검사와 모든 변환을 바로 써 볼 수 있습니다. 이 페이지에서는 검사실 자체를 HTML 파일 하나로 빌드하는 방법을 설명합니다.
{{< /callout >}}

검사실은 Go WASM과 [SDK](npm.md)를 Web Worker에서 실행하며 파일 검사, 코드북 변환, JavaScript REPL을 제공합니다. 기본 검사·변환 코드는 입력 파일을 외부로 보내지 않지만, 사용자가 직접 작성한 REPL 코드는 일반 브라우저 JavaScript로 실행됩니다.

## 빌드와 실행

Go 1.25 이상과 Node.js 18 이상이 필요합니다. 저장소 루트에서 다음 명령을 실행하세요.

```bash
node demo/build.mjs
```

빌드가 끝나면 `demo/dist/index.html`을 브라우저에서 여세요. 이 HTML 파일 안에 WASM, 같은 Go 버전의 로더, SDK, Worker가 모두 들어 있어 Node 서버나 CDN 없이 정적 호스팅에도 그대로 사용할 수 있습니다. 단, 브라우저가 gzip 압축 해제를 위한 `DecompressionStream`을 지원해야 합니다.

빌드 과정에서 `npm/ddi-xlsx.wasm`과 `npm/wasm_exec.js`도 함께 생성됩니다. 로컬 캐시에 없는 Go 모듈은 빌드 시 자동으로 내려받으며, 생성된 HTML과 WASM·로더 파일은 Git 추적에서 제외됩니다.

## 입력과 실행

XML·JSON 파일을 고르면 DDI 형식을 선택하고, Excel 파일을 고르면 일반 DDI 편집용 양식과 재단 양식 중 하나를 선택하세요.
내장 예시는 합성 DDI와 빈 양식이며 실제 고객 응답 데이터는 포함하지 않습니다.
화면에서는 최대 20 MiB 이하의 파일만 받습니다.

```js
return await api.checkCodebook(input, { format });
```

REPL에서는 `api`, `input`, `format`, `examples`, `state`, `console`, `download`를 사용할 수 있습니다. `state`는 실행 간에 값을 유지하며, 런타임 초기화를 누르면 Worker와 `state`가 함께 새로 만들어집니다. 오래 걸리는 코드는 런타임 초기화로 중단할 수 있고, `download(name, data)`는 REPL 전용으로 파일 받기 버튼을 만들어 주는 보조 함수입니다.

## 검사 범위

실행 범위는 SDK의 [코드북 검사](npm.md#코드북-검사)와 같으며, XSD·응답 CSV·외부 기준정보·재코딩 실행은 검사하지 않습니다. 따라서 재단 양식 검사 결과만으로 최종 제출 가능 여부를 확정할 수는 없습니다.
표준 DDI 출력은 현재 Go 코어 구현을 따르며, 과거 `kosac:` 확장 출력 형식으로는 변환하지 않습니다.

## 검사 명령

빌드한 뒤 다음 명령을 실행하세요.

```bash
node --test npm/test/check.test.mjs demo/bundle.test.mjs demo/app.test.mjs
```

SDK 검사는 실제 WASM을 호출하고, 번들 검사는 내장 Worker와 REPL을 Node 환경에서 실행합니다.
화면 검사는 DOM 대역을 이용해 입력 형식 선택과 결과 표시만 확인하므로, 실제 브라우저의 화면·접근성 검사를 대신하지는 못합니다.
