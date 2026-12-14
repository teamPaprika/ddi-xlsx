---
title: 재단 Go API
weight: 2
---

```go
cb, issues, err := template.Read(input, template.ReadOptions{})
if err != nil { return err }
if cb == nil { return fmt.Errorf("양식 구조 반려: %v", issues) }
issues = append(issues, check.Check(cb, referenceData)...)
// 호출자가 반려·경고를 확인하고 초안과 담당자 입력을 확정합니다.
kosac.DeriveDefaults(cb, referenceData)
if err := kosac.AssignIDs(cb, previousModel); err != nil { return err }
root, err := cb.Tree()
if err != nil { return err }
xmlOut, jsonOut := ddi.WriteXML(root), ddi.WriteJSON(root)
issues = append(issues, check.ValidateXML(xmlOut, validator)...)
```

위는 호출 순서의 예시입니다. `issues`에 따른 반려·승인 정책과 실제 파일 저장은 호출하는 쪽에서 구현해야 합니다.
`previousModel`은 이전 변환 때 보관해 둔 재단 모델입니다.

- `template.Read` → `template.Write` → `template.Read` 왕복에서는 버전별 원본 레코드를 보존하지만, 모델의 분석·승인·연결 정보까지 양식에 없는 열로 저장하지는 않습니다.
- `Tree`, `XML`, `JSON` 변환은 입력 모델을 변경하지 않는 반면, `DeriveDefaults`와 `AssignIDs`는 모델을 직접 수정하므로 원본 모델을 따로 보관해 두세요.
- 표준 출력의 구조화되지 않은 관리 항목은 해당 범위의 `notes` 또는 `txt`로 기록하며, 설명문을 전용 역변환 규약으로 사용하지 않습니다.
- 새 표준 출력은 `ddi.Parse`와 범용 `workbook.ToXLSX`/`FromXLSX`로 읽고 편집할 수 있습니다. 이 편집용 워크북은 재단 제출 양식과 형식이 다릅니다.
- `kosac.Parse`는 과거 `urn:kosac:survey-meta:3.3` 확장 XML·JSON을 읽는 함수이므로, 새 표준 출력은 `ddi.Parse`로 읽으세요.
- 재단 양식의 관리 필드까지 다시 편집하려면 원본 XLSX 파일과 재단 모델을 함께 보관해야 합니다.

### 자동 초안과 Walla 입력

`DeriveDefaults`는 비어 있는 항목에 분석 역할, 묶음, 결측 분류 등의 초안을 채워 주며 이미 채워진 항목은 덮어쓰지 않습니다. 생성된 초안은 담당자가 검토해 확정해야 합니다.
v4.0에서는 입력에 없는 결측 코드를 새로 추가하지 않으며, v4.2.3에서는 `DeriveDefaults`가 모델을 변경하지 않고 작성자가 기록한 변수와 범주를 그대로 사용합니다.

`FromWallaDDI`는 Walla XML·JSON에서 CSV 기준의 재단 초안을 생성합니다.
중복 Parquet 파일은 제외하고 입력에 선언된 시스템 변수는 `SourceSystemVars`에 보관하며, 외부 기관용 Excel에는 Walla 시스템 변수를 추가하지 않습니다.

- Walla 묶음은 변수명 접두로 grid를 추정하지 않고 원본 `varGrp`에서 가져옵니다.
- `Native`는 내부 모델 전용 상태이므로 새 XML에 제품 전용 표시로 저장하지 않습니다.
- 영역, 조사 정보, 추가 v4.0 항목은 호출하는 쪽에서 채워야 합니다. 이 어댑터는 재단 초안에 필요한 항목만 Walla XML에서 가져옵니다.
