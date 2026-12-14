---
title: 빠른 시작
weight: 2
---

소스에서 CLI를 빌드한 뒤 빈 양식을 만들고 DDI XML·JSON으로 변환하는 절차입니다. 아래 명령 예시는 macOS와 Linux 기준입니다.

## 준비

- Go 1.25 이상
- Git

## 절차

{{% steps %}}

### 저장소 받기

```bash
git clone https://github.com/teamPaprika/ddi-xlsx.git
cd ddi-xlsx
```

### CLI 빌드

```bash
go build -o dist/ddi-xlsx ./cmd/ddi-xlsx
```

### 빈 양식 만들기

```bash
./dist/ddi-xlsx template -o sample-codebook.xlsx
```

### 양식을 DDI로 바꾸기

```bash
./dist/ddi-xlsx from-xlsx sample-codebook.xlsx --xml sample-codebook.xml --json sample-codebook.json
```

{{% /steps %}}

{{< callout type="warning" >}}
`-o`, `--xml`, `--json`으로 지정한 경로에 이미 파일이 있으면 기존 파일을 덮어씁니다.
{{< /callout >}}

## 다음 단계

- 설치 없이 먼저 사용해 보려면 [브라우저에서 실행](playground.md) 페이지를 열어 보세요.
- 이미 DDI 파일이 있다면 [CLI 사용법](cli.md)에서 `to-xlsx` 명령을 확인하세요.
- 빈 양식을 채워 DDI를 만들려면 [빈 양식으로 시작하기](blank-template.md)를 참고하세요.
- 재단 빈 양식은 `kosac-template` 명령으로 만듭니다. 자세한 내용은 [KOSAC CLI](kosac/cli.md)를 참고하세요.
- Windows용 실행 파일 빌드 방법은 [설치](install.md)에서 확인할 수 있습니다.
