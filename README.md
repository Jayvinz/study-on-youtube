# YT 精学

个人 YouTube 精学站点：输入视频链接后自动在服务端完成

- 获取视频信息与章节（失败时用最少信息继续）
- 通过 yt-dlp 下载视频（默认 360p 上限，可配 `VIDEO_MAX_HEIGHT`；仅用于抽音频与 640 宽抽帧），ffmpeg 抽出 16k 单声道音频
- 语音识别（ASR）生成带时间戳的分段：可选本地 faster-whisper（CPU，离线 fallback）、SiliconFlow 云端 API（`XingChenAGI/XingChenGSR-V1.0`，远程部署默认）或 ModelScope 创空间（实验）
- LLM 修正识别错误/同音字/标点（可关闭），非中文内容再由 LLM 翻译为简体中文
- 按预习文稿章节抽帧
- 生成带图中文预习文稿（含要点、术语、思考题）
- 生成 6 道中文单选测验题及解析

不再依赖 YouTube 自带字幕，也不再强依赖单个 Clash 节点。学习页内嵌 YouTube IFrame Player 播放器做播放/跳转，字幕、文稿、抽帧全部来自服务端管线；笔记支持 Markdown 实时预览并自动保存，可插入当前时间戳；支持宽屏/全屏切换；运行中的任务可随时停止（取消）或删除。

## 字幕管线（ASR）

```
yt-dlp 元数据/章节（可选） + 视频（≤VIDEO_MAX_HEIGHT）
  → ffmpeg 抽取 16kHz mono WAV
  → ASR provider（siliconflow / local / modelscope-studio）得到带时间戳分段
  → LLM 修正（ASR_LLM_FIX=1，批次校验失败/异常时保留识别原文）
  → 非中文内容 LLM 翻译为简体中文（中文内容跳过翻译）
  → 预习文稿 → 抽帧 → 测验
```

`transcript_source` 会记录实际路径：`asr`、`asr+llm`、`asr+translated`、`asr+llm+translated`。ASR / 修正 / 翻译阶段均贯穿 `AbortSignal`，取消任务会终止对应 Python/ffmpeg 子进程、进行中的 ASR HTTP 请求与 LLM 请求。

ASR 有三种 provider（`ASR_PROVIDER`，代码默认 `local`；本仓库远程部署设 `siliconflow`）：

| Provider | 说明 | 需要的配置 |
|---|---|---|
| `siliconflow`（推荐；远程默认） | 调用 `POST {SILICONFLOW_BASE_URL}/audio/transcriptions`，模型默认 `XingChenAGI/XingChenGSR-V1.0`，`response_format=verbose_json` 返回带 `start/end/text/raw_text/refined_text` 的分段（实测英文语音的 `text` 为中文译文，`raw_text/refined_text` 为识别原文）。按 `ASR_CHUNK_SEC`（默认 300s）用 ffmpeg 切成 mp3 块后并发调用（默认 2 并发），偏移拼回绝对时间戳；429/5xx/网络错误指数退避重试（默认 3 次）。官方限制单请求 ≤ 50MB、≤ 1 小时 | `SILICONFLOW_API_KEY`（只放远程 env / 600 权限，勿提交仓库）；可选 `SILICONFLOW_BASE_URL`（默认 `https://api.siliconflow.cn/v1`）、`ASR_MODEL`、`ASR_CHUNK_SEC`、`ASR_CONCURRENCY`、`ASR_MAX_ATTEMPTS`、`ASR_API_TIMEOUT_MS` |
| `local`（离线 fallback） | 本机 CPU `faster-whisper` + CTranslate2 int8；支持多语言自动检测；模型缓存到 `ASR_MODEL_DIR`；无外网/无 key 时可用 | `ASR_PYTHON` 指向装有 `faster-whisper` 的 Python（venv 或 `python3`）、`ASR_MODEL`、可选 `ASR_LANG` |
| `modelscope-studio`（预留/实验） | 调用 ModelScope 创空间 GLM-ASR-Nano-2512 的 `gradio_api`（上传音频 → ASR 文本 → SRT 生成接口拿时间戳）。需要创空间访问令牌；实现见 `lib/asr_modelscope.py`，API 名称自动发现，可用 `MODELSCOPE_ASR_API` / `MODELSCOPE_SRT_API` 覆盖 | `MODELSCOPE_API_TOKEN=ms-...`，可选 `MODELSCOPE_STUDIO_URL`、`MODELSCOPE_ASR_API`、`MODELSCOPE_SRT_API` |

