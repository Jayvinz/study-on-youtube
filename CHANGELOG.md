# 更新日志

本文件记录项目的显著变更，格式参考 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，版本号遵循 [语义化版本](https://semver.org/lang/zh-CN/)。

## [v0.12.0] - 2026-12-31

### 变更

- **本地 ASR 改为默认优先（`ASR_PROVIDER=local`）**：本地 TinyASR 失败（缺少程序/模型等）时自动回退 SiliconFlow 云端兜底，新增 `ASR_CLOUD_FALLBACK`（默认开启；`ASR_PROVIDER=siliconflow` 时的 `ASR_LOCAL_FALLBACK` 保留）。云端默认模型改为 `Qwen/Qwen3-ASR-1.7B`（中英等多语言；原 `XingChenAGI/Xing-Audio4.0-ASR-Preview` 仅支持英文，中文请求返回 HTTP 422）；云端请求不再发送 `response_format=verbose_json`（Qwen3-ASR 不支持会返回 400，默认响应已含 text/segments），`language=None` 归一化为空。
- **设置页可切换 ASR 优先方案**：`/settings` 新增「语音识别方案」卡片，可在本地 TinyASR 优先 / 云端 SiliconFlow 优先之间切换（保存到 SQLite `settings` 的 `asr_provider`，优先于环境变量，对新任务生效）；新增 `POST /api/settings/asr`，`/api/session` 与 `/healthz` 暴露当前值。
- 修复 Qwen 等无 `duration` 响应在分片内估算时间戳时可能超出音频长度的问题（按下一分片起点/音频总时长封顶）；云端缺 `SILICONFLOW_API_KEY` 的报错文案改为通用表述；同步更新日/韩/俄/阿/泰/印尼语 README 的 ASR 默认值与配置说明。

## [v0.11.0] - 2026-12-31

### 变更

- **本地 ASR 由 faster-whisper 切换为 TinyASR**：新增 Rust 命令行 `tools/tinyasr-cli`（TinyASR 源码内置于 `third_party/tinyasr`，Apache-2.0，零第三方依赖；Linux / macOS / Windows 均可 `cargo build --release --locked` 构建），Go 端 `ASR_PROVIDER=local` 与 SiliconFlow 失败兜底均改为调用它；移除 `lib/asr.py` 与 `ASR_PYTHON` 对本地 provider 的依赖（`ASR_PYTHON` 仅保留给实验性 `modelscope-studio`）。TinyASR 语言包（每包约 30–38MB，覆盖 75 种语言）首次使用时自动下载并解压到 `ASR_MODEL_DIR`（按 `PROXY` 候选依次尝试，失败再直连）；新增 `ASR_BIN`、`ASR_MODEL_BASE_URL`，`ASR_MODEL` 改为逗号分隔的 TinyASR 语言包名（默认 `zh,en-ru-uk`），移除 `ASR_COMPUTE_TYPE`。本地实测（Ryzen 7 5700X、4 线程、beam=4）：英文 WER 8.9%（LibriSpeech dev-clean）、中文 CER 14.3%（THCHS-30）、1 小时拼接音频约 100 秒（36× 实时）、模型加载 0.15–0.19s。CI 增加 Rust 测试/构建；Release 增加 Linux amd64/arm64 的 `tinyasr-cli` 二进制。

## [v0.10.0] - 2026-12-26

### 新增

- **可配置主语言（8 种语言）**：主语言（翻译目标、预习文稿、测验题、页面默认界面语言）默认中文，可选 `zh` / `en` / `ja` / `ko` / `ar` / `ru` / `th` / `id`。通过 `PRIMARY_LANGUAGE` 设置初始值，管理员亦可在新增的「设置」页（`/settings`）修改并保存到 SQLite `settings` 表、立即生效（数据库优先于环境变量）；接口 `POST /api/settings/language`，`/api/session` 与 `/healthz` 返回当前主语言与受支持语言列表。
- **界面国际化与语言切换**：全部页面支持 8 种界面语言，默认跟随主语言；右上角提供语言下拉开关（浏览器本地覆盖，不影响内容主语言）；阿拉伯语自动切换 RTL 布局。
- **外观模式切换**：右上角提供「跟随系统 / 白天 / 黑夜」切换，首屏即生效，跟随系统时实时响应系统配色变化。
- **多语言项目文档**：README 提供 8 种语言版本，文首提供语言导航；**默认展示英文**（`README.md`），简体中文移至 `README.zh.md`，其余为 `README.ja/ko/ar/ru/th/id.md`。

### 变更

- 字幕管线按主语言翻译、生成预习文稿与测验；字幕 Tab 三档切换由「中文 / 英文 / 中英」改为「主语言 / 原文 / 双语」；任务开始时固定主语言，历史任务不变、重试时按当前主语言重新生成。
- 登录、初始设置与任务相关错误响应补充稳定错误码（`login_invalid`、`setup_invalid` 等）以便前端本地化。
- 项目文档默认语言切换为英语：GitHub 仓库首页展示英文 `README.md`，中文文档位于 `README.zh.md`，各语言文档文首导航与互相引用已同步更新。
- **项目与仓库更名为 `study-on-youtube`**：界面、页面标题、启动日志、systemd 描述与 8 种语言文档品牌名统一为「Study on YouTube」，文档与 Issue 模板中的仓库链接更新为 `Jayvinz/study-on-youtube`。Go 模块名、二进制名 `ytstudy`、systemd 服务名与数据目录路径保持不变，现有部署与历史数据无需迁移。

## [v0.9.0] - 2026-12-26

首个开源版本：服务端使用 Go 实现，输入 YouTube 链接后自动完成字幕、预习文稿、测验与笔记的完整学习工作台。

### 新增

- **完整学习管线**：yt-dlp 获取视频信息与最佳音轨（仅下载音频，不下载视频）→ ffmpeg 转 16k 单声道 WAV → ASR 识别 → LLM 修正识别错误 → 非中文内容翻译为简体中文 → 生成中文预习文稿（章节、要点、术语、思考题）→ 生成单选题测验及解析。
- **ASR 多 provider**：默认 SiliconFlow 云端分片识别（静音切点分片、并发上传、失败重试，失败自动回退本地 `faster-whisper`）；也支持纯本地 `faster-whisper`（CPU int8）与实验性 ModelScope 创空间调用器。
- **前端学习页**：YouTube IFrame 播放器 + 同步字幕（中/英/中英三档）、章节跳转、Markdown 笔记实时预览与自动保存、收藏与分页列表、宽屏/全屏切换。
- **Cookie 管理页 `/cookies`**：查看 cookies 状态（不回显 cookie 值）、拖拽上传 Netscape 格式 `cookies.txt` 预检并原子写入。
- **管理员登录保护**：默认启用；初始账号 `admin` / 初始密码 `123abc`，首次登录强制完成一次性账号密码设置；scrypt 哈希保存在 SQLite `settings` 表；会话、登录限流、安全响应头、可选 `ADMIN_PASSWORD_HASH` / `ADMIN_PASSWORD` 初始密码、`ytstudy reset-auth` 重置命令。
- **运维能力**：单并发任务队列（可取消/重试/断点复用已下载音轨）、`/healthz` 健康检查、`ytstudy retry-task <taskId>` 命令行重试、systemd unit 与 env 示例。
- **命令行子命令**：`serve`（默认）、`version`、`hash-password <密码>`、`reset-auth`、`retry-task <taskId>`。
- **开源配套**：MIT License、CI（gofmt / vet / test -race / 纯 Go 构建 / 脚本语法检查）、Release 工作流（多平台二进制与校验和）、SECURITY.md、CONTRIBUTING.md。

### 技术要点

- 纯 Go、无 CGO，仅两个直接依赖：`modernc.org/sqlite`、`golang.org/x/crypto`。
- 兼容旧版 SQLite 表结构（打开时自动补列/建表），旧数据与笔记不丢失。
- 本地 ASR 通过 `lib/asr.py` 调用 Python `faster-whisper` 子进程。

### 修复（开源前审查）

- Netscape cookies 中带 `#HttpOnly_` 前缀的有效 cookie 行不再被当成注释跳过（后端与前端预检一致）。
- 登录页 `next` 参数仅允许同源站内路径，防止 `//evil.com`、`/\evil.com` 等开放重定向。
- 服务端 panic 不再向客户端回显内部信息（仅记录日志并返回通用错误）。
- 静态文件服务改为固定白名单，与文档描述一致。
- 取消任务改为条件状态更新，避免覆盖恰好已完成的任务；任务收尾同样使用条件更新。
- HTTP 服务增加 `ReadHeaderTimeout` / `ReadTimeout` / `IdleTimeout`，降低慢连接风险。
- cookies 原子写入改用 `os.CreateTemp` 临时文件，避免并发上传时的临时文件名冲突。
- SiliconFlow `Retry-After` 等待时间设置上限（30 秒），避免超长等待。
- 修正过时界面/文档文案（预习文稿不再配图/抽帧）。

[v0.12.0]: https://github.com/Jayvinz/study-on-youtube/releases/tag/v0.12.0
[v0.11.0]: https://github.com/Jayvinz/study-on-youtube/releases/tag/v0.11.0
[v0.10.0]: https://github.com/Jayvinz/study-on-youtube/releases/tag/v0.10.0
[v0.9.0]: https://github.com/Jayvinz/study-on-youtube/releases/tag/v0.9.0
