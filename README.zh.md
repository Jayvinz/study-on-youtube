# Study on YouTube

[![CI](https://github.com/Jayvinz/study-on-youtube/actions/workflows/ci.yml/badge.svg)](https://github.com/Jayvinz/study-on-youtube/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/Jayvinz/study-on-youtube)](https://github.com/Jayvinz/study-on-youtube/releases)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

**语言 / Languages:** 简体中文 | [English](README.md) | [日本語](README.ja.md) | [한국어](README.ko.md) | [العربية](README.ar.md) | [Русский](README.ru.md) | [ไทย](README.th.md) | [Bahasa Indonesia](README.id.md)

把 YouTube 视频变成可预习、可测验、可记笔记的个人精学工作台：输入视频链接后自动在服务端完成

- 通过 yt-dlp（cookies + JS 运行时）获取视频信息（标题、时长、章节、封面）与最佳音轨
- 只下载最佳音轨（m4a 优先），**完全不下载视频文件**；ffmpeg 转成 16k 单声道音频
- 语音识别（ASR）生成带时间戳的分段：默认 SiliconFlow 云端分片识别（失败自动回退本地 TinyASR 兜底，离线 CPU INT4 语言包，默认 `zh,en-ru-uk`），保留实验性的 ModelScope 创空间调用器
- LLM 修正识别错误/同音字/标点（可关闭），内容不是主语言时再由 LLM 翻译为主语言（默认中文）
- 用主语言生成预习文稿（含章节、要点、术语、思考题，纯文字，不配图）
- 用主语言生成 6 道单选测验题及解析

不依赖 YouTube 自带字幕；预习文稿不配图，因此管线不需要下载视频文件。学习页内嵌 YouTube IFrame Player 播放器做播放/跳转，字幕与文稿全部来自服务端管线；笔记支持 Markdown 实时预览并自动保存，可插入当前时间戳；支持宽屏/全屏切换；运行中的任务可随时停止（取消）或删除。首页任务列表支持分页（默认每页 20 条，`page`/`limit` 参数）与收藏（每张卡片 ☆/★，学习页标题处也可切换），顶部「★ 收藏的精读」（`/?fav=1`）可单独分页查看收藏任务；收藏状态保存在 SQLite（旧库自动迁移加列，不丢已有数据）。

## 主语言与国际化（8 种语言）

主语言（翻译目标、预习文稿、测验题、页面默认界面语言）**默认中文**，可在「设置」页或 `PRIMARY_LANGUAGE` 环境变量中配置；界面文案与项目文档也提供 8 种语言，并支持白天/黑夜/系统外观切换。

| 代码 | 语言 | 文字方向 |
|---|---|---|
| `zh`（默认） | 中文 | LTR |
| `en` | English | LTR |
| `ja` | 日本語 | LTR |
| `ko` | 한국어 | LTR |
| `ar` | العربية | **RTL** |
| `ru` | Русский | LTR |
| `th` | ไทย | LTR |
| `id` | Bahasa Indonesia | LTR |

- **主语言（内容语言）**：`PRIMARY_LANGUAGE`（默认 `zh`）提供初始默认值；管理员也可以登录后在「设置」页（`/settings`）随时修改，保存到 SQLite `settings` 表并**立即生效**（数据库优先于环境变量；接口 `POST /api/settings/language`，请求体 `{"primaryLanguage":"ja"}`，传空字符串恢复环境变量默认值）。新任务按当前主语言翻译、生成预习文稿与测验题；已在运行的任务在开始时固定主语言；历史任务内容不变，点「重试」会按当前主语言重新生成。`/api/session` 与 `/healthz` 会返回当前 `primaryLanguage` 及受支持语言列表。
- **界面语言**：页面默认语言跟随主语言；任意页面右上角提供语言下拉开关（8 种语言，按各语言本地名称显示），选择结果保存于当前浏览器（`localStorage`），仅覆盖界面文案，不改变内容主语言；清除该覆盖后重新跟随主语言。切换为阿拉伯语时页面自动变为从右到左（RTL）布局。
- **外观模式**：任意页面右上角提供「跟随系统 / 白天 / 黑夜」切换，保存于 `localStorage`，首屏加载即生效避免闪烁；跟随系统时响应系统配色变化。
- **项目文档**：README 提供上述 8 种语言版本（见文首语言导航）；主语言配置项与部署模板 `deploy/youtube.env.example` 已包含 `PRIMARY_LANGUAGE`。

## 功能截图

以下截图均来自实际运行的服务，展示真实任务与真实生成内容。

**首页：贴入链接，一键开始精学**

![首页：贴入 YouTube 链接开始精学，任务列表展示封面、标题、频道、时长与状态，支持收藏，右上角可切换界面语言与外观](docs/screenshots/01-home.jpg)

贴入 YouTube 链接点「开始精学」，服务端自动完成识别、修正、翻译与内容生成；列表卡片展示封面、标题、频道、时长与任务状态，支持分页与 ☆/★ 收藏；右上角可随时切换界面语言与外观模式。

**学习页：视频、预习文稿、笔记同屏**

![学习页：左侧 YouTube 播放器，右侧预习文稿与字幕/测验标签页，底部 Markdown 笔记自动保存](docs/screenshots/02-study.jpg)

左侧内嵌播放器，右侧「预习文稿 / 字幕 / 测验」三个 Tab 随时切换；底部「我的笔记」支持 Markdown、插入当前视频时间戳、预览与自动保存。

**字幕：带时间戳的双语字幕**

![字幕：双语带时间戳分段，支持主语言/原文/双语三档切换，点击任意一句跳转到对应位置](docs/screenshots/03-subtitles.jpg)

不依赖 YouTube 自带字幕：ASR 识别 + LLM 修正 + 翻译生成带时间戳的分段字幕，支持**主语言 / 原文 / 双语**三档切换，点击任意一句即可跳转到视频对应位置。

**测验：学完即测，检验理解**

![测验：基于视频内容自动生成的主语言单选题及选项](docs/screenshots/04-quiz.jpg)

基于视频内容自动生成 6 道主语言单选题（附解析），边看边测，检验是否真正读懂。

**多语言界面：一键切换 8 种语言**

![英文界面首页：导航、按钮与状态文案全部切换为英文，真实任务列表保持不变](docs/screenshots/05-english.jpg)

页面右上角提供界面语言开关（中文 / English / 日本語 / 한국어 / العربية / Русский / ไทย / Bahasa Indonesia，默认跟随主语言），切换只影响当前浏览器界面文案，不改变内容主语言；切换到阿拉伯语时页面自动变为从右到左（RTL）布局。

**外观模式：白天 / 黑夜 / 跟随系统**

![阿拉伯语深色模式首页：从右到左布局与深色配色](docs/screenshots/06-arabic-dark.jpg)

右上角可切换「跟随系统 / 白天 / 黑夜」，首屏加载即生效，跟随系统时实时响应系统配色变化；图示为阿拉伯语 + 深色模式（RTL 布局）。

**设置：配置全局主语言**

![设置页：主语言下拉框列出 8 种语言及当前生效语言](docs/screenshots/07-settings.jpg)

管理员可在「设置」页修改主语言（用于新任务的翻译、预习文稿与测验题，也是页面默认界面语言）；保存后写入 SQLite 并立即生效，历史任务内容不追溯修改。
## 字幕管线（ASR）

```
yt-dlp 元数据/章节/封面（cookies 登录态 + JS 运行时解 n-challenge）
  → yt-dlp 只下载最佳音轨 audio-src.m4a（不下载视频）
  → ffmpeg 转成 16kHz mono WAV
  → ASR（默认本地 TinyASR 优先，失败回退 SiliconFlow 云端 Qwen3-ASR / modelscope-studio 实验）得到带时间戳分段
  → LLM 修正（ASR_LLM_FIX=1，批次校验失败/异常时保留识别原文）
  → 非中文内容 LLM 翻译为简体中文（中文内容跳过翻译）
  → 中文预习文稿（纯文字） → 测验
```

### 音频源说明（yt-dlp + cookies + JS 运行时）

yt-dlp 解析与下载 YouTube 需要同时满足三件事，缺一不可：

1. **cookies（登录态）**：绕过 YouTube 的 `Sign in to confirm you're not a bot` 校验。把浏览器导出的 Netscape 格式 `cookies.txt` 放到 `$DATA_DIR/cookies.txt`（默认 `./data/cookies.txt`），或设置 `YTDLP_COOKIES=/path/to/cookies.txt`。文件不存在时不会传 `--cookies`，此时很容易触发 bot-check。
2. **JS 运行时**：yt-dlp 求解 YouTube 的 n-challenge 需要 JS 运行时，推荐 `bun` 或 `deno`（node 需 ≥23.5，node 22 的权限模型会拦截求解脚本）。启动日志会打印检测结果，也可用 `YTDLP_JS_RUNTIME` 显式指定（如 `bun` 或 `node:C:/path/node.exe`）。
3. **yt-dlp-ejs 求解脚本**：pip 安装的 yt-dlp 需额外装 `pip install yt-dlp-ejs`，否则日志提示 `JS Challenge Providers: ... unavailable` / `n challenge solving failed`。

cookies 从哪里来：安装浏览器扩展（如 **Get cookies.txt LOCALLY**），在已登录 YouTube 的标签页导出 Netscape 格式 `cookies.txt`，复制到 `$DATA_DIR/cookies.txt` 即可（已在 `.gitignore`）。cookies 会过期，失效后重新导出再重试即可，不用重启服务。不再需要 `SNAPANY_API_KEY` / iiilab / 代理中转下载。

### Cookie 管理页（`/cookies`）

不想登录服务器改文件时，管理员可以在网页上直接更新 cookies：

- 顶栏「Cookie 管理」进入 `/cookies`（登录保护默认开启，未登录会跳 `/login?next=/cookies`）。
- 页面展示当前 cookies 状态：是否已上传、更新时间、文件大小、YouTube cookie 条数、是否含登录态；不展示任何 cookie 值。
- **拖拽更新**：把导出的 `cookies.txt` 拖到虚线框（或点击选择文件）→ 前端预检（Netscape 格式、youtube.com 条数、是否含 `SID`/`LOGIN_INFO` 等登录态）→ 点「上传并更新」→ 后端二次校验后原子写入 `$DATA_DIR/cookies.txt`（权限 600，先写临时文件再 rename），立即生效，无需重启服务。
- 页面内附完整更新指引：安装扩展 → 登录 YouTube → 导出 Netscape 格式 → 拖入上传 → 回任务页重试。
- 接口：`GET /api/cookies`（状态）、`POST /api/cookies`（`{ "content": "<cookies.txt 文本>" }`，校验失败返回 400 及原因）。两者都在登录保护范围内，未登录返回 401。

任务因 cookies 过期失败时，学习页的错误提示会写明「请联系管理员在『Cookie 管理』页面更新 cookies」，并提供「前往 Cookie 管理 →」链接与「重试」按钮。

`transcript_source` 会记录实际路径：`asr`、`asr+llm`、`asr+translated`、`asr+llm+translated`。任务取消会贯穿全管线：终止对应 Python/ffmpeg 子进程、进行中的 ASR HTTP 请求与 LLM 请求。

### 字幕语言切换（主语言 / 原文 / 双语）

- 学习页「字幕」Tab 右上角有三档切换：**主语言**（当前配置语言的原生名称，如 中文 / English / 日本語）、**原文**、**双语**（默认「双语」）；播放器字幕浮层同步按当前档位显示（双语模式主语言译文在上、原文在下）。
- 原声语言与主语言不同的视频在翻译阶段会同时保存每段的 `orig`（LLM 修正后的原文）与 `text`（主语言译文）：字幕数据形如 `{ start, end, text, orig }`。原声与主语言相同的视频没有 `orig`，旧任务（此功能之前生成）也没有 `orig`：此时「原文」按钮置灰禁用，双语模式只显示主语言文本，不影响阅读。旧任务在学习页点「重试」重新生成即可带上原文（复用已下载音轨，无需重新下载）。

ASR provider（`ASR_PROVIDER`，默认 `local`：本地 TinyASR 优先，失败自动回退云端 SiliconFlow 兜底；优先方案可在设置页 `/settings` 随时切换，保存到 SQLite 并对新任务生效）：

| Provider | 说明 | 需要的配置 |
|---|---|---|
| `siliconflow`（云端分片 / 兜底） | 把 `audio.wav` 按 `ASR_CHUNK_SEC`（默认 120s）分片：先用 ffmpeg `silencedetect` 在分界点附近找静音切点（失败则退回固定时长分片），切成 16k mono 32kbps mp3 后并发上传 `POST {SILICONFLOW_BASE_URL}/audio/transcriptions`，模型默认 `Qwen/Qwen3-ASR-1.7B`（支持中英等多语言；`XingChenAGI/Xing-Audio4.0-ASR-Preview` 仅支持英文）。该模型只有整块粗粒度时间戳（一片通常返回 1 个 segment/整段 text）：管线把每片文本按句切分，在片内按字符占比估算时间戳并加上分片偏移。429/5xx/网络错误指数退避重试（默认 3 次），支持任务取消。实测（Qwen3-ASR-1.7B）：120s 分片约 2.4s、600s 约 8.3s（约 44–61× 实时，按音频秒计费 `usage.type=duration`）；服务端是单队列，4 路并发会排队（总耗时与串行相同）。**失败自动回退**：若云端请求失败（余额不足 402/401、超时、5xx、未配 key 等）且 `ASR_LOCAL_FALLBACK` 开启（默认），自动改用本地 TinyASR 重跑识别，日志打印 `[asr] 云端分片识别失败，自动回退本地 TinyASR 兜底`；两边都失败时任务报错并同时列出云端与本地失败原因 | `SILICONFLOW_API_KEY`（只写远程 env，chmod 600，勿提交仓库）；可选 `SILICONFLOW_BASE_URL`（默认 `https://api.siliconflow.cn/v1`）、`SILICONFLOW_ASR_MODEL`、`ASR_CHUNK_SEC`、`ASR_CONCURRENCY`、`ASR_MAX_ATTEMPTS`、`ASR_API_TIMEOUT_MS`；本地兜底还需下方 `local` 的 `tinyasr-cli` 与模型配置 |
| `local`（默认，本地优先） | 本机 CPU 离线识别，基于 [TinyASR](https://github.com/dkaraush/tinyasr)：仓库自带 Rust 命令行 `tools/tinyasr-cli`（源码内置于 `third_party/tinyasr`，零第三方依赖），读 `audio.wav` 输出与旧方案相同的 JSON 分段。语言包约 30–38MB/个（38 个包覆盖 75 种语言），内置 Silero VAD，`ASR_LANG` 留空时用 `tinylid` 自动识别语种；词级时间戳按句末标点/停顿归并为句级分段。本地识别失败（缺少程序/模型等）时自动回退云端 SiliconFlow 兜底（`ASR_CLOUD_FALLBACK=1`，默认开启）。模型首次使用时自动下载解压到 `ASR_MODEL_DIR`（默认包 `zh,en-ru-uk`；可按需加入 `ja`、`ko`、`ar`、`th-lo`、`id-ms`、`fr-de` 等） | `ASR_BIN`（默认 `<安装目录>/bin/tinyasr-cli` 或 PATH 中的 `tinyasr-cli`）、`ASR_MODEL`（默认 `zh,en-ru-uk`，逗号分隔语言包名）、`ASR_MODEL_DIR`、`ASR_MODEL_BASE_URL`、可选 `ASR_LANG`、`ASR_THREADS` |
| `modelscope-studio`（预留/实验） | 调用 ModelScope 创空间 GLM-ASR-Nano-2512 的 `gradio_api`（上传音频 → ASR 文本 → SRT 生成接口拿时间戳）。需要创空间访问令牌；实现见 `lib/asr_modelscope.py`，API 名称自动发现，可用 `MODELSCOPE_ASR_API` / `MODELSCOPE_SRT_API` 覆盖 | `MODELSCOPE_API_TOKEN=ms-...`，可选 `MODELSCOPE_STUDIO_URL`、`MODELSCOPE_ASR_API`、`MODELSCOPE_SRT_API` |

> 默认本地 TinyASR 优先，失败时自动回退 SiliconFlow 云端兜底（`ASR_CLOUD_FALLBACK=1`，默认开启；设为 `0` 可关闭云端兜底，本地失败直接报错）。云端默认模型为 `Qwen/Qwen3-ASR-1.7B`（支持中英等多语言；实测 120s 约 2.4s、600s 约 8.3s，单价 ¥0.00022/秒）；原 `Xing-Audio4.0-ASR-Preview` 仅支持英文（中文返回 422）但更便宜（¥0.000168/秒），如需使用可设 `SILICONFLOW_ASR_MODEL=XingChenAGI/Xing-Audio4.0-ASR-Preview`。云端模型与本地 `ASR_MODEL` 分开配置，切换 provider 只需改 `ASR_PROVIDER` 并重启。`modelscope-studio` 调用器按 gradio_api 协议实现，但未在无 token 环境中实测创空间接口细节；若 API 名称/参数与创空间更新不一致，可按报错用环境变量覆盖。

## 运行

服务端使用 Go 实现（`main.go` + `internal/`）：仅两个直接 Go 依赖（`modernc.org/sqlite` 纯 Go SQLite 驱动、`golang.org/x/crypto/scrypt`），无 CGO、不依赖 Node 运行时；前端 `public/` 为无构建步骤的原生 ES Module，HTTP 接口与 SQLite 表结构兼容旧版数据，本地 ASR 通过 Rust 命令行 `tinyasr-cli`（TinyASR，`tools/tinyasr-cli`）子进程完成。

也可以直接从 [Releases](https://github.com/Jayvinz/study-on-youtube/releases) 下载对应平台的预编译二进制（Linux / macOS / Windows，附 `checksums.txt`）。

```bash
go build -o ytstudy .              # Windows 生成 ytstudy.exe；发布构建可加 -ldflags "-X main.version=v0.12.0"
./ytstudy                          # 默认 http://127.0.0.1:8787
./ytstudy version                  # 打印版本号
./ytstudy reset-auth               # 清除已保存的管理员账号密码（下次启动恢复初始凭据）
./ytstudy hash-password '你的密码'  # 生成 ADMIN_PASSWORD_HASH（可选，用于 env 指定初始密码）
./ytstudy retry-task <taskId>      # 命令行重试任务（运维用）
go test ./...                      # 运行测试
```

首次启动后登录：默认账号 `admin`、默认密码 `123abc`；首次登录会自动进入一次性的「设置账号和密码」步骤，保存后默认密码立即失效，之后使用新账号密码登录（凭据以 scrypt 哈希保存在 SQLite `settings` 表）。

交叉编译到 Linux 服务器（纯 Go、无 CGO）：

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o ytstudy .
```

构建需要 Go ≥ 1.25；运行时依赖：`ffmpeg`、`yt-dlp`（并安装 `yt-dlp-ejs`：`pip install yt-dlp-ejs`）、`bun`（或 `deno`）作为 JS 运行时。本地 ASR 另需 `tinyasr-cli` 可执行文件（Rust ≥ 1.85 构建 `tools/tinyasr-cli`，或从 Releases 下载 Linux 版；只用云端 ASR 时不需要）。

运行前把导出的 `cookies.txt` 放到 `data/cookies.txt`（见「音频源说明」）。

目录结构：

| 路径 | 说明 |
|---|---|
| `main.go` | 入口与子命令（serve / hash-password / reset-auth / retry-task）、启动日志、重启恢复、优雅退出 |
| `internal/config` | 环境变量解析（代理优先级、LLM 配置回退、JS 运行时探测、ASR 配置、主语言） |
| `internal/lang` | 受支持语言定义（8 种语言、文字方向、语言别名归一化、Prompt 语言名与默认小标题） |
| `internal/store` | SQLite 持久化（任务表与旧库兼容，自动补 `favorite` 列；`settings` 表保存管理员凭据） |
| `internal/auth` | scrypt 密码哈希（兼容旧 `scrypt$salt$hash`）、管理员凭据与首次设置、内存会话、登录限流 |
| `internal/cookies` | Netscape cookies 解析校验与原子写入 |
| `internal/llm` | OpenAI 兼容 Chat Completions 客户端（直连、重试、宽松 JSON 解析） |
| `internal/pipeline` | 任务队列、yt-dlp/ffmpeg 子进程、ASR provider、LLM 修正/翻译、预习文稿与测验 |
| `internal/server` | HTTP 路由、登录门禁、安全响应头、静态/媒体服务、全部 JSON API、主语言设置接口 |
| `internal/cli` | `retry-task` 运维命令 |
| `public/` | 前端静态页面（原生 ES Module + CSS，无构建步骤）；`i18n.js` 为 8 种语言界面文案，`theme.js` 负责白天/黑夜/系统外观与首屏语言初始化 |
| `README.md` / `README.zh.md` | 项目文档：英文（默认）与简体中文 |
| `README.{ja,ko,ar,ru,th,id}.md` | 日、韩、阿、俄、泰、印尼语项目文档 |
| `lib/asr_modelscope.py` | ModelScope 创空间 ASR（实验性 provider）的 Python 子进程脚本 |
| `tools/tinyasr-cli/` | 本地 ASR 命令行（Rust，TinyASR）：WAV 读取、语种识别、识别与句级分段、JSON 输出 |
| `third_party/tinyasr/` | 内置的 TinyASR crate 源码（Apache-2.0，见 `UPSTREAM.txt`） |
| `docs/screenshots/` | README 中的功能截图 |
| `deploy/` | systemd unit 与环境变量示例 |
| `.github/workflows/` | CI（格式/静态检查/测试/构建）与 Release（多平台二进制）工作流 |

本地运行示例（Linux/macOS）：

```bash
# 构建本地 ASR 命令行（Rust ≥ 1.85；零第三方依赖，首次编译约 30–60 秒）
(cd tools/tinyasr-cli && cargo build --release --locked)
mkdir -p bin && cp tools/tinyasr-cli/target/release/tinyasr-cli bin/tinyasr-cli
# 模型（默认 zh,en-ru-uk 语言包 + silero_vad.onnx + tinylid.bin）首次识别时自动下载到 data/models；
# 下载按 PROXY/HTTPS_PROXY 候选（默认本机 Clash 7890），失败再直连；也可预下载到 ASR_MODEL_DIR（见下方「模型下载与 ASR 依赖安装」）
ASR_MODEL_DIR="$PWD/data/models" go run .
```

Windows 本地运行同理：`cd tools\tinyasr-cli && cargo build --release --locked`，把 `target\release\tinyasr-cli.exe` 复制到 `bin\`（或设置 `ASR_BIN`）。

## 配置（环境变量）

| 变量 | 默认值 | 说明 |
|---|---|---|
| `HOST` | `127.0.0.1` | 监听地址。登录保护默认开启，可直接监听 `0.0.0.0` 供局域网访问（首次登录后请立即完成账号密码设置） |
| `PORT` | `8787` | 监听端口 |
| `DATA_DIR` | `./data` | SQLite 数据库与媒体文件目录 |
| `PRIMARY_LANGUAGE` | `zh` | 主语言：翻译目标、预习文稿与测验题语言、页面默认界面语言的初始值。可选 `zh` / `en` / `ja` / `ko` / `ar` / `ru` / `th` / `id`；未知取值回退 `zh`。设置页保存的值优先于此变量 |
| `YTDLP` | 仓库 `bin/yt-dlp(.exe)`，不存在则用 PATH 中的 `yt-dlp` | yt-dlp 可执行文件 |
| `YTDLP_COOKIES` | `<DATA_DIR>/cookies.txt`（文件存在才传） | Netscape 格式 cookies 文件；显式置空则禁用 cookies；文件不存在时不会传 `--cookies` |
| `YTDLP_JS_RUNTIME` | 自动探测 `bun` → `deno` → `node`(≥23.5) | 传给 yt-dlp `--js-runtimes` 的 JS 运行时；格式 `bun` / `deno` / `node` 或 `name:path`。未检测到且未配置时不传该参数，n-challenge 求解会失败 |
| `PROXY` | 见下方优先级 | yt-dlp 使用的代理；支持逗号分隔多个候选按序故障切换（bot-check/网络错误时切换）；显式置空字符串则强制直连。默认指向本机 mihomo/Clash mixed-port `http://127.0.0.1:7890` |
| `HTTPS_PROXY` / `HTTP_PROXY` / `ALL_PROXY` | `http://127.0.0.1:7890` | 未设置 `PROXY` 时依次读取（同时识别小写形式），也支持逗号列表 |
| `FFMPEG` | `ffmpeg` | ffmpeg 可执行文件 |
| `LLM_BASE_URL` / `LLM_API_KEY` / `LLM_MODEL` | 未设置时尝试读取 `~/.omp/agent/models.yml` 的 `open-design` provider（兼容旧本地配置，可选） | OpenAI 兼容的 Chat Completions 接口（直连，不走代理）；用于 ASR 修正、字幕翻译、文稿、测验。生产部署请显式设置以上三个变量 |
| `ASR_PROVIDER` | `local` | `local`（默认，本地 TinyASR 优先）或 `siliconflow`（云端分片 API，可作兜底/主用）或 `modelscope-studio`（创空间 gradio_api） |
| `ASR_CLOUD_FALLBACK` | `1` | `ASR_PROVIDER=local` 时本地失败是否自动回退云端 SiliconFlow（Qwen3-ASR）；`0` 关闭（本地失败直接报错） |
| `ASR_LOCAL_FALLBACK` | `1` | `ASR_PROVIDER=siliconflow` 时云端失败是否自动回退本地 TinyASR；`0` 关闭（云端失败直接报错） |
| `ASR_BIN` | `<安装目录>/bin/tinyasr-cli(.exe)`（存在时），否则 PATH 中的 `tinyasr-cli` | 本地 TinyASR 命令行程序 |
| `ASR_MODEL` | `zh,en-ru-uk` | 本地 TinyASR 语言包（逗号分隔）：`zh`（简/繁体中文）、`en-ru-uk`（英/俄/乌）、`ja`、`ko`、`ar`、`th-lo`、`id-ms`、`fr-de` 等 38 个包 |
| `ASR_LANG` | 空（自动检测） | 强制识别语言（如 `zh`、`en`）；`auto` 等同留空（用 `tinylid` 在已配置语言包内识别语种） |
| `ASR_MODEL_DIR` | `<DATA_DIR>/models` | 本地 ASR 模型缓存/下载目录（systemd 下需可写） |
| `ASR_MODEL_BASE_URL` | `https://huggingface.co/TelegramMessenger/TinyASR/resolve/main/models` | 模型下载基址；显式置空则禁用自动下载（离线部署时手动放入模型文件） |
| `ASR_THREADS` | `0`（自动） | 本地识别线程数；`0` 取 CPU 核数（最多 8）；4 线程实测约 36–48× 实时（Ryzen 7 5700X，beam=4） |
| `ASR_PYTHON` | `python3`（Windows 为 `python`） | 仅 `modelscope-studio` provider 使用（运行 `lib/asr_modelscope.py`） |
| `SILICONFLOW_API_KEY` | 空 | 云端 ASR（本地失败兜底 / `ASR_PROVIDER=siliconflow`）需要；只写远程 env（chmod 600），不要提交仓库 |
| `SILICONFLOW_BASE_URL` | `https://api.siliconflow.cn/v1` | SiliconFlow API 基址 |
| `SILICONFLOW_ASR_MODEL` | `Qwen/Qwen3-ASR-1.7B` | 云端 ASR 模型（与本地 `ASR_MODEL` 独立配置；`XingChenAGI/Xing-Audio4.0-ASR-Preview` 仅支持英文） |
| `ASR_CHUNK_SEC` | `120` | 云端识别分片时长（秒）；每片单独请求，越短时间戳锚点越细、请求数越多 |
| `ASR_CONCURRENCY` | `2` | 云端分片并发上传数（1–4）；注意服务端目前单队列，并发不会提高总吞吐 |
| `ASR_MAX_ATTEMPTS` | `3` | 单片请求最多尝试次数（429/5xx/网络错误退避重试） |
| `ASR_API_TIMEOUT_MS` | `300000` | 单片云端请求超时（毫秒） |
| `ASR_LLM_FIX` | `1` | 是否用 LLM 修正 ASR 识别错误；`0` 关闭 |
| `ASR_LLM_BATCH` | `20` | 每批送 LLM 修正的字幕段数 |
| `LLM_CONCURRENCY` | `2` | LLM 修正/翻译的并发批次数（1–4）；结果按批序拼接，过高可能触发接口限流 |
| `MODELSCOPE_API_TOKEN` | 空 | `ASR_PROVIDER=modelscope-studio` 时必填；仅通过子进程环境传递，不写日志/不进命令行 |
| `MODELSCOPE_STUDIO_URL` | `https://gswyhq-glm-asr-nano-2512.api-inference.modelscope.net` | 创空间 gradio_api 基址 |
| `MODELSCOPE_ASR_API` / `MODELSCOPE_SRT_API` | 空（自动发现） | 覆盖创空间 ASR / SRT 生成 API 名称 |
| `ADMIN_PASSWORD_HASH` | 空 | 可选。仅在数据库尚无管理员凭据时作为**初始密码**（scrypt 哈希，`./ytstudy hash-password '你的密码'` 生成）并跳过首次设置；完成网页设置后以数据库凭据为准，此变量不再生效 |
| `ADMIN_PASSWORD` | 空 | 可选。同上，明文初始密码（启动时哈希写入数据库，不保留明文）；仅在尚无管理员凭据时生效 |
| `COOKIE_SECURE` | `0` | 设为 `1` 时登录 Cookie 加 `Secure`（HTTPS 反向代理场景） |
| `TRUST_PROXY` | `0` | 设为 `1` 时信任 `X-Forwarded-For` / `X-Forwarded-Proto`（仅可信反向代理后使用） |
| `ALLOW_INSECURE_NO_AUTH` | `0` | 设为 `1` 时完全关闭登录保护（免登录），仅用于本机调试，不推荐 |

### 代理配置

应用通过 `--proxy` 把代理显式传给 yt-dlp：

```bash
# 方式一：标准环境变量
HTTPS_PROXY=http://127.0.0.1:7890 ./ytstudy
# 方式二：显式 PROXY（优先于 HTTPS_PROXY；置空 = 直连）
PROXY=socks5://127.0.0.1:1080 ./ytstudy
PROXY= ./ytstudy            # 强制直连
# 方式三：逗号分隔多候选，按顺序尝试；bot-check/连接错误自动换下一个
PROXY=http://127.0.0.1:7890,http://127.0.0.1:7897 ./ytstudy
```

未配置任何代理变量时保留历史默认 `http://127.0.0.1:7890`。注意：只要设置了 `PROXY`（即使是空值）就会覆盖 `HTTPS_PROXY` 等变量；需要走代理时不要同时写 `PROXY=`。LLM 与 SiliconFlow ASR 请求由 Go HTTP 客户端直连发出（显式不走系统代理）；如 LLM 也在受限网络内，请让 `LLM_BASE_URL` 指向可达地址。启动日志会打印实际生效的代理候选（URL 中的凭据以 `***` 脱敏）。

yt-dlp 每次调用（元数据/音轨）都会按候选顺序尝试；遇到 `Sign in to confirm you're not a bot`、`LOGIN_REQUIRED`、连接被重置/拒绝、超时、代理隧道失败等可重试错误时，自动切换到下一个候选并重新执行。非代理类错误不会无谓重试。

### 模型下载与 ASR 依赖安装（Linux）

```bash
# 1) 构建 tinyasr-cli（Rust ≥ 1.85，零第三方依赖；在任意有 cargo 的机器上构建后复制到服务器亦可）
(cd tools/tinyasr-cli && cargo build --release --locked)
sudo mkdir -p /opt/youtube/bin
sudo cp tools/tinyasr-cli/target/release/tinyasr-cli /opt/youtube/bin/tinyasr-cli
sudo chmod 755 /opt/youtube/bin/tinyasr-cli
# 或从 GitHub Release 下载：tinyasr-cli-<version>-linux-amd64 / linux-arm64
# 2) 模型：首次识别时自动下载并解压到 ASR_MODEL_DIR（默认 /var/lib/ytstudy/models），
#    也可手动预下载（每个包 ~30–38MB）：
#    https://huggingface.co/TelegramMessenger/TinyASR/resolve/main/models/{zh,en-ru-uk,silero_vad.onnx,tinylid.bin}.gz
sudo chown -R youtube:youtube /var/lib/ytstudy
# env: ASR_MODEL=zh,en-ru-uk  ASR_MODEL_DIR=/var/lib/ytstudy/models  （ASR_BIN 可省略，默认 <安装目录>/bin/tinyasr-cli）
```

- 模型文件布局：`ASR_MODEL_DIR/silero_vad.onnx`（必需）、`<语言包>.tzf`（`ASR_MODEL` 中每个包一个，如 `zh.tzf`、`en-ru-uk.tzf`）、`tinylid.bin`（`ASR_LANG` 留空自动检测时必需）。Go 端首次使用时从 `ASR_MODEL_BASE_URL`（默认 HuggingFace `TelegramMessenger/TinyASR`）下载 `.gz` 并解压：按 `PROXY` 候选（默认本机 Clash 7890）依次尝试，失败再直连；也可设 `ASR_MODEL_BASE_URL=` 禁用自动下载，改为手动放入上述文件。
- 语言包：38 个包覆盖 75 种语言，常用：`zh`（简/繁体中文）、`en-ru-uk`（英/俄/乌）、`ja`、`ko`、`ar`、`th-lo`、`id-ms`、`fr-de`、`hi-mr-ur`、`vi`、`tr-az`、`pl-cs-sk`、`nl-sv-no-da-is-af` 等。`ASR_MODEL` 里加哪个包就下载哪个包；`ASR_LANG` 留空时 `tinylid` 只在已配置语言包的语言里识别。
- 模型大小/速度参考（Ryzen 7 5700X、4 线程、beam=4）：单包约 33–38MB（解压 38–50MB），1 小时拼接音频约 100 秒（36× 实时），短片段 47–61× 实时；英文 WER 8.9%（LibriSpeech dev-clean）、中文 CER 14.3%（THCHS-30）。语言包只需下载一次，之后完全离线复用。
- 模型选型与语言：`ASR_LANG` 留空自动检测（`tinylid`）；识别出的语言为中文（`zh-Hans`/`zh-Hant`）则跳过翻译，只做 LLM 修正；其他语言翻译成主语言。

## 管理员密码与安全

- **默认账号密码**：首次启动且数据库尚无管理员凭据时，自动生成默认账号 `admin`、默认密码 `123abc`（scrypt 哈希存入 SQLite `settings` 表）。
- **首次登录一次性设置**：使用默认凭据登录成功后，会话处于“待设置”状态，除设置接口外无法访问任何页面/API；登录页会切换为「首次使用：设置账号和密码」表单，要求设置新账号（2–32 个字符，不含空白）和新密码（6–128 个字符，且不能仍为 `123abc`）。保存成功后新凭据写入数据库、默认凭据立即失效，并注销其他旧会话；后续登录直接使用新账号密码，不再出现设置步骤。
- **可选 env 初始密码**：如希望在首次启动前通过环境变量指定初始密码，可设置 `ADMIN_PASSWORD_HASH`（推荐）或 `ADMIN_PASSWORD`：

  ```bash
  ./ytstudy hash-password '你的强密码'
  # 输出 scrypt$... 写入 ADMIN_PASSWORD_HASH
  ```

  该密码仅在数据库尚无管理员凭据时作为初始凭据写入并**跳过首次设置**；一旦网页端保存过凭据，后续以数据库为准，环境变量不再覆盖。已有旧库（无 `settings` 表记录）升级时同样按此规则处理。
- **忘记密码 / 重置**：在服务器上执行 `/opt/youtube/ytstudy reset-auth`（会读取 `DATA_DIR`，需与服务相同的环境变量），清除已保存凭据；重启服务后恢复初始凭据（默认 `admin` / `123abc`，或环境变量指定的初始密码），首次登录重新走设置流程。也可删除数据库 `settings` 表中 `admin_%` 相关行达到同样效果。
- **关闭登录保护**：仅本机调试时可设 `ALLOW_INSECURE_NO_AUTH=1` 完全免登录；启动日志会提示“登录保护: 未启用”，监听非回环地址时还会输出安全警告。
- **密码存储**：账号与 scrypt 哈希保存在 SQLite `settings` 表；`ADMIN_PASSWORD` 明文只在首次启动写库前短暂存在于环境变量。校验使用常量时间比较 + scrypt。
- **会话**：登录成功后下发 `yt_session` 随机令牌 Cookie（`HttpOnly; SameSite=Lax; Path=/`，`COOKIE_SECURE=1` 或 HTTPS 请求时自动加 `Secure`）；会话保存在内存，默认 7 天，重启后需重新登录。退出登录 `/api/logout` 销毁会话。
- **登录限流**：同一来源 IP 连续 5 次账号或密码错误锁定 15 分钟（返回 429 + `Retry-After`）。反向代理后请设置 `TRUST_PROXY=1` 才能按真实客户端 IP 计数。
- **鉴权范围**：登录保护开启时，除 `/login`、`/login.js`、`/style.css`、`/common.js`、`/api/session`、`/api/login`、`/api/setup`（需先登录的待设置会话）、`/api/logout`、`/healthz` 外，所有页面、`/api/*` 写接口与 `/media/*` 均需登录；未登录 API 返回 401，页面跳转 `/login?next=...`。
- **主语言设置接口**：`POST /api/settings/language`（需登录）请求体 `{"primaryLanguage":"ja"}`，保存到 SQLite `settings` 表；不支持的语言返回 400（`code: invalid_language`）；传空字符串清除覆盖并回退 `PRIMARY_LANGUAGE`。
- **相关接口**：`POST /api/login` 请求体 `{"username":"...","password":"..."}`，返回 `{"ok":true,"needsSetup":bool}`；`POST /api/setup`（需待设置会话的 Cookie）请求体 `{"username":"新账号","password":"新密码"}`；`GET /api/session` 返回 `authEnabled`、`authed`、`setupRequired`，待设置会话额外返回 `setupPending:true`，已登录后返回 `username`。
- **安全响应头**：`X-Content-Type-Options: nosniff`、`X-Frame-Options: DENY`、`Referrer-Policy`、`Permissions-Policy`、CSP（放行 YouTube IFrame 所需域名）、HTTPS 下 `Strict-Transport-Security`。
- **路径与敏感文件**：静态服务仅允许 `public/` 下白名单文件名，不暴露 `data/`、`cookies.txt`、`deploy/` 等；`/media/*` 仅允许媒体目录下的图片扩展名并校验解析后路径不越界。写接口全部为 JSON API，受登录门禁保护。
- **Markdown 预览安全**：笔记渲染器先整体 HTML 转义再生成受限标签，链接仅允许 `http(s)://` 和 `mailto:`，不渲染原始 HTML，避免 XSS。
- **公网部署建议**：不要直接暴露服务端口。用 Nginx/Caddy 终止 HTTPS 后反代到 `127.0.0.1:8787`，设置 `TRUST_PROXY=1`、`COOKIE_SECURE=1`，并启用系统防火墙。

Nginx 反向代理示例：

```nginx
server {
    listen 443 ssl;
    server_name study.example.com;
    # ssl_certificate / ssl_certificate_key ...

    client_max_body_size 1m;
    location / {
        proxy_pass http://127.0.0.1:8787;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }
}
```

## 健康检查

`GET /healthz`（免登录，供 systemd/监控探活）：

- 检查进程存活（能响应即端口在监听）、SQLite（`SELECT 1`）、媒体目录可写、`YTDLP` 可执行（`--version`）、`FFMPEG` 可执行（`-version`，结果缓存 60 秒）。ASR 外部 API / Python 依赖与模型、cookies 有效性不在此探测，任务执行时会明确报错。
- 全部正常返回 `200`，任一失败返回 `503`；JSON 含 `ok`、`uptimeSec`、`checks`、`proxy.configured`、`auth.enabled`、`auth.setupRequired`（是否仍待首次设置）、`queue`（运行中/排队数量）。不返回密码、代理地址等敏感信息。

```bash
curl -fsS http://127.0.0.1:8787/healthz
```

## 任务重试与耗时排查（运维）

- 服务日志会为每个阶段打印耗时，任务结束汇总：`[pipeline] <id> 阶段「语音识别」完成，耗时 173.2s`、`[pipeline] <id> 完成，总耗时 573.8s：获取视频信息 17.4s | 下载音频 0.0s | 提取音频 1.8s | 语音识别 173.2s | 修正字幕 195.1s | 翻译字幕为中文 144.1s | 生成预习文稿 20.2s | 生成测验题 22.0s`（`journalctl -u youtube.service` 查看）。
- 命令行重试任务（带阶段/进度时间戳日志）：`/opt/youtube/ytstudy retry-task <taskId>`（读取进程环境变量，与服务端一致）。远程操作请用 `systemd-run` 启动，避免 SSH 断线导致重试进程被杀（被杀后任务会卡在 `running`）：

```bash
sudo systemd-run --unit=ytstudy-retry --collect \
  --property=EnvironmentFile=/etc/ytstudy/youtube.env \
  --property=StandardOutput=append:/tmp/ytstudy-retry.log \
  --property=StandardError=append:/tmp/ytstudy-retry.log \
  /opt/youtube/ytstudy retry-task <taskId>
tail -f /tmp/ytstudy-retry.log
```

## Linux systemd 部署

仓库提供 `deploy/youtube.service` 与 `deploy/youtube.env.example`。

```bash
# 0. 本地（任意机器）交叉编译 Linux 二进制（纯 Go，无 CGO）
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o ytstudy .

# 1. 安装程序与依赖（示例路径 /opt/youtube，数据 /var/lib/ytstudy）
sudo useradd --system --home /var/lib/ytstudy --shell /usr/sbin/nologin youtube
sudo mkdir -p /opt/youtube /var/lib/ytstudy /etc/ytstudy
sudo rsync -a --exclude data --exclude .venv --exclude ytstudy.exe ./ /opt/youtube/
sudo chmod 755 /opt/youtube/ytstudy
sudo chown -R root:root /opt/youtube
sudo chown -R youtube:youtube /var/lib/ytstudy
sudo apt install -y ffmpeg   # 或使用发行版已有 /usr/bin/ffmpeg
# yt-dlp + 求解脚本 + JS 运行时（n-challenge 必须；bun 最省事）
sudo mkdir -p /opt/youtube/bin
sudo curl -L -o /opt/youtube/bin/yt-dlp https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp_linux
sudo chmod 755 /opt/youtube/bin/yt-dlp
# 若用 pip 版 yt-dlp，还需 pip install yt-dlp-ejs 并确保 yt-dlp 在 PATH 中
sudo curl -fsSL https://bun.sh/install | env BUN_INSTALL=/opt/bun bash   # 或 apt/dpkg 安装 deno
# 在 /etc/ytstudy/youtube.env 里写 YTDLP_JS_RUNTIME=bun:/opt/bun/bin/bun（bun 不在 PATH 时）
# 注：unit 带 ProtectHome=true，无法读取 ~/.omp 的 LLM 配置；请在 env 里显式写 LLM_BASE_URL/LLM_API_KEY/LLM_MODEL

# 1b. 安装本地 ASR（TinyASR）：tinyasr-cli 放 /opt/youtube/bin/，语言包首次识别时自动下载到 /var/lib/ytstudy/models
(cd tools/tinyasr-cli && cargo build --release --locked)
sudo mkdir -p /opt/youtube/bin
sudo cp tools/tinyasr-cli/target/release/tinyasr-cli /opt/youtube/bin/tinyasr-cli
sudo chmod 755 /opt/youtube/bin/tinyasr-cli
# 也可从 GitHub Release 下载 tinyasr-cli-<version>-linux-amd64 直接放到 /opt/youtube/bin/
sudo chown -R youtube:youtube /var/lib/ytstudy

# 2. 配置环境变量
sudo cp deploy/youtube.env.example /etc/ytstudy/youtube.env
sudo chmod 600 /etc/ytstudy/youtube.env
sudoedit /etc/ytstudy/youtube.env   # 填 LLM_*、代理等；局域网访问把 HOST 改为 0.0.0.0；管理员凭据默认无需配置（首次登录 admin/123abc 后按引导设置），如需 env 指定初始密码再填 ADMIN_PASSWORD_HASH
# cookies：把浏览器导出的 cookies.txt 放到 /var/lib/ytstudy/cookies.txt（chown youtube:youtube，chmod 600）
#  或写 YTDLP_COOKIES=/var/lib/ytstudy/cookies.txt；cookies.txt 已 gitignore，勿提交仓库
# 若 bun 不在 PATH，写 YTDLP_JS_RUNTIME=bun:/opt/bun/bin/bun
# 默认 ASR：本地 TinyASR 优先（离线/免费），失败自动回退 SiliconFlow 云端兜底（ASR_CLOUD_FALLBACK=1）
#   ASR_PROVIDER=local
#   SILICONFLOW_API_KEY=<你的 SiliconFlow API Key>          # 云端兜底需要
#   SILICONFLOW_ASR_MODEL=Qwen/Qwen3-ASR-1.7B               # 云端兜底模型（中英等多语言）
# 本地 TinyASR 所需：
#   ASR_MODEL=zh,en-ru-uk                  # TinyASR 语言包（逗号分隔）
#   ASR_MODEL_DIR=/var/lib/ytstudy/models  # 模型目录需属于 DATA_DIR 下可写路径
#   ASR_BIN=/opt/youtube/bin/tinyasr-cli   # 可省略：默认 <安装目录>/bin/tinyasr-cli

# 3. 安装并启动
# 确认端口未被占用：ss -ltnp | grep :8787
sudo cp deploy/youtube.service /etc/systemd/system/youtube.service
# ExecStart 默认为 /opt/youtube/ytstudy（按实际安装路径调整）
sudo systemctl daemon-reload
sudo systemctl enable --now youtube.service
sudo systemctl status youtube.service

# 4. 日志与自检
journalctl -u youtube.service -f
curl -fsS http://127.0.0.1:8787/healthz
```

systemd 注意：`ProtectSystem=strict` + `ProtectHome=true` 下，`tinyasr-cli` 放在 `/opt/youtube/bin`（只读可执行即可），模型目录与媒体目录必须位于 `DATA_DIR`（unit 的 `ReadWritePaths`）；若模型目录不可写，自动下载会失败。`youtube` 用户需能执行 `tinyasr-cli` 与读写 `ASR_MODEL_DIR`（属主 `youtube:youtube`）。

Unit 关键项：`User=youtube`、`WorkingDirectory=/opt/youtube`、`EnvironmentFile=/etc/ytstudy/youtube.env`、`Restart=on-failure`、`RestartSec=5`。另带 `ProtectSystem=strict` 等加固，`DATA_DIR` 对应目录必须出现在 `ReadWritePaths` 中。进程异常退出由 systemd 自动拉起；可再配外部定时探测：

```bash
# /etc/systemd/system/ytstudy-health.service + .timer，或 cron
curl -fsS --max-time 5 http://127.0.0.1:8787/healthz >/dev/null || sudo systemctl restart youtube.service
```

## 使用注意

- 不再依赖 YouTube 字幕：任何有音轨的视频都可以生成带时间戳的字幕（默认 SiliconFlow 云端分片识别，失败时自动回退本地 TinyASR 离线兜底，默认语言包 `zh,en-ru-uk`）；ASR 识别质量取决于模型与音质，`ASR_LLM_FIX=1` 会用 LLM 修正错字/标点但保持原语言，不会翻译；识别结果的语言用于判断是否需要由 LLM 翻译为主语言。
- 若任务报 YouTube 要求登录验证：说明 cookies 失效或缺失，请联系管理员在「Cookie 管理」页（`/cookies`）拖入新导出的 `cookies.txt` 更新（或直接覆盖 `$DATA_DIR/cookies.txt`），然后在任务页点「重试」即可，无需重启服务。
- 若任务报 JS 挑战求解失败（`n challenge solving failed` / `No video formats found`）：确认已装 `yt-dlp-ejs`（`pip install yt-dlp-ejs`）且有可用 JS 运行时（`bun` / `deno`，或 node ≥23.5），启动日志的「音频源」一行会显示 cookies 与 JS 运行时状态。
- 服务端顺序执行任务（一次一个），避免并发触发上游限流；生成期间刷新/重新打开页面会自动接着显示进度。
- 任务列表/学习页可「停止」生成：运行中的任务会终止 yt-dlp/ffmpeg/tinyasr-cli ASR 子进程与 LLM 请求，状态变为「已取消」，可随时重试；删除运行中任务同样会先终止后台管线。
- 服务重启时，正在运行的任务会标记为中断，可点「重试」重新生成。
- 任务会在媒体目录生成 `audio-src.m4a`（或 webm/opus，最佳音轨）、`audio.wav`（16k mono）、`meta.json`。重试会复用已下载的音轨，仅重跑识别阶段。预习文稿不再从原视频抽帧，不会生成 `video.mp4` / `frame-*.jpg`。
- 本地 ASR 失败时任务会保留已下载音频并显示错误（如找不到 `tinyasr-cli`、`ASR_MODEL` 里的语言包不存在、模型下载失败或模型目录不可写）；修正 env 后点「重试」即可，无需重新下载。若视频语言不在 `ASR_MODEL` 已配置的语言包内，会报「模型包不含语言 xx」，把对应包名加入 `ASR_MODEL`（如 `ja`、`ko`）后重试。

## 开发与测试

需要 Go ≥ 1.25；前端语法检查可选 Node.js，Python 脚本检查需要 Python 3；本地 ASR 命令行需要 Rust ≥ 1.85。

```bash
gofmt -l .                                  # 应无输出
go vet ./...
go test -count=1 ./...                      # 后端单元/集成测试
CGO_ENABLED=0 go build -o ytstudy .         # 纯 Go 构建（可交叉编译）
for f in public/*.js; do node --check "$f"; done
python3 -m py_compile lib/asr_modelscope.py
(cd tools/tinyasr-cli && cargo test --locked && cargo build --release --locked)   # 本地 ASR 命令行
```

CI（`.github/workflows/ci.yml`）在 push 与 PR 时自动执行 `gofmt`、`go vet`、`go test -race`、Linux 纯 Go 构建、Python 脚本检查与 Rust `tinyasr-cli` 测试/构建；推送 `v*` 标签会触发 `.github/workflows/release.yml` 自动构建 Linux / macOS / Windows 二进制、Linux `tinyasr-cli`（amd64/arm64）并创建 GitHub Release。更详细的开发与贡献约定见 [CONTRIBUTING.md](CONTRIBUTING.md)。

## 开源与许可

- 本项目基于 [MIT License](LICENSE) 开源。
- 安全问题请按 [SECURITY.md](SECURITY.md) 私下报告，**不要**通过公开 Issue 披露。
- 请勿在 Issue / PR / 截图中提交真实凭据：`cookies.txt`、`.env`、`/etc/ytstudy/youtube.env`、API Key、管理员密码哈希或数据库文件。
- 版本变更记录见 [CHANGELOG.md](CHANGELOG.md)。
- 本项目仅供个人学习与自用部署。下载与使用 YouTube 内容时请遵守所在地区法律法规与 YouTube 服务条款，尊重创作者权益。