> 远程部署推荐 `ASR_PROVIDER=siliconflow`（无需下载模型，3.5 分钟视频实测约 40~50 秒完成识别）；`local` 保留为无网络/无 key fallback。`modelscope-studio` 调用器按 gradio_api 协议实现，但未在无 token 环境中实测创空间接口细节；若 API 名称/参数与创空间更新不一致，可按报错用环境变量覆盖或改用其它 provider。

## 运行

```bash
npm start          # 默认 http://127.0.0.1:8787
```

依赖：Node.js ≥ 22（使用内置 `node:sqlite`）、`ffmpeg`、`bin/yt-dlp`（Windows 为 `bin/yt-dlp.exe`）、Python 3 + `faster-whisper`（本地 ASR，装在 venv 中）。零 npm 依赖。

本地运行示例（Linux/macOS）：

```bash
python3 -m venv .venv
.venv/bin/pip install faster-whisper
# 预下载模型（默认 small；直连 HF 不通时用 hf-mirror 或代理）
HF_ENDPOINT=https://hf-mirror.com .venv/bin/python -c "from faster_whisper.utils import download_model; download_model('small', output_dir='data/models/small')"
ASR_PYTHON="$PWD/.venv/bin/python" ASR_MODEL_DIR="$PWD/data/models" npm start
```

Windows 本地运行需把 `ASR_PYTHON` 指向装有 `faster-whisper` 的 `python.exe`（或在 `.env`/服务环境中配置）。

## 配置（环境变量）

