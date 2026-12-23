# 컨테이너 이미지 빌드 및 `walla-helm` 연동 스펙

`cmd/ddi-xlsx-server`는 Hugo 문서 사이트(`site/public`)와 Ncloud Storage 패키지 제출 API를 함께 제공하는 단일 Go 바이너리입니다. 공개 GitHub Pages 빌드에는 제출 페이지가 포함되지 않으며, 이 가이드대로 컨테이너를 빌드·배포한 내부 환경에서만 활성화됩니다.

실제 Kubernetes Deployment·Service·Secret 관리는 `walla-helm`에서 수행하며, 이 문서는 이미지 빌드 방법과 `walla-helm`에 서비스를 추가할 때 필요한 런타임 스펙을 정리합니다.

---

## 1. 컨테이너 이미지 빌드

재단 NKS 노드는 `linux/amd64`이므로 Apple Silicon Mac 등에서 빌드할 때는 `--platform linux/amd64`를 지정하세요.

```bash
docker build \
  --platform linux/amd64 \
  --build-arg BASE_PATH=/ddi-xlsx \
  -t <REGISTRY>/ddi-xlsx-server:<TAG> \
  .
```

이미지에는 아래 구성요소가 모두 포함됩니다.
- `/usr/local/bin/ddi-xlsx-server` (Go 서버 바이너리, `CGO_ENABLED=0`)
- `/srv/site` (서버 모드 Hugo 정적 빌드 + 브라우저 플레이그라운드 WASM)
- `xmllint` (`libxml2-utils`, DDI 2.5 공식 XSD 검증용)

---

## 2. `walla-helm` 추가 시 런타임 스펙

| 항목 | 권장 설정 | 비고 |
|---|---|---|
| 컨테이너 포트 | `8080` (`LISTEN_ADDR=:8080`) | HTTP |
| Liveness / Readiness Probe | `GET /healthz` → `200 {"ok":true}` | 인증 불필요 |
| Service | `ClusterIP` (`8080` → `8080`) | 예: `http://ddi-xlsx-server:8080` |
| 레플리카 수 | **`replicas: 1` (`strategy.type: Recreate`)** | 5 MiB 청크 스테이징을 Pod 로컬 `emptyDir`에 저장하므로 1대 고정 |
| 볼륨 마운트 | `emptyDir` (`sizeLimit: 5Gi`) → `/tmp/ddi-xlsx-work` | DB·PVC 불필요, `TRANSFER_TTL` 경과 세션 자동 삭제 |
| 실행 계정 | non-root (`uid: 10001`, `gid: 10001`) | Dockerfile에 `app` 사용자 생성됨 |
| 리소스 권장 | requests `250m` / `512Mi`, limits `2` / `2Gi` | 대용량 CSV/Excel → Parquet 스트리밍 변환 대비 |
| 감사 로그 | 컨테이너 `stdout` (구조화 JSON) | 전송 성공·실패, 사용자, `studyId`, `transferId`, 강제 전송 여부 기록 |

---

## 3. 환경변수 목록 (ConfigMap / Secret)

### ConfigMap (환경별 분리)

| 변수 | 개발망(dev) 예시 | 운영망(prd) 예시 | 설명 |
|---|---|---|---|
| `BASE_PATH` | `/ddi-xlsx` | `/ddi-xlsx` | 대시보드 도메인 하위 라우트 prefix(이미지 `BASE_PATH`와 일치) |
| `TARGET_ENV` | `dev` | `prd` | 환경 코드 |
| `TARGET_ENV_LABEL` | `개발 환경` | `운영 환경` | 화면 상단 대상 환경 배지 문구 |
| `S3_ENDPOINT` | `https://example-dev-bucket.s3.example.internal` | `https://example-prd-bucket.s3.example.internal` | Ncloud Storage 사설 엔드포인트 |
| `S3_BUCKET` | `example-dev-bucket` | `example-prd-bucket` | 대상 버킷명 (클러스터별 1:1 고정) |
| `S3_PREFIX` | `walla/inbound` | `walla/inbound` | 업로드 기본 경로 prefix |
| `S3_REGION` | `kr-standard` | `kr-standard` | SigV4 서명 리전 |
| `S3_PATH_STYLE` | `false` | `false` | virtual-hosted 엔드포인트 사용 시 `false` |
| `ALLOW_FORCE_UPLOAD` | `true` | `false` | 반려 오류가 있어도 사유 입력 후 강제 전송 허용 여부 |
| `REQUIRE_AUTH_USER` | `true` | `true` | 업로드 API 호출 시 사용자 헤더 필수 여부 |
| `LOGIN_URL` | `/sign-in` | `/sign-in` | 미로그인 배너의 로그인 링크 (대시보드 실제 로그인 경로) |
| `TRANSFER_TTL` | `2h` | `2h` | 임시 작업 디렉터리 자동 정리 주기 |

### Secret

| 변수 | 설명 |
|---|---|
| `S3_ACCESS_KEY` | Ncloud Storage 업로드 전용 Access Key |
| `S3_SECRET_KEY` | Ncloud Storage 업로드 전용 Secret Key |
| `INTERNAL_PROXY_SECRET` | 대시보드 `proxy.ts`와 공유하는 랜덤 비밀값(`X-Internal-Proxy-Secret` 검증용) |

---

## 4. 대시보드 `proxy.ts` 연동 규약

대시보드 앱(`walla-next`)의 `apps/dashboard/proxy.ts`에서 `/ddi-xlsx` 및 `/ddi-xlsx/**` 경로를 내부 Service(`DDI_XLSX_INTERNAL_URL`, 예: `http://ddi-xlsx-server:8080`)로 rewrite합니다. 참고 구현은 [proxy.example.ts](proxy.example.ts)를 확인하세요.

- **대시보드 Pod 추가 환경변수**:
  - `DDI_XLSX_INTERNAL_URL`: 예) `http://ddi-xlsx-server:8080`
  - `DDI_XLSX_PROXY_SECRET`: `ddi-xlsx-server`의 `INTERNAL_PROXY_SECRET`과 동일한 값
- **공개 경로** (`/ddi-xlsx/**`, API 제외): 로그인 없이 그대로 통과(문서·로컬 WASM 플레이그라운드).
- **설정 조회** (`/ddi-xlsx/api/config`): 로그인 세션을 확인해 로그인 상태면 사용자 헤더를 붙이고, 미로그인이어도 요청을 통과시켜 화면에 로그인 안내 배너가 뜨게 함.
- **업로드 API** (`/ddi-xlsx/api/transfers/**`): 대시보드 세션 필수 검증 후 미로그인 시 `401` 반환. 로그인 시 아래 헤더를 주입(클라이언트가 임의로 보낸 동일 헤더는 반드시 제거 후 덮어씀):
  - `X-Internal-Proxy-Secret`: `INTERNAL_PROXY_SECRET`과 동일한 값
  - `X-Walla-User-Email` / `X-Walla-User-Id`: 대시보드 로그인 사용자 식별자
- 프런트엔드가 파일을 5 MiB 청크로 나누어 업로드하므로 대시보드 `next.config.ts`의 `proxyClientMaxBodySize: '32mb'` 제한을 넘지 않습니다.
