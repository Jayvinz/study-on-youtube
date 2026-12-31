# Study on YouTube

[![CI](https://github.com/Jayvinz/study-on-youtube/actions/workflows/ci.yml/badge.svg)](https://github.com/Jayvinz/study-on-youtube/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/Jayvinz/study-on-youtube)](https://github.com/Jayvinz/study-on-youtube/releases)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

**언어 / Languages:** [简体中文](README.zh.md) | [English](README.md) | [日本語](README.ja.md) | 한국어 | [العربية](README.ar.md) | [Русский](README.ru.md) | [ไทย](README.th.md) | [Bahasa Indonesia](README.id.md)

YouTube 동영상을 예습·퀴즈·노트가 가능한 개인 학습 워크벤치로 바꿉니다. 동영상 링크를 붙여 넣으면 서버가 자동으로 다음을 수행합니다.

- yt-dlp로 동영상 메타데이터(제목, 길이, 챕터, 썸네일)와 최적 오디오 트랙 수집(쿠키 + JS 런타임)
- **오디오만** 다운로드(m4a 우선, 동영상 파일은 받지 않음) 후 ffmpeg로 16 kHz 모노 WAV 변환
- 타임스탬프가 포함된 음성 인식(ASR): 기본은 로컬 TinyASR(실패 시 클라우드 SiliconFlow Qwen3-ASR로 자동 폴백), 실험적 ModelScope Studio 호출기 포함
- LLM으로 ASR 오류/동음이의어/문장부호 교정(비활성화 가능), 원어와 **주 언어**가 다르면 LLM으로 주 언어로 번역
- 주 언어로 예습 노트 생성(챕터, 핵심 요점, 용어, 생각해 볼 질문, 텍스트만, 프레임 추출 없음)
- 주 언어로 해설이 포함된 4지선다 퀴즈 6문항 생성

YouTube 자체 자막은 필요 없습니다. 학습 페이지에는 YouTube IFrame Player가 내장되어 있고 자막과 예습 노트는 모두 서버 파이프라인에서 생성됩니다. 노트는 Markdown 실시간 미리보기와 자동 저장을 지원하며 현재 타임스탬프를 삽입할 수 있고 플레이어는 와이드/전체 화면을 지원합니다. 실행 중인 작업은 중지(취소)하거나 삭제할 수 있으며 홈 목록은 페이지네이션(페이지당 20개)과 즐겨찾기(☆/★, SQLite 저장, 기존 DB 자동 마이그레이션)를 지원합니다.

## 주 언어 및 UI (8개 언어)

**주 언어**(번역 대상, 예습 노트, 퀴즈 언어, 기본 UI 언어)는 **기본값이 중국어**이며 설정 페이지 또는 `PRIMARY_LANGUAGE` 환경 변수로 설정할 수 있습니다. UI 문구와 프로젝트 문서도 8개 언어를 지원하고 라이트/다크/시스템 외관 모드를 제공합니다.

| 코드 | 언어 | 방향 |
|---|---|---|
| `zh` (기본) | 中文 | LTR |
| `en` | English | LTR |
| `ja` | 日本語 | LTR |
| `ko` | 한국어 | LTR |
| `ar` | العربية | **RTL** |
| `ru` | Русский | LTR |
| `th` | ไทย | LTR |
| `id` | Bahasa Indonesia | LTR |

- **주 언어(콘텐츠 언어)**: `PRIMARY_LANGUAGE`(기본 `zh`)가 초기 기본값을 제공합니다. 관리자는 `/settings`에서 언제든 변경할 수 있으며 SQLite `settings` 테이블에 저장되어 즉시 적용됩니다(DB가 환경 변수보다 우선. API는 `POST /api/settings/language`, 본문 `{"primaryLanguage":"ja"}`, 빈 문자열이면 환경 변수 기본값으로 복귀). 새 작업은 현재 주 언어로 생성되고 실행 중인 작업은 시작 시점의 주 언어로 고정됩니다. 기존 작업은 그대로 유지되며 [재시도]를 누르면 현재 주 언어로 다시 생성됩니다. `/api/session`과 `/healthz`는 `primaryLanguage`와 지원 언어 목록을 반환합니다.
- **인터페이스 언어**: 기본은 주 언어를 따르며 모든 페이지 오른쪽 위에 언어 선택기(8개 언어, 각 언어의 현지 명칭 표시)가 있습니다. 선택은 브라우저(`localStorage`)에 저장되고 UI 문구에만 적용되며 콘텐츠 주 언어는 바꾸지 않습니다. 아랍어를 선택하면 레이아웃이 오른쪽에서 왼쪽(RTL)으로 전환됩니다.
- **외관 모드**: 모든 페이지 오른쪽 위에서 [시스템 따르기 / 라이트 / 다크]를 전환할 수 있으며 `localStorage`에 저장되어 첫 화면부터 적용됩니다. 시스템 따르기 모드는 OS 색상 변경에 즉시 반응합니다.
- **문서**: 이 README는 8개 언어 버전을 제공합니다(상단 언어 링크 참조). `deploy/youtube.env.example`에 `PRIMARY_LANGUAGE`가 포함되어 있습니다.

## 스크린샷

모든 스크린샷은 실제로 실행 중인 서비스에서 실제 작업과 실제 생성 콘텐츠로 캡처했습니다.

**홈: 링크를 붙여 넣고 바로 학습 시작**

![홈 화면: YouTube 링크를 붙여 넣어 학습을 시작하고 작업 카드에 썸네일, 제목, 채널, 길이, 상태, 즐겨찾기와 우상단 언어/외관 선택기를 표시](docs/screenshots/01-home.jpg)

YouTube 링크를 붙여 넣고 [학습 시작]을 누르면 서버가 인식, 교정, 번역, 콘텐츠 생성을 처리합니다. 카드에는 썸네일, 제목, 채널, 길이, 상태가 표시되며 페이지네이션과 ☆/★ 즐겨찾기를 지원합니다. 우상단에서 언제든 인터페이스 언어와 외관을 전환할 수 있습니다.

**학습 페이지: 동영상, 예습 노트, 노트를 나란히**

![학습 페이지: 왼쪽 YouTube 플레이어, 오른쪽 예습 노트/자막/퀴즈 탭, 아래 Markdown 노트 자동 저장](docs/screenshots/02-study.jpg)

**자막: 타임스탬프가 있는 이중 언어 자막**

![자막: 주 언어/원문/이중 언어 모드가 있는 타임스탬프 자막, 한 줄을 클릭하면 해당 위치로 이동](docs/screenshots/03-subtitles.jpg)

**퀴즈: 이해도 확인**

![퀴즈: 주 언어로 자동 생성된 4지선다 문제와 선택지](docs/screenshots/04-quiz.jpg)

**다국어 UI: 8개 언어 즉시 전환**

![영어 홈 화면: 내비게이션, 버튼, 상태 문구가 영어로 바뀌고 실제 작업 목록은 그대로](docs/screenshots/05-english.jpg)

우상단 선택기에서 인터페이스 언어를 8개 언어(中文 / English / 日本語 / 한국어 / العربية / Русский / ไทย / Bahasa Indonesia, 기본은 주 언어 따름) 중에서 고를 수 있습니다. 선택은 현재 브라우저의 UI 문구에만 적용되며 콘텐츠 주 언어는 바뀌지 않습니다. 아랍어를 선택하면 레이아웃이 오른쪽에서 왼쪽(RTL)으로 전환됩니다.

**외관 모드: 라이트 / 다크 / 시스템 따르기**

![아랍어 다크 모드 홈: 오른쪽에서 왼쪽 레이아웃과 어두운 색상](docs/screenshots/06-arabic-dark.jpg)

우상단에서 [시스템 따르기 / 라이트 / 다크]를 전환할 수 있으며 첫 화면부터 적용됩니다. 시스템 따르기 모드는 OS 색상 변경에 즉시 반응합니다. 그림은 아랍어 + 다크 모드(RTL 레이아웃)입니다.

**설정: 전역 주 언어 구성**

![설정 페이지: 주 언어 드롭다운에 8개 언어와 현재 적용 언어 표시](docs/screenshots/07-settings.jpg)

관리자는 [설정] 페이지에서 주 언어(새 작업의 번역, 예습 노트, 퀴즈 언어 및 기본 UI 언어)를 변경할 수 있습니다. 저장하면 SQLite에 기록되어 즉시 적용되며 기존 작업 내용은 그대로 유지됩니다.
## 자막 파이프라인 (ASR)

```
yt-dlp 메타데이터/챕터/썸네일 (쿠키 + JS 런타임으로 n-challenge 해결)
  → yt-dlp 오디오만 다운로드: audio-src.m4a (동영상 없음)
  → ffmpeg로 16 kHz 모노 WAV 변환
  → ASR (기본 로컬 TinyASR 우선, 실패 시 클라우드 SiliconFlow Qwen3-ASR 폴백; modelscope-studio 실험적)
  → LLM 교정 (ASR_LLM_FIX=1; 검증 실패 배치는 원본 ASR 텍스트 유지)
  → LLM 번역 → PRIMARY_LANGUAGE (원어가 이미 같으면 생략)
  → 예습 노트(텍스트) → 퀴즈
```

yt-dlp는 YouTube 봇 검사와 n-challenge를 통과하기 위해 쿠키(Netscape `cookies.txt`, `$DATA_DIR/cookies.txt` 또는 `YTDLP_COOKIES`), JS 런타임(`bun`/`deno`/node ≥23.5 또는 `YTDLP_JS_RUNTIME`), `yt-dlp-ejs`가 필요합니다. 쿠키는 웹 UI `/cookies`에서도 업데이트할 수 있습니다(내보낸 파일 드래그 앤 드롭, 검증 후 원자적으로 mode 600 저장, 재시작 없이 적용, 쿠키 값은 표시하지 않음).

ASR 공급자(`ASR_PROVIDER`):

- `local`(기본): [TinyASR](https://github.com/dkaraush/tinyasr) 기반 오프라인 CPU 인식. Rust 헬퍼 `tinyasr-cli`(`tools/tinyasr-cli`, 소스는 `third_party/tinyasr`에 내장)와 언어 팩(약 30–38MB, 75개 언어) 사용. 실패 시 클라우드 SiliconFlow(`ASR_CLOUD_FALLBACK=1`, 기본 켜짐, 기본 모델 `Qwen/Qwen3-ASR-1.7B`)로 자동 폴백.
- `siliconflow`: 오디오를 `ASR_CHUNK_SEC`(기본 120초) 단위로 분할해 클라우드 인식. 기본 모델 `Qwen/Qwen3-ASR-1.7B`(다국어; `XingChenAGI/Xing-Audio4.0-ASR-Preview`는 영어 전용). 실패 시 `ASR_LOCAL_FALLBACK=1`이면 로컬 TinyASR로 폴백.
- `modelscope-studio`(실험적): ModelScope Studio GLM-ASR-Nano-2512 gradio API 호출, `MODELSCOPE_API_TOKEN` 필요(`lib/asr_modelscope.py`).

학습 페이지 자막 모드: **주 언어 / 원문 / 이중 언어**(기본 이중 언어). 자막 데이터는 `{ start, end, text, orig }` 형태이며 `orig`는 번역이 발생한 경우에만 저장되므로 그렇지 않으면 [원문] 버튼이 비활성화됩니다.

## 실행

서버는 Go로 구현되었습니다(`main.go` + `internal/`). 직접 의존성은 2개뿐(`modernc.org/sqlite` 순수 Go SQLite, `golang.org/x/crypto/scrypt`)이며 CGO나 Node 런타임이 필요 없습니다. 프런트엔드 `public/`은 빌드 단계 없는 네이티브 ES Module을 사용합니다. Linux / macOS / Windows 사전 빌드 바이너리는 [Releases](https://github.com/Jayvinz/study-on-youtube/releases)에 있습니다(`checksums.txt` 포함).

```bash
go build -o ytstudy .              # Windows는 ytstudy.exe 생성; 릴리스 빌드는 -ldflags "-X main.version=v0.12.0"
./ytstudy                          # 기본 http://127.0.0.1:8787
./ytstudy version                  # 버전 출력
./ytstudy reset-auth               # 저장된 관리자 자격 증명 삭제(다음 시작 시 초기 자격 증명 복원)
./ytstudy hash-password 'secret'   # ADMIN_PASSWORD_HASH 생성(환경 변수로 초기 비밀번호 지정 시 선택)
./ytstudy retry-task <taskId>      # CLI에서 작업 재시도(운영용)
go test ./...                      # 테스트 실행
```

요구 사항: Go ≥ 1.25, 런타임 도구 `ffmpeg`, `yt-dlp`(+ `pip install yt-dlp-ejs`), `bun` 또는 `deno`. 로컬 ASR에는 `tinyasr-cli`(Rust ≥ 1.85로 `tools/tinyasr-cli`에서 `cargo build --release --locked`, 또는 Releases의 Linux 바이너리)가 필요합니다.

첫 시작 후 기본 사용자 이름 `admin` / 기본 비밀번호 `123abc`로 로그인합니다. 첫 로그인 시 새 사용자 이름과 비밀번호를 한 번만 설정해야 하며 완료되면 기본 비밀번호는 즉시 무효화됩니다(자격 증명은 scrypt 해시로 SQLite `settings` 테이블에 저장).

## 주요 설정(환경 변수)

| 변수 | 기본값 | 설명 |
|---|---|---|
| `HOST` / `PORT` | `127.0.0.1` / `8787` | 수신 주소와 포트(로그인 보호 기본 활성화) |
| `DATA_DIR` | `./data` | SQLite DB, 미디어, 쿠키, 모델 디렉터리 |
| `PRIMARY_LANGUAGE` | `zh` | 주 언어: 번역 대상, 예습 노트/퀴즈 언어, 기본 UI 언어. `zh` / `en` / `ja` / `ko` / `ar` / `ru` / `th` / `id` 중 선택, 잘못된 값은 `zh`로 폴백. 설정 페이지 값이 우선 |
| `PROXY` / `HTTPS_PROXY` | `http://127.0.0.1:7890` | yt-dlp에 전달하는 프록시, 쉼표로 구분한 후보와 장애 조치, `PROXY=`는 직접 연결 강제 |
| `YTDLP` / `FFMPEG` | `yt-dlp` / `ffmpeg` | 실행 파일 경로 |
| `YTDLP_COOKIES` | `$DATA_DIR/cookies.txt` | Netscape 쿠키 파일(존재할 때만 전달) |
| `YTDLP_JS_RUNTIME` | 자동 감지 `bun` → `deno` → `node`(≥23.5) | yt-dlp용 JS 런타임 |
| `LLM_BASE_URL` / `LLM_API_KEY` / `LLM_MODEL` | 폴백 `~/.omp/agent/models.yml` | 교정, 번역, 예습 노트, 퀴즈용 OpenAI 호환 Chat Completions 엔드포인트 |
| `ASR_PROVIDER` | `local` | `local` / `siliconflow` / `modelscope-studio` |
| `ASR_CLOUD_FALLBACK` | `1` | `ASR_PROVIDER=local`에서 로컬 실패 시 클라우드 SiliconFlow(Qwen3-ASR) 폴백 |
| `ASR_LOCAL_FALLBACK` | `1` | `ASR_PROVIDER=siliconflow`에서 클라우드 ASR 실패 시 로컬 TinyASR 폴백 |
| `SILICONFLOW_API_KEY` | — | 클라우드 ASR(로컬 실패 시 폴백 / `ASR_PROVIDER=siliconflow`)에 필요, 서버 환경 파일에만 보관 |
| `SILICONFLOW_ASR_MODEL` | `Qwen/Qwen3-ASR-1.7B` | 클라우드 ASR 모델(`XingChenAGI/Xing-Audio4.0-ASR-Preview`는 영어 전용) |
| `ASR_BIN` / `ASR_MODEL` / `ASR_MODEL_DIR` | `bin/tinyasr-cli`(있을 때) / `zh,en-ru-uk` / `$DATA_DIR/models` | 로컬 TinyASR 설정 |
| `ASR_LLM_FIX` / `ASR_LLM_BATCH` / `LLM_CONCURRENCY` | `1` / `20` / `2` | LLM 교정 및 동시성 |
| `ADMIN_PASSWORD_HASH` / `ADMIN_PASSWORD` | 비어 있음 | 설정 전 선택적 초기 관리자 비밀번호(DB에 자격 증명이 없을 때만 사용) |
| `COOKIE_SECURE` / `TRUST_PROXY` / `ALLOW_INSECURE_NO_AUTH` | `0` | HTTPS 쿠키 플래그 / 리버스 프록시 헤더 신뢰 / 로그인 비활성화(로컬 디버깅 전용) |

전체 변수 목록(분할, 타임아웃, ModelScope 옵션 포함)은 [중국어 README](README.zh.md#配置环境变量)에 있습니다.

## 보안

- 로그인 보호가 기본 활성화되어 있으며 초기 `admin` / `123abc`는 첫 로그인 시 한 번만 설정으로 변경해야 합니다. 세션은 메모리 기반 `yt_session` 쿠키(`HttpOnly; SameSite=Lax`)이며 IP당 5회 실패 시 15분 잠금.
- 보안 헤더: CSP, `X-Frame-Options: DENY`, `nosniff`, `Referrer-Policy`, `Permissions-Policy`, HTTPS 뒤에서는 HSTS.
- 정적 파일은 고정 화이트리스트로만 제공, `/media/*`는 미디어 디렉터리 내 이미지 확장자만 제공, JSON API는 인증 필요.
- Markdown 노트는 이스케이프 후 제한된 태그 집합만 렌더링(원시 HTML 불가, 링크는 `http(s)` / `mailto`만).
- `cookies.txt`, `.env`, API 키, DB 파일을 커밋하지 마세요. 공개 배포 시 HTTPS 리버스 프록시 뒤에 두고 `TRUST_PROXY=1`, `COOKIE_SECURE=1`을 설정하세요.
- 취약점은 [SECURITY.md](SECURITY.md)의 절차에 따라 비공개로 신고하세요.

## Linux systemd 배포(요약)

1. `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o ytstudy .` (또는 릴리스 바이너리 다운로드).
2. `/opt/youtube`에 설치(데이터는 `/var/lib/ytstudy`), `ffmpeg`, `yt-dlp` + `yt-dlp-ejs`, `bun`(또는 `deno`) 설치 후 로컬 ASR용 `tinyasr-cli`를 `/opt/youtube/bin/tinyasr-cli`에 배치(Releases의 Linux 바이너리 사용 가능).
3. `deploy/youtube.env.example`을 `/etc/ytstudy/youtube.env`로 복사(chmod 600), `LLM_*`, `SILICONFLOW_API_KEY`, 프록시, 선택적 `PRIMARY_LANGUAGE` 입력.
4. 내보낸 `cookies.txt`를 `/var/lib/ytstudy/cookies.txt`에 배치(chmod 600, 소유자 `youtube`).
5. `deploy/youtube.service`를 `/etc/systemd/system/youtube.service`로 설치, `systemctl daemon-reload && systemctl enable --now youtube.service`.
6. 상태 확인: `curl -fsS http://127.0.0.1:8787/healthz` (정상이면 200, 아니면 503, `primaryLanguage`, `auth`, `queue`, 실행 파일 확인 포함).

자세한 단계별 명령, Nginx 리버스 프록시 예시, 모델 다운로드 및 문제 해결은 [중국어 README](README.zh.md)를 참고하세요.

## 개발 및 테스트

```bash
gofmt -l .                                  # 아무것도 출력하지 않아야 함
go vet ./...
go test -count=1 ./...                      # 백엔드 단위/통합 테스트
CGO_ENABLED=0 go build -o ytstudy .         # 순수 Go 빌드(크로스 컴파일 가능)
for f in public/*.js; do node --check "$f"; done
python3 -m py_compile lib/asr.py lib/asr_modelscope.py
```

CI(`.github/workflows/ci.yml`)는 push/PR 시 gofmt, go vet, `go test -race`, 순수 Go 빌드, 스크립트 문법 검사를 실행합니다. `v*` 태그를 푸시하면 `.github/workflows/release.yml`이 Linux / macOS / Windows 바이너리를 빌드하고 GitHub Release를 생성합니다. 기여 방법은 [CONTRIBUTING.md](CONTRIBUTING.md)를 참고하세요.

## 라이선스

MIT — [LICENSE](LICENSE) 참고. YouTube 콘텐츠를 다운로드하여 사용할 때는 현지 법률, YouTube 서비스 약관을 준수하고 창작자의 권리를 존중하세요.