| 变量 | 默认值 | 说明 |
|---|---|---|
| `HOST` | `127.0.0.1` | 监听地址。非回环地址且未配置管理员密码时服务会拒绝启动（除非 `ALLOW_INSECURE_NO_AUTH=1`） |
| `PORT` | `8787` | 监听端口 |
| `DATA_DIR` | `./data` | SQLite 数据库与媒体文件目录 |
| `PROXY` | 见下方优先级 | 传给 yt-dlp 的代理；支持逗号分隔多个候选按序故障切换（仅在 bot-check/连接/网络错误时切换，**下载缓慢不会自动切换**）；显式置空字符串则强制直连。远程部署示例：`PROXY=http://192.168.5.65:7890,http://127.0.0.1:7891`（本机 Clash 优先，远程 mihomo 媒体组兜底；本机 Clash 依赖 owner PC 开机） |
| `HTTPS_PROXY` / `HTTP_PROXY` / `ALL_PROXY` | `http://127.0.0.1:7890` | 未设置 `PROXY` 时依次读取（同时识别小写形式），作为 yt-dlp `--proxy`（也支持逗号列表） |
| `YTDLP` | `bin/yt-dlp.exe`（Windows）/ `bin/yt-dlp` | yt-dlp 可执行文件 |
| `YTDLP_COOKIES` | `<DATA_DIR>/cookies.txt`（文件存在才传） | Netscape 格式 cookies 文件；显式置空则禁用；没有文件时不会传 `--cookies` |
| `VIDEO_MAX_HEIGHT` | `360` | yt-dlp 下载清晰度上限；视频文件只用于抽音频（ASR）和抽帧，前端播放走 YouTube iframe。抽帧固定缩放到 640 宽输出 640×360，因此 360p 源与 1080p 源的抽帧尺寸相同，而体积/下载耗时约为 1/10~1/15。格式优先 `bestvideo[height<=N][vcodec^=avc1]+bestaudio[ext=m4a]`，无 avc1 回退 `bestvideo[height<=N]+bestaudio`，该分辨率无视频流时回退 `bestvideo+bestaudio/best`（最高可用流）。需要更小可继续调低到 `240` / `144`（抽帧会被放大变模糊）；下限 144 |
| `FFMPEG` | `ffmpeg` | ffmpeg 可执行文件 |
| `LLM_BASE_URL` / `LLM_API_KEY` / `LLM_MODEL` | 从 `~/.omp/agent/models.yml` 的 `open-design` provider 读取 | OpenAI 兼容的 Chat Completions 接口（直连，不走代理）；用于 ASR 修正、字幕翻译、文稿、测验 |
| `ASR_PROVIDER` | `local` | `siliconflow`（云端，推荐/远程默认）、`local`（本地 faster-whisper）或 `modelscope-studio`（创空间 gradio_api） |
| `ASR_PYTHON` | `python3`（Windows 为 `python`） | 运行 `lib/asr.py` / `lib/asr_modelscope.py` 的 Python 解释器 |
| `ASR_MODEL` | `local` 为 `small`；`siliconflow` 为 `XingChenAGI/XingChenGSR-V1.0` | `siliconflow` 填模型 ID；`local` 填 `tiny`/`base`/`small`/`medium`/`large-v3` 或本地目录/HF repo id |
| `SILICONFLOW_API_KEY` | 空 | `ASR_PROVIDER=siliconflow` 时必填；只写远程 env（chmod 600），不要提交仓库/README |
| `SILICONFLOW_BASE_URL` | `https://api.siliconflow.cn/v1` | SiliconFlow API 基址（可指向兼容端点） |
| `ASR_CHUNK_SEC` | `300` | SiliconFlow 音频切块时长（秒）；每块单独请求并加上精确偏移，规避 50MB/1h 限制并支持进度显示 |
| `ASR_CONCURRENCY` | `2` | SiliconFlow 并发请求块数（1–4） |
| `ASR_MAX_ATTEMPTS` | `3` | 单块请求最多尝试次数（429/5xx/网络错误退避重试） |
| `ASR_API_TIMEOUT_MS` | `600000` | 单块 SiliconFlow 请求超时（毫秒） |
| `ASR_LANG` | 空（自动检测） | 强制识别语言（如 `zh`、`en`）；`auto` 等同留空 |
| `ASR_MODEL_DIR` | `<DATA_DIR>/models` | ASR 模型缓存/下载目录（systemd 下需可写） |
| `ASR_COMPUTE_TYPE` | `int8` | CTranslate2 计算类型（CPU 用 `int8`） |
| `ASR_THREADS` | `0`（自动） | 识别线程数 |
| `ASR_LLM_FIX` | `1` | 是否用 LLM 修正 ASR 识别错误；`0` 关闭 |
| `ASR_LLM_BATCH` | `20` | 每批送 LLM 修正的字幕段数 |
| `MODELSCOPE_API_TOKEN` | 空 | `ASR_PROVIDER=modelscope-studio` 时必填；仅通过子进程环境传递，不写日志/不进命令行 |
| `MODELSCOPE_STUDIO_URL` | `https://gswyhq-glm-asr-nano-2512.api-inference.modelscope.net` | 创空间 gradio_api 基址 |
| `MODELSCOPE_ASR_API` / `MODELSCOPE_SRT_API` | 空（自动发现） | 覆盖创空间 ASR / SRT 生成 API 名称 |
| `ADMIN_PASSWORD_HASH` | 空 | 管理员密码 scrypt 哈希（推荐）。`npm run hash-password -- '你的密码'` 生成，形如 `scrypt$<salt>$<hash>` |
| `ADMIN_PASSWORD` | 空 | 管理员密码明文环境变量（启动时在内存中哈希，不写盘；仅作临时/兼容方式） |
| `COOKIE_SECURE` | `0` | 设为 `1` 时登录 Cookie 加 `Secure`（HTTPS 反向代理场景） |
| `TRUST_PROXY` | `0` | 设为 `1` 时信任 `X-Forwarded-For` / `X-Forwarded-Proto`（仅可信反向代理后使用） |
| `ALLOW_INSECURE_NO_AUTH` | `0` | 显式允许“无密码 + 非本机监听”，不推荐 |

