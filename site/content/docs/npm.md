---
title: Node·브라우저 SDK
weight: 7
---

npm 패키지는 같은 변환기를 WebAssembly로 실행합니다. 설치 방법은 [설치](install.md)를 참고하세요.

## 함수

```ts
ddiToXlsx(input: string | Uint8Array): Promise<{ xlsx: Uint8Array; warnings: string[] }>
xlsxToDdi(xlsx: Uint8Array): Promise<{ xml: string; json: string; warnings: string[] }>
templateXlsx(): Promise<Uint8Array>
checkCodebook(input: string | Uint8Array, options?: { format?: 'ddi' | 'ddi-xlsx' | 'kosac-xlsx' }): Promise<CheckReport>
kosacTemplateXlsx(): Promise<Uint8Array>
kosacToDdi(xlsx: Uint8Array): Promise<{ xml: string | null; json: string | null; issues: CheckIssue[] }>
```

[브라우저에서 실행](playground.md) 페이지에서 이 함수들을 설치 없이 바로 실행해 볼 수 있습니다.

- `ddiToXlsx`는 DDI XML이나 JSON을 워크북으로 변환합니다.
- `xlsxToDdi`는 워크북을 XML과 JSON으로 되돌립니다. 두 출력은 동일한 트리를 담습니다.
- `templateXlsx`는 빈 양식 워크북 바이트를 반환합니다. 양식 구성은 [빈 양식으로 시작하기](blank-template.md)를 참고하세요.
- `kosacTemplateXlsx`는 일반 DDI 편집용 양식과 구분되는 재단 v4.2.3 빈 양식을 반환합니다.
- `kosacToDdi`는 재단 v3.2·v4.0·v4.2.3 양식을 표준 DDI XML과 JSON으로 변환합니다. 변환 순서는 CLI의 `kosac-xml`과 같으며, XSD 검사는 CLI에서 따로 실행해야 합니다.
  - 양식 구조 검사에서 반려되면 `xml`과 `json`은 `null`이 되고 `issues`에 반려 사유가 담깁니다.
  - 변환이 완료되면 `issues`에 S05 경고와 ID·참조 검사 결과가 담깁니다. 버전별 내용 규칙을 확인하려면 `checkCodebook`을 함께 호출하세요.
  - 필수 항목 `TITLE`이 비어 있는 등 코드북을 조립할 수 없는 경우에는 `Error`로 거부됩니다.

## 코드북 검사

`checkCodebook`은 현재 Go 엔진의 검사를 실행하며 `format`의 기본값은 `ddi`입니다.
XML·JSON은 문자열이나 `Uint8Array`로, Excel은 `Uint8Array`로 넘기세요.

| 형식 | 실행하는 검사 |
|---|---|
| `ddi` | XML·JSON 읽기, 지원하는 ID·변수·파일 참조 검사, `kosac:` 확장 반려 |
| `ddi-xlsx` | 편집용 워크북을 DDI로 변환한 뒤 위 검사 실행 |
| `kosac-xlsx` | 재단 v3.2·v4.0·v4.2.3 양식 읽기와 버전별 코드북 규칙 검사 |

```js
import { checkCodebook } from 'ddi-xlsx';

const report = await checkCodebook(input, { format: 'kosac-xlsx' });
console.log(report.issues, report.steps);
```

결과 객체에는 `format`, `templateVersion`, `rejections`, `warnings`, `issues`, `steps`가 포함됩니다. `templateVersion`은 양식을 읽은 경우에만 채워집니다.
각 `issues` 항목에는 규칙(`Rule`), 등급(`Level`), 위치, 실제값, 기대값, 메시지가 들어 있습니다.
`steps`의 상태는 `pass`, `fail`, `warning`, `report`, `not_run` 중 하나입니다.
v4.2.3의 재단 확인 항목은 `issues`에서 `Level: "I"`로 표시되며, 전체 개수는 `reports`에 들어 있습니다.
양식 구조가 반려되면 내용 검사는 `not_run` 상태로 남습니다.

