---
title: 데이터 플랫폼 제출
weight: 4
width: wide
toc: false
---

이 페이지에서는 재단 코드북 양식(`.xlsx` 또는 DDI 2.5 `.xml`), 응답데이터(`.csv`, `.xlsx`, 또는 이미 만든 `.parquet`), 부속문서를 검사·변환한 뒤 내부 Ncloud Storage 버킷으로 한 패키지로 제출합니다.

- 대용량 응답데이터와 보고서는 5 MiB 단위로 나누어 서버에 올립니다.
- CSV·Excel 응답데이터는 코드북 변수 정의에 맞춰 `wide.parquet`과 6열 `long.parquet`(`value_num` `DECIMAL(38,17)`)으로 자동 변환합니다.
- 모든 파일 전송이 끝난 뒤 전체 파일 기준 MD5와 메타정보를 담은 `_MANIFEST.json`을 마지막에 올려 전송 완료를 표시합니다.

{{< submit >}}

## 업로드 경로 규격

제출이 완료되면 아래 경로에 새 `transferId`(`YYYYMMDDTHHMMSSZ_{영숫자 4자리}`, UTC)로 패키지가 생성됩니다. 기존 전송을 덮어쓰지 않으므로 수정 후에는 다시 제출하세요.

```text
walla/inbound/{studyId}/{transferId}/
├── codebook/{studyId}_codebook_v{templateVersion}.xml
├── data/{studyId}_{fileId}_wide.parquet
├── data/{studyId}_{fileId}_long.parquet
├── docs/{studyId}_{docType}_{seq}.{pdf|hwp|hwpx|xlsx|docx}
└── _MANIFEST.json
```

## 검사 항목

- **코드북 검사**: 재단 양식 구조, 버전별 규칙, DDI 2.5 XSD(`xmllint`)를 실행합니다.
- **응답데이터 검사**: 코드북 변수 일치, 행 수(`caseQnty`), long 행 수(`caseQnty × varQnty`), 수치형 변수 값 형식을 검사합니다.
- **제출 차단과 예외**: 반려(`R`) 항목이 있으면 제출이 차단됩니다. 개발 환경(`ALLOW_FORCE_UPLOAD=true`)에서만 사유를 적고 강제 제출을 진행할 수 있습니다.