### 代理配置

应用本身只让外部工具（yt-dlp）走代理，代理值通过 `--proxy` 显式传给 yt-dlp：

```bash
# 方式一：标准环境变量
HTTPS_PROXY=http://127.0.0.1:7890 npm start
# 方式二：显式 PROXY（优先于 HTTPS_PROXY；置空 = 直连）
PROXY=socks5://127.0.0.1:1080 npm start
PROXY= npm start            # 强制直连
# 方式三：逗号分隔多候选，按顺序尝试；bot-check/连接错误自动换下一个
PROXY=http://127.0.0.1:7891,http://127.0.0.1:7890 npm start
```

未配置任何代理变量时保留历史默认 `http://127.0.0.1:7890`。注意：只要设置了 `PROXY`（即使是空值）就会覆盖 `HTTPS_PROXY` 等变量；需要走代理时不要同时写 `PROXY=`。LLM 请求由 Node 内置 `fetch` 直连发出，不支持代理；如 LLM 也在受限网络内，请让 `LLM_BASE_URL` 指向可达地址。启动日志会打印实际生效的代理候选（URL 中的凭据以 `***` 脱敏）。

yt-dlp 每次调用（元数据/视频）都会按候选顺序尝试；遇到 `Sign in to confirm you're not a bot`、`LOGIN_REQUIRED`、连接被重置/拒绝、超时、代理隧道失败等可重试错误时，自动切换到下一个候选并重新执行，同时在日志打印脱敏失败原因。非代理类错误（如视频不存在）不会无谓重试。

### Cookies（防 403 / 减少节点风控）

有 cookies 时，普通节点也能通过 YouTube 校验，降低对单一节点的依赖：

1. 在已登录 YouTube 的浏览器中用扩展（如 “Get cookies.txt LOCALLY”）导出 **Netscape 格式** `cookies.txt`。
2. 放到 `$DATA_DIR/cookies.txt`（默认；例如远程 `/var/lib/ytstudy/cookies.txt`），或设置 `YTDLP_COOKIES=/path/to/cookies.txt`。
3. 权限收紧：`chmod 600`，文件属主与运行用户一致（systemd 下 `chown youtube:youtube`）。`cookies.txt` 已在 `.gitignore`，不要提交。

应用只在 cookies 文件真实存在时传 `--cookies <path>`；文件不存在则明确不传（不会报错）。`YTDLP_COOKIES=`（显式置空）可禁用 cookies。cookies 会过期，失效后重新导出并重启任务即可。

### 独立媒体出口（mihomo listener，可选）

mihomo（Clash.Meta 内核）支持在配置中为 ytstudy 单独开一个入站端口并绑定专用策略组，不影响其他流量：

```yaml
proxy-groups:
  # 仅放实测能过 YouTube 校验的节点
  - { name: 媒体解锁, type: fallback, proxies: [🇬🇧英国伦敦01|CTCU|0.1x, 🇬🇧英国伦敦02|CTCU|0.1x] }

listeners:
  - name: ytstudy-media
    type: mixed
    listen: 127.0.0.1
    port: 7891
    proxy: 媒体解锁
```

修改前备份 `config.yaml`，先 `mihomo -t -f <新配置> -d <配置目录>` 校验，再通过 API `PUT /configs?force=true`（body `{"path":"<配置路径>"}`）热加载或重启 mihomo。验证 `curl -x http://127.0.0.1:7891 ...` 可用后，让 ytstudy 使用：

```bash
PROXY=http://127.0.0.1:7891
# 或带故障切换：
PROXY=http://127.0.0.1:7891,http://127.0.0.1:7890
```

如果所用 mihomo 版本不支持 `listeners` / `proxy` 字段，不要强行改内核配置：保留原有代理端口，用上面的多代理候选列表（或单独起一个 mihomo 实例）即可。

