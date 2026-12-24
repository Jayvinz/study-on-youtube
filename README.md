# YT 精学

个人 YouTube 精学站点：输入视频链接后自动在服务端完成

- 获取视频信息与章节
- 获取字幕（优先中文；没有中文时把英文字幕用 LLM 翻译成中文）
- 下载 360p 视频并按预习文稿章节抽帧
- 生成带图中文预习文稿（含要点、术语、思考题）
- 生成 6 道中文单选测验题及解析

学习页内嵌 YouTube IFrame Player 播放器做播放/跳转，字幕、文稿、抽帧全部来自服务端 yt-dlp 管线；笔记支持 Markdown 实时预览并自动保存，可插入当前时间戳；支持宽屏/全屏切换；运行中的任务可随时停止（取消）或删除。

## 运行

```bash
npm start          # 默认 http://127.0.0.1:8787
```

依赖：Node.js ≥ 22（使用内置 `node:sqlite`）、`ffmpeg`、`bin/yt-dlp`（Windows 为 `bin/yt-dlp.exe`）。零 npm 依赖。

## 配置（环境变量）

| 变量 | 默认值 | 说明 |
|---|---|---|
| `HOST` | `127.0.0.1` | 监听地址。非回环地址且未配置管理员密码时服务会拒绝启动（除非 `ALLOW_INSECURE_NO_AUTH=1`） |
| `PORT` | `8787` | 监听端口 |
| `DATA_DIR` | `./data` | SQLite 数据库与媒体文件目录 |
| `PROXY` | 见下方优先级 | 传给 yt-dlp 的代理；显式置空字符串则强制直连 |
| `HTTPS_PROXY` / `HTTP_PROXY` / `ALL_PROXY` | `http://127.0.0.1:7890` | 未设置 `PROXY` 时依次读取（同时识别小写形式），作为 yt-dlp `--proxy` |
| `YTDLP` | `bin/yt-dlp.exe`（Windows）/ `bin/yt-dlp` | yt-dlp 可执行文件 |
| `FFMPEG` | `ffmpeg` | ffmpeg 可执行文件 |
| `LLM_BASE_URL` / `LLM_API_KEY` / `LLM_MODEL` | 从 `~/.omp/agent/models.yml` 的 `open-design` provider 读取 | OpenAI 兼容的 Chat Completions 接口（直连，不走代理） |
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
```

未配置任何代理变量时保留历史默认 `http://127.0.0.1:7890`。注意：只要设置了 `PROXY`（即使是空值）就会覆盖 `HTTPS_PROXY` 等变量；需要走代理时不要同时写 `PROXY=`。LLM 请求由 Node 内置 `fetch` 直连发出，不支持代理；如 LLM 也在受限网络内，请让 `LLM_BASE_URL` 指向可达地址。启动日志会打印实际生效的代理（URL 中的凭据以 `***` 脱敏）。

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

- 检查进程存活（能响应即端口在监听）、SQLite（`SELECT 1`）、媒体目录可写、`YTDLP` 可执行（`--version`）、`FFMPEG` 可执行（`-version`，结果缓存 60 秒）。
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
sudo rsync -a --exclude data --exclude node_modules --exclude cookies.txt ./ /opt/youtube/
sudo chown -R root:root /opt/youtube
sudo chown -R youtube:youtube /var/lib/ytstudy
# Linux 版 yt-dlp（仓库只带 Windows 版 bin/yt-dlp.exe，Linux 需自行下载）
sudo curl -L -o /opt/youtube/bin/yt-dlp https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp_linux
sudo chmod 755 /opt/youtube/bin/yt-dlp
sudo apt install -y ffmpeg   # 或使用发行版已有 /usr/bin/ffmpeg
# node 不能位于 /home 下（unit 带 ProtectHome=true，nvm 安装的 /home/<user>/.nvm/... 在服务命名空间内不可见）
# 例如：sudo install -m 755 "$(which node)" /usr/local/bin/node 并让 ExecStart 指向 /usr/local/bin/node
# （有 LLM 配置需要读 ~/.omp 时可在 env 里显式写 LLM_*，unit 带 ProtectHome=true）

# 2. 配置环境变量
sudo cp deploy/youtube.env.example /etc/ytstudy/youtube.env
sudo chmod 600 /etc/ytstudy/youtube.env
sudoedit /etc/ytstudy/youtube.env   # 填 ADMIN_PASSWORD_HASH、LLM_*、代理等；局域网访问把 HOST 改为 0.0.0.0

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

Unit 关键项：`User=youtube`、`WorkingDirectory=/opt/youtube`、`EnvironmentFile=/etc/ytstudy/youtube.env`、`Restart=on-failure`、`RestartSec=5`。另带 `ProtectSystem=strict` 等加固，`DATA_DIR` 对应目录必须出现在 `ReadWritePaths` 中。进程异常退出由 systemd 自动拉起；可再配外部定时探测：

```bash
# /etc/systemd/system/ytstudy-health.service + .timer，或 cron
curl -fsS --max-time 5 http://127.0.0.1:8787/healthz >/dev/null || sudo systemctl restart youtube.service
```

## 使用注意

- 代理需要让 YouTube 走可用节点。本机 Clash Verge（控制器走命名管道 `\\.\pipe\verge-mihomo`）中「🎬媒体解锁」分组应指向可用节点（已验证 `🇺🇸美国洛杉矶08-0.1倍`）。节点被 YouTube 风控时任务会报错并提示切换节点，切好后点「重试」即可。
- 视频必须有字幕（人工或自动）才能生成文稿；没有字幕的视频会报错。
- 服务端顺序执行任务（一次一个），避免并发触发 YouTube 风控；生成期间刷新/重新打开页面会自动接着显示进度。
- 任务列表/学习页可「停止」生成：运行中的任务会终止 yt-dlp/ffmpeg 子进程与 LLM 请求，状态变为「已取消」，可随时重试；删除运行中任务同样会先终止后台管线。
- 服务重启时，正在运行的任务会标记为中断，可点「重试」重新生成。
