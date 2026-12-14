---
title: Go 라이브러리
weight: 6
---

범용 변환기는 `workbook` 패키지에 있습니다. 각 함수는 파일을 직접 읽거나 쓰지 않고 바이트 입력을 받아 바이트로 결과를 반환합니다.

```go
import "github.com/teamPaprika/ddi-xlsx/workbook"

// src는 DDI 2.5 문서(XML 또는 JSON)의 바이트입니다.
xlsx, warnings, err := workbook.ToXLSX(src)

// 워크북을 XML과 JSON으로 되돌립니다. 두 출력은 같은 트리를 담습니다.
xmlOut, jsonOut, warnings, err := workbook.FromXLSX(xlsx)

// 빈 양식 워크북을 만듭니다.
blank, err := workbook.Template()
```

## 함수

| 함수 | 입력 | 출력 |
|---|---|---|
| `ToXLSX` | DDI 2.5 XML 또는 JSON 바이트 | xlsx 바이트, 경고 목록 |
| `FromXLSX` | xlsx 바이트 | XML 바이트, JSON 바이트, 경고 목록 |
| `Template` | 없음 | 빈 양식 xlsx 바이트 |

입력 형식은 내용으로 자동 판별합니다. 입력 조건은 [받는 입력](input.md), 빈 양식 구성은 [빈 양식으로 시작하기](blank-template.md)를 참고하세요.

## 경고와 오류

- `warnings`는 경고 메시지 목록입니다. 경고가 있더라도 변환 자체는 완료된 상태입니다.
- `FromXLSX`가 셀 내용 때문에 실패하면 오류 메시지가 셀 주소로 시작합니다(예: `Categories!A12: …`).
- 변환이 성공해도 출력 XML이 XSD 유효성을 통과한다고 보장하지는 않습니다. 수정한 워크북의 출력은 [CLI 사용법](cli.md#출력-xml-검사)에 따라 따로 검사하세요.

## 재단 코드북 엔진

재단 양식을 다루는 패키지는 `kosac`, `kosac/check`, `kosac/template`, `kosac/universe`입니다. 자세한 사용법은 [재단 Go API](kosac/go-api.md)에서 확인할 수 있습니다.