### 模型下载与 ASR 依赖安装（Linux）

```bash
sudo mkdir -p /opt/ytstudy-asr
sudo python3 -m venv /opt/ytstudy-asr/venv
sudo /opt/ytstudy-asr/venv/bin/pip install faster-whisper
# 预下载默认模型 small（约 480MB；支持多语言）。HF 直连不通时用 hf-mirror（或经代理）：
HF_ENDPOINT=https://hf-mirror.com /opt/ytstudy-asr/venv/bin/python -c \
  "from faster_whisper.utils import download_model; download_model('small', output_dir='/var/lib/ytstudy/models/small')"
sudo chown -R youtube:youtube /var/lib/ytstudy
# env: ASR_PYTHON=/opt/ytstudy-asr/venv/bin/python  ASR_MODEL=small  ASR_MODEL_DIR=/var/lib/ytstudy/models
```

- 首次使用新模型时若本地缓存不存在，会从 Hugging Face 下载到 `ASR_MODEL_DIR`；建议部署时先预下载（运行时服务账号 `youtube` 在 `ProtectHome=true` 下无法访问用户目录缓存，模型必须放在 `DATA_DIR` 等可写目录）。
- 模型大小/速度参考（16 核 CPU、int8）：`small` 适合日常 3~25 分钟视频；`medium` 更准但约慢 2~3 倍；内存建议预留 2GB 以上。
- 模型选型与语言：`ASR_LANG` 留空自动检测；识别出的语言若为中文（`zh-*`）则跳过翻译，只做 LLM 修正；其他语言翻译成简体中文。

## 管理员密码与安全

- **启用方式**：设置 `ADMIN_PASSWORD_HASH` 或 `ADMIN_PASSWORD` 后启用登录页 `/login`。推荐哈希：

  ```bash
  npm run hash-password -- '你的强密码'
  # 输出 scrypt$... 写入 ADMIN_PASSWORD_HASH
  ```

- **未配置密码时**：默认 `HOST=127.0.0.1`，仅本机可访问，所有页面和接口保持原有的免登录体验；启动日志会明确提示“登录保护: 未启用”。若把 `HOST` 改为非回环地址（如 `0.0.0.0`）而未配置密码，服务**拒绝启动**，除非显式设置 `ALLOW_INSECURE_NO_AUTH=1`。
- **密码存储**：支持 `ADMIN_PASSWORD_HASH`（scrypt 加盐哈希，校验用 `timingSafeEqual`）；明文 `ADMIN_PASSWORD` 仅在进程内存中哈希，不落盘。
- **会话**：登录成功后下发 `yt_session` 随机令牌 Cookie（`HttpOnly; SameSite=Lax; Path=/`，`COOKIE_SECURE=1` 或 HTTPS 请求时自动加 `Secure`）；会话保存在内存，默认 7 天，重启后需重新登录。退出登录 `/api/logout` 销毁会话。
- **登录限流**：同一来源 IP 连续 5 次密码错误锁定 15 分钟（返回 429 + `Retry-After`）。反向代理后请设置 `TRUST_PROXY=1` 才能按真实客户端 IP 计数。
- **鉴权范围**：启用密码后，除 `/login`、`/login.js`、`/style.css`、`/common.js`、`/api/session`、`/api/login`、`/api/logout`、`/healthz` 外，所有页面、`/api/*` 写接口与 `/media/*` 均需登录；未登录 API 返回 401，页面跳转 `/login`。
- **安全响应头**：`X-Content-Type-Options: nosniff`、`X-Frame-Options: DENY`、`Referrer-Policy`、`Permissions-Policy`、CSP（放行 YouTube IFrame 所需域名）、HTTPS 下 `Strict-Transport-Security`。
- **路径与敏感文件**：静态服务仅允许 `public/` 下白名单文件名，不暴露 `data/`、`cookies.txt`、`deploy/` 等；`/media/*` 仅允许媒体目录下的图片扩展名并校验解析后路径不越界。写接口全部为 JSON API，受登录门禁保护。
- **Markdown 预览安全**：笔记渲染器先整体 HTML 转义再生成受限标签，链接仅允许 `http(s)://` 和 `mailto:`，不渲染原始 HTML，避免 XSS。
- **公网部署建议**：不要直接暴露 Node 端口。用 Nginx/Caddy 终止 HTTPS 后反代到 `127.0.0.1:8787`，设置 `TRUST_PROXY=1`、`COOKIE_SECURE=1`，并启用系统防火墙。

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

