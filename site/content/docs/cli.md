---
title: CLI 사용법
weight: 5
---

## 명령

```text
ddi-xlsx to-xlsx   <in.xml|in.json> [-o out.xlsx]
ddi-xlsx from-xlsx <in.xlsx> [--xml out.xml] [--json out.json]
ddi-xlsx template  [-o template.xlsx]
ddi-xlsx kosac-check    <양식.xlsx>
ddi-xlsx kosac-xml      <양식.xlsx> [-o out.xml] [--json out.json]
ddi-xlsx kosac-template [-o kosac-template.xlsx]
```

`kosac-`으로 시작하는 명령은 [KOSAC CLI](kosac/cli.md), `template` 명령은 [빈 양식으로 시작하기](blank-template.md)에서 자세히 다룹니다.

## DDI를 워크북으로 바꾸기

`to-xlsx`는 DDI XML이나 JSON을 워크북으로 변환합니다. `-o`를 생략하면 입력 파일과 같은 위치에 확장자만 `.xlsx`로 바꾼 파일을 만듭니다. 예를 들어 아래 명령은 `codebook.xlsx`를 생성합니다.

```bash
ddi-xlsx to-xlsx codebook.xml
```

출력 경로를 직접 지정하려면 `-o` 옵션을 사용하세요. JSON 입력도 같은 방식으로 처리합니다.

```bash
ddi-xlsx to-xlsx codebook.json -o codebook-edit.xlsx
```

## 워크북을 DDI로 바꾸기

`from-xlsx`는 워크북을 DDI XML, JSON 또는 두 형식 모두로 변환합니다.

```bash
ddi-xlsx from-xlsx codebook.xlsx --xml codebook-edited.xml
```

```bash
ddi-xlsx from-xlsx codebook.xlsx --xml codebook-edited.xml --json codebook-edited.json
```

`--xml`과 `--json`을 모두 생략하면 입력 파일과 같은 위치에 확장자를 `.xml`로 바꾼 XML 파일만 생성합니다.

{{< callout type="info" >}}
원본 `codebook.xml`이 같은 디렉터리에 이미 있으면 `ddi-xlsx from-xlsx codebook.xlsx`는 파일을 쓰지 않고 오류로 종료됩니다. 기본 출력 경로에 파일이 이미 존재하기 때문입니다.
{{< /callout >}}

## 출력 경로 규칙

- 기본 출력 경로에 파일이 이미 있으면 기존 파일을 덮어쓰지 않고 오류로 종료됩니다. 원본 DDI나 수정한 워크북이 실수로 덮어씌워지는 것을 막기 위한 규칙입니다.
- 기본 출력 경로란 `-o`를 생략한 `to-xlsx`·`template`, 또는 `--xml`·`--json`을 생략한 `from-xlsx`가 사용하는 경로를 말합니다.
- `-o`, `--xml`, `--json`으로 경로를 직접 지정한 경우에는 기존 파일을 덮어씁니다.
- 출력 경로가 입력 파일과 같으면 실행이 거부됩니다.
- 옵션은 입력 파일 앞이나 뒤 어디에나 둘 수 있습니다.

## 경고, 오류, 종료 코드

| 결과 | 출력 | 종료 코드 |
|---|---|---|
| 경고 | `warning:`으로 시작하는 줄을 stderr에 출력하고 변환은 끝까지 진행합니다. | 0 |
| 오류 | `error:`로 시작하는 줄을 stderr에 출력합니다. | 1 |
| 명령 형식 오류 | 사용법을 출력합니다. | 2 |

워크북 관련 오류는 문제가 발생한 셀 주소를 함께 표시합니다. 예를 들어 `Categories` 시트의 `varID`가 존재하지 않는 변수를 가리키면 아래와 같은 오류가 나옵니다.

```text
error: Categories!A12: varID "V999" matches no ID on the Variables sheet
```

## 출력 XML 검사

변환이 성공하더라도 출력 XML이 XSD 스키마를 통과한다는 보장은 없습니다. 열 값이나 `Document` 시트, `xml` 셀을 수정했다면 출력 XML을 직접 검사하세요. 아래 명령은 저장소 루트에서 실행합니다.

```bash
xmllint --nonet --noout --schema xsd/ddi-codebook-2.5/codebook.xsd codebook-edited.xml
```

`codebook-edited.xml` 자리에 실제로 검사할 파일 경로를 넣으면 됩니다.
