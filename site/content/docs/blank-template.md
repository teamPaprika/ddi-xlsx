---
title: 빈 양식으로 시작하기
weight: 10
---

DDI 파일이 없다면 빈 양식 워크북을 생성해 내용을 채운 뒤 DDI로 변환할 수 있습니다.

## 절차

{{% steps %}}

### 빈 양식 만들기

```bash
ddi-xlsx template -o my-study.xlsx
```

`-o`를 지정하지 않으면 현재 디렉터리에 `template.xlsx`를 만듭니다. 이미 파일이 있으면 덮어쓰지 않고 오류로 종료되며, `-o`로 지정한 경로는 덮어씁니다.

### 연구 제목 쓰기

`Document` 시트에서 `titl` 행의 `text` 셀에 연구 제목을 입력합니다.

```text
level  element    text
0      codeBook
1      stdyDscr
2      citation
3      titlStmt
4      titl       연구 제목        (여기에 씁니다)
1      dataDscr
```

### 변수, 값 라벨, 그룹 쓰기

| 시트 | 쓰는 내용 |
|---|---|
| `Variables` | 변수마다 한 행씩 입력합니다. `name`, `label`, `question` 등의 열을 채우고 `ID`는 비워 둘 수 있습니다. |
| `Categories` | 값 라벨마다 한 행씩 입력합니다. `varName`에 변수 이름을, `code`와 `label`에 값과 라벨을 적고 결측값이면 `missing`에 `Y`를 씁니다. |
| `Groups` | 변수 묶음이 있을 때만 작성합니다. `vars`에 변수 이름이나 ID를 공백으로 구분해 적습니다. |

각 열의 자세한 의미는 [워크북 구조](workbook.md)를 참고하세요.

### DDI로 바꾸기

```bash
ddi-xlsx from-xlsx my-study.xlsx --xml my-study.xml --json my-study.json
```

이 명령은 `my-study.xml`과 `my-study.json`을 생성하며, 지정한 경로에 이미 파일이 있으면 덮어씁니다.

{{% /steps %}}

## 빈 양식의 내용

- `Variables`, `Categories`, `Groups`, `Document` 네 개의 시트로 구성됩니다.
- `Variables`, `Categories`, `Groups`에는 머리글 행만 들어 있습니다.
- `Document` 시트에는 DDI 2.5 XSD를 통과하는 최소 구성의 문서가 들어 있습니다.
- 각 시트의 데이터 영역은 Excel 표로 되어 있어 표 바로 아래 행에 입력하면 영역이 자동으로 확장됩니다. 표가 확장되지 않더라도 해당 행은 정상적으로 읽어 들입니다.
- 아무것도 채우지 않은 빈 양식 그대로 DDI로 변환해도 XSD를 통과하는 결과가 나옵니다.

## ID 자동 부여

워크북을 DDI로 바꿀 때(`from-xlsx`) 비어 있는 ID는 자동으로 채워집니다.

| 시트 | 붙이는 ID |
|---|---|
| `Variables` | `V1`, `V2`, `V3` 순서로 1부터 행 순서대로 부여합니다. |
| `Groups` | `VG1`, `VG2` 순서로 부여합니다. |

- `Variables`의 `ID`·`questionID`와 `Groups`의 `ID`를 모두 확인해 이미 쓰인 ID는 건너뜁니다. 예를 들어 `V1`을 직접 입력한 행이 있으면 `ID`가 빈 두 행에는 `V2`와 `V3`이 붙습니다.
- 자동 부여된 ID는 출력 DDI에 기록됩니다. 이 출력을 다시 워크북으로 변환하면 `ID` 열이 채워진 상태가 되며, 다시 DDI로 변환해도 같은 결과가 나옵니다.
- 빈 행에는 ID를 붙이지 않습니다.
- `ID` 열이 비어 있는데 `attributes` 셀에 `ID`가 적혀 있으면 셀 주소와 함께 오류가 발생합니다. ID는 반드시 `ID` 열에 입력하세요.
- DDI를 워크북으로 변환할 때(`to-xlsx`)는 ID를 자동 부여하지 않으므로 입력 DDI의 모든 `var`와 `varGrp`에 `ID`가 있어야 합니다.

{{< callout type="warning" >}}
`ID`가 비어 있는 행에는 변환할 때마다 번호를 새로 붙이므로 행을 추가하거나 삭제하면 다른 변수의 ID가 밀릴 수 있습니다. 다른 곳에서 변수를 ID로 참조한다면 `Variables`의 `ID` 열에 고정 ID를 직접 입력하세요.
{{< /callout >}}

## 이름으로 연결

`Categories`와 `Groups`에서는 변수를 ID 대신 이름으로 가리킬 수 있습니다. 이때 이름은 `Variables` 시트의 `name` 열과 대조하며, 비교 전 셀 앞뒤 공백은 제거하고 대소문자는 구분합니다.

### `Categories`

| `varID` | `varName` | 결과 |
|---|---|---|
| 있음 | 무시 | ID로만 찾습니다. |
| 없음 | 있음 | 해당 이름의 변수가 정확히 하나일 때만 연결합니다. |
| 없음 | 있음, 변수가 없거나 둘 이상 | `varName` 셀 주소와 함께 오류가 발생합니다. |
| 없음 | 없음, 다른 셀은 있음 | `varID` 셀 주소와 함께 오류가 발생합니다. |

여러 파일로 나뉜 데이터셋처럼 변수 이름이 겹칠 수 있는 경우에는 `varID`를 직접 지정하세요.

### `Groups`

`vars`의 각 항목은 아래 순서대로 대상을 찾습니다.

1. `Variables` 시트에 있는 ID와 일치하면 그대로 둡니다.
2. ID는 아니지만 그 이름을 가진 변수가 정확히 하나 있으면 해당 변수의 ID로 바꿉니다.
3. 둘 다 아니면 경고를 남긴 채 그대로 두고 변환을 계속합니다.