- 检查进程存活（能响应即端口在监听）、SQLite（`SELECT 1`）、媒体目录可写、`YTDLP` 可执行（`--version`）、`FFMPEG` 可执行（`-version`，结果缓存 60 秒）。ASR 外部 API / Python 依赖与模型不在此探测，任务执行时会明确报错。
- 全部正常返回 `200`，任一失败返回 `503`；JSON 含 `ok`、`uptimeSec`、`checks`、`proxy.configured`、`auth.enabled`、`queue`（运行中/排队数量）。不返回密码、代理地址等敏感信息。

```bash
curl -fsS http://127.0.0.1:8787/healthz
```

## Linux systemd 部署

仓库提供 `deploy/youtube.service` 与 `deploy/youtube.env.example`。

```bash
# 1. 安装程序与依赖（示例路径 /opt/youtube，数据 /var/lib/ytstudy）
sudo useradd --system --home /var/lib/ytstudy --shell /usr/sbin/nologin youtube
sudo mkdir -p /opt/youtube /var/lib/ytstudy /etc/ytstudy
sudo rsync -a --exclude data --exclude node_modules --exclude cookies.txt --exclude .venv ./ /opt/youtube/
sudo chown -R root:root /opt/youtube
sudo chown -R youtube:youtube /var/lib/ytstudy
# Linux 版 yt-dlp（仓库只带 Windows 版 bin/yt-dlp.exe，Linux 需自行下载）
sudo curl -L -o /opt/youtube/bin/yt-dlp https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp_linux
sudo chmod 755 /opt/youtube/bin/yt-dlp
sudo apt install -y ffmpeg   # 或使用发行版已有 /usr/bin/ffmpeg
# node 不能位于 /home 下（unit 带 ProtectHome=true，nvm 安装的 /home/<user>/.nvm/... 在服务命名空间内不可见）
# 例如：sudo install -m 755 "$(which node)" /usr/local/bin/node 并让 ExecStart 指向 /usr/local/bin/node
# （有 LLM 配置需要读 ~/.omp 时可在 env 里显式写 LLM_*，unit 带 ProtectHome=true）

# 1b. 安装本地 ASR 依赖与模型（放在 /opt/ytstudy-asr，避免被部署 rsync 覆盖）
sudo python3 -m venv /opt/ytstudy-asr/venv
sudo /opt/ytstudy-asr/venv/bin/pip install faster-whisper
# 预下载模型到可写数据目录（HF 直连不通时用 hf-mirror 或经代理；模型放 /var/lib/ytstudy/models）
HF_ENDPOINT=https://hf-mirror.com /opt/ytstudy-asr/venv/bin/python -c \
  "from faster_whisper.utils import download_model; download_model('small', output_dir='/var/lib/ytstudy/models/small')"
sudo chown -R youtube:youtube /var/lib/ytstudy

# 2. 配置环境变量
sudo cp deploy/youtube.env.example /etc/ytstudy/youtube.env
sudo chmod 600 /etc/ytstudy/youtube.env
sudoedit /etc/ytstudy/youtube.env   # 填 ADMIN_PASSWORD_HASH、LLM_*、代理等；局域网访问把 HOST 改为 0.0.0.0
# 远程采用 SiliconFlow ASR 时在 env 中配置（key 只写 env，勿提交仓库）：
#   ASR_PROVIDER=siliconflow
#   SILICONFLOW_API_KEY=<你的 SiliconFlow API Key>
#   SILICONFLOW_BASE_URL=https://api.siliconflow.cn/v1
#   ASR_MODEL=XingChenAGI/XingChenGSR-V1.0
# 若改用本地离线 ASR：ASR_PROVIDER=local + 上方 venv/模型 + ASR_PYTHON/ASR_MODEL/ASR_MODEL_DIR

# 3. 安装并启动
# 确认端口未被占用：ss -ltnp | grep :8787
sudo cp deploy/youtube.service /etc/systemd/system/youtube.service
# 如 node 路径不是 /usr/bin/node，修改 ExecStart（必须使用 ProtectHome 可见的路径，如 /usr/local/bin/node）
sudo systemctl daemon-reload
sudo systemctl enable --now youtube.service
sudo systemctl status youtube.service

# 4. 日志与自检
journalctl -u youtube.service -f
curl -fsS http://127.0.0.1:8787/healthz
```

