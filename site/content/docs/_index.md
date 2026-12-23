---
title: 개요
weight: 1
---

`ddi-xlsx`는 DDI Codebook 2.5 문서(XML 또는 JSON)를 편집용 xlsx 워크북으로 변환하고, 수정한 워크북을 다시 DDI로 되돌리는 도구입니다.

연구자와 아카이브 담당자가 코드북을 스프레드시트에서 직접 읽고 고칠 수 있도록 변수 라벨, 질문 문구, 값 라벨, 결측 표시, 노트, 그룹, 연구 메타데이터를 셀 편집으로 다룰 수 있게 합니다.

열에 매핑되지 않는 내용은 같은 행의 `xml` 셀에 XML 원문으로 남기 때문에, [왕복 보장과 손실](roundtrip.md)에 적힌 예외를 제외하면 DDI → xlsx → DDI 왕복 과정에서 내용이 유실되지 않습니다.

## 제공 형태

| 형태 | 설명 | 문서 |
|---|---|---|
| CLI | macOS, Linux, Windows용 단일 실행 파일입니다. | [CLI 사용법](cli.md) |
| Go 라이브러리 | `workbook.ToXLSX`, `workbook.FromXLSX`, `workbook.Template` 함수를 제공합니다. | [Go 라이브러리](go.md) |
| npm 패키지 | Node와 브라우저에서 사용하는 WebAssembly 모듈입니다. | [Node·브라우저 SDK](npm.md) |

npm 레지스트리에는 아직 게시하지 않았습니다.

## 기능과 지원 범위

| 기능 | 입력과 출력 | 현재 범위 |
|---|---|---|
| 범용 변환기 | DDI 2.5 XML·JSON ↔ 편집용 Excel | `Variables`, `Categories`, `Groups`, `Document` 네 시트를 생성합니다. |
| 재단 양식 엔진 | 재단 v3.2·v4.0·v4.2.3 Excel ↔ 재단 모델 → DDI 2.5 XML·JSON | 양식 검사와 표준 요소 매핑을 제공합니다. |
| Node·브라우저 SDK | DDI XML·JSON ↔ 편집용 Excel, 재단 양식 → DDI XML·JSON | 범용 변환, 재단 양식 변환, 코드북 검사, 빈 양식 생성을 WASM으로 제공합니다. [브라우저에서 실행](/docs/playground) 페이지에서 설치 없이 바로 써 볼 수 있습니다. |

{{< callout type="warning" >}}
재단 출력은 DDI 2.5 표준 요소와 속성을 사용합니다. 전체 XSD 검증은 별도 검증기가 필요하며, 새 출력은 `ddi.Parse`로 읽어야 합니다. 원본 재단 양식을 다시 편집하려면 XLSX 파일과 모델을 함께 보관하세요. 자세한 내용은 [재단 코드북 엔진](/docs/kosac)을 참고하세요.
{{< /callout >}}

## 이 도구가 하지 않는 일

이 도구는 코드북의 변환과 검사만 담당합니다. 아래 작업은 호출하는 시스템 쪽에서 처리해야 합니다.

- 응답 데이터 정제
- Parquet 생성
- 승인
- 데이터 플랫폼 적재

## 문서 목록

{{< cards >}}
  {{< card link="/docs/getting-started" title="빠른 시작" icon="play" >}}
  {{< card link="/docs/playground" title="브라우저에서 실행" icon="cursor-click" >}}
  {{% server-only %}}{{< card link="/docs/submit" title="데이터 플랫폼 제출" icon="cloud-upload" >}}{{% /server-only %}}
  {{< card link="/docs/install" title="설치" icon="download" >}}
  {{< card link="/docs/cli" title="CLI 사용법" icon="terminal" >}}
  {{< card link="/docs/go" title="Go 라이브러리" icon="code" >}}
  {{< card link="/docs/npm" title="Node·브라우저 SDK" icon="globe-alt" >}}
  {{< card link="/docs/input" title="받는 입력" icon="document-text" >}}
  {{< card link="/docs/blank-template" title="빈 양식으로 시작하기" icon="document-add" >}}
  {{< card link="/docs/workbook" title="워크북 구조" icon="table" >}}
  {{< card link="/docs/roundtrip" title="왕복 보장과 손실" icon="refresh" >}}
  {{< card link="/docs/kosac" title="재단 코드북 엔진" icon="office-building" >}}
  {{< card link="/docs/contributing" title="기여하기" icon="user-group" >}}
  {{< card link="/docs/license" title="라이선스" icon="scale" >}}
{{< /cards >}}