WASM에서는 입력 형식에 따라 `READ`, `REF`, 양식 구조를 검사합니다. 구조·내용 단계 ID는 v4.2.3에서는 `STRUCTURE`·`PROFILE`, 이전 양식에서는 `S05`·`C`입니다.
`XSD`, `REFERENCE`, `RESPONSE`, `RECODING` 단계는 `not_run`으로 표시되며, 각 단계의 `detail`에서 해당 단계를 실행하는 환경을 확인할 수 있습니다.
`kosac:` 확장은 REF 단계에서 `DDI-EXTENSION`으로 반려됩니다. 자세한 내용은 [XML 검사와 양식 파일](kosac/validation.md)을 참고하세요.

문서 수준의 오류는 `issues`로 반환되고, 지원하지 않는 `format`이나 잘못된 입력 자료형, WASM 실행 실패는 예외로 거부됩니다.
브라우저에서 파일 검사와 JavaScript 코드를 실행하려면 [브라우저 코드북 검사실](browser-check.md)을 참고하세요.

## Node 예시

```js
import { readFile, writeFile } from 'node:fs/promises';
import { ddiToXlsx, xlsxToDdi } from 'ddi-xlsx';

const { xlsx, warnings } = await ddiToXlsx(await readFile('codebook.xml'));
await writeFile('codebook-npm.xlsx', xlsx);

const out = await xlsxToDdi(await readFile('codebook-npm.xlsx'));
await writeFile('codebook-npm-edited.xml', out.xml);
await writeFile('codebook-npm-edited.json', out.json);
```

`writeFile`은 같은 이름의 파일이 있으면 덮어씁니다.

## 오류

| 원인 | 결과 | 조치 |
|---|---|---|
| 변환할 수 없는 입력 | 변환기의 오류 메시지를 담은 `Error`로 거부되며 해당 호출만 실패합니다. | 오류 메시지에 표시된 셀이나 요소를 수정하세요. |
| 메모리 부족으로 변환기 정지 | `ddi-xlsx converter stopped; try again` 오류로 거부됩니다. | 다시 호출하면 다음 호출에서 변환기를 새로 로드합니다. |

같은 입력은 다시 실패할 수 있으므로, 반복해서 실패하는 코드북은 CLI로 변환하세요.

## wasm 로드

- wasm은 처음 호출할 때 한 번만 로드합니다.
- Node에서는 로컬 파일에서 읽고, 브라우저에서는 `fetch`로 내려받습니다.

## 브라우저에서 쓸 때

- 패키지는 ES 모듈입니다.
- `index.js`는 같은 위치에서 `ddi-xlsx.wasm`을 찾습니다(`new URL('./ddi-xlsx.wasm', import.meta.url)`). 번들러를 사용한다면 이 파일이 함께 배포되는지 확인하세요.
- 서버는 `.wasm` 파일을 `Content-Type: application/wasm`으로 응답해야 합니다. 다른 타입이면 브라우저가 모듈을 로드하지 못합니다.
- WASM 파일 크기는 빌드 버전에 따라 다르며, gzip 압축을 적용하면 전송 크기를 줄일 수 있습니다.
- 변환은 호출한 스레드에서 완료될 때까지 실행되므로, 메인 스레드에서 호출하면 작업 중 화면이 멈출 수 있습니다.

## 큰 코드북

브라우저에서 큰 코드북을 변환할 때는 Web Worker 안에서 실행하는 것이 좋습니다. 아래는 합성 코드북 두 개로 측정한 결과입니다.

- 파일 A: 변수 700개, 변수마다 범주 40개(`Categories` 시트 10.5 MB)
- 파일 B: 변수 3,358개, 변수마다 범주 10개

| 런타임 | 파일 | 시간 | 메모리 |
|---|---|---|---|
| Node 22의 wasm | A | DDI → xlsx 약 1.3초, xlsx → DDI 약 2.6초 | 약 0.7 GB |
| CLI(네이티브) | A | DDI → xlsx 약 0.22초, xlsx → DDI 약 0.44초 (왕복 약 0.7초) | 측정하지 않음 |
| CLI(네이티브) | B | 왕복 약 0.95초 | 측정하지 않음 |

브라우저 환경에서는 큰 코드북의 시간과 메모리를 별도로 측정하지 않았습니다.

wasm 내부에서 메모리가 부족하면 해당 호출은 `ddi-xlsx converter stopped; try again` 오류로 거부됩니다. 다음 호출에서는 wasm을 새로 로드하므로 페이지를 새로 고치거나 프로세스를 다시 시작할 필요가 없습니다.