systemd 注意：`ProtectSystem=strict` + `ProtectHome=true` 下，ASR venv 放在 `/opt`（只读可用），模型目录与媒体目录必须位于 `DATA_DIR`（unit 的 `ReadWritePaths`）；若模型不在 `ASR_MODEL_DIR`，子进程无法写入缓存。`ASR_PYTHON` 需使用绝对路径（如 `/opt/ytstudy-asr/venv/bin/python`），且 `youtube` 用户需能执行该解释器与读取模型文件。

Unit 关键项：`User=youtube`、`WorkingDirectory=/opt/youtube`、`EnvironmentFile=/etc/ytstudy/youtube.env`、`Restart=on-failure`、`RestartSec=5`。另带 `ProtectSystem=strict` 等加固，`DATA_DIR` 对应目录必须出现在 `ReadWritePaths` 中。进程异常退出由 systemd 自动拉起；可再配外部定时探测：

```bash
# /etc/systemd/system/ytstudy-health.service + .timer，或 cron
curl -fsS --max-time 5 http://127.0.0.1:8787/healthz >/dev/null || sudo systemctl restart youtube.service
```

## 使用注意

- 不再依赖 YouTube 字幕：任何有音轨的视频都可以通过 ASR 生成字幕（远程默认 SiliconFlow `XingChenAGI/XingChenGSR-V1.0`；本地 `faster-whisper` 作为离线 fallback）；ASR 识别质量取决于模型与音质，`ASR_LLM_FIX=1` 会用 LLM 修正错字/标点但保持原语言，不会翻译。SiliconFlow 的 `verbose_json` 分段 `text` 常已是中文译文（`raw_text/refined_text` 保留原文），此时跳过 LLM 翻译；若返回非中文则仍由 LLM 翻译为简体中文。
- 若 YouTube 判定节点需要登录验证：优先配置 cookies（`$DATA_DIR/cookies.txt` 或 `YTDLP_COOKIES`），或使用多代理候选（`PROXY=proxyA,proxyB`）与独立媒体出口（见上文 mihomo listener）；仍失败时任务会报错并保留视频/字幕进度，可点「重试」。
- 服务端顺序执行任务（一次一个），避免并发触发 YouTube 风控；生成期间刷新/重新打开页面会自动接着显示进度。
- 任务列表/学习页可「停止」生成：运行中的任务会终止 yt-dlp/ffmpeg/Python ASR 子进程与 LLM 请求，状态变为「已取消」，可随时重试；删除运行中任务同样会先终止后台管线。
- 服务重启时，正在运行的任务会标记为中断，可点「重试」重新生成。
- 任务会在媒体目录生成 `video.mp4`（≤`VIDEO_MAX_HEIGHT`，默认 360p，仅用于抽音频与抽帧）、`audio.wav`（16k mono）、`meta.json`；SiliconFlow 还会生成 `asr-chunk-*.mp3` 分块。重试会复用已下载视频，仅重跑音频/识别阶段。
- SiliconFlow ASR 失败时任务会保留已下载视频并显示错误（如 401/403 key 无效、429 限流重试耗尽、超限）；修正 env 后点「重试」即可，无需重新下载。
