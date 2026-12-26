# 安全策略

## 报告安全问题

如果你发现本项目的安全漏洞，请**不要**通过公开 Issue 披露。请使用 GitHub 仓库的
[私密漏洞报告（Security Advisory）](https://github.com/Jayvinz/study-on-youtube/security/advisories/new) 提交，
并尽量说明：

- 受影响的版本或提交
- 复现步骤 / 概念验证
- 可能的影响与修复建议

报告后会在合理时间内确认并评估，修复发布前请对细节保密。

## 支持版本

当前仅维护最新发布版本（`main` 分支与最新 tag，如 `v0.9.x`）。旧版本不单独提供安全补丁。

## 安全设计概要

- **默认开启登录保护**：首次启动使用默认账号 `admin` / 默认密码 `123abc`，首次登录后强制完成一次性的账号密码设置；
  新凭据以 scrypt 加盐哈希保存在 SQLite `settings` 表，默认密码随即失效。
- **会话**：登录成功后下发 `yt_session` 随机令牌 Cookie（`HttpOnly; SameSite=Lax; Path=/`，HTTPS/`COOKIE_SECURE=1` 时加 `Secure`）；
  会话只存于内存，重启失效；修改凭据后注销其他会话。
- **登录限流**：同一来源 IP 连续 5 次失败锁定 15 分钟（429 + `Retry-After`）。
- **安全响应头**：CSP、`X-Content-Type-Options`、`X-Frame-Options`、`Referrer-Policy`、`Permissions-Policy`，HTTPS 下 HSTS。
- **静态与媒体访问**：`public/` 按固定文件白名单提供；`/media/*` 仅允许图片扩展名并校验路径不越界；
  `data/`、`cookies.txt`、`.env` 等不会通过 HTTP 暴露。
- **子进程与密钥**：`SILICONFLOW_API_KEY`、`LLM_API_KEY`、`MODELSCOPE_API_TOKEN` 等只从环境变量读取，
  不写入日志；ModelScope token 仅通过子进程环境传递，不出现在命令行参数中。
- **本地 Markdown 渲染**：先整体 HTML 转义再生成受限标签，仅允许 `http(s)://` 与 `mailto:` 链接。

## 部署方注意事项

- **不要提交真实凭据**：`cookies.txt`、`.env`、`/etc/ytstudy/youtube.env`、API Key、数据库文件已在 `.gitignore` 中，
  请勿通过 Issue / PR 或截图泄露。
- **公网部署**：不要直接暴露服务端口。使用 Nginx/Caddy 终止 HTTPS 后反代到 `127.0.0.1:8787`，
  设置 `TRUST_PROXY=1`、`COOKIE_SECURE=1`，并通过防火墙限制来源。
- **首次登录后立即设置强密码**，不要把 `ALLOW_INSECURE_NO_AUTH=1` 用于任何可被他人访问的环境。
- **cookies.txt 等同于 YouTube 登录凭据**，只保存在服务器数据目录（权限 600），丢失后请及时在浏览器退出对应会话。

## 已知边界

- 本项目面向个人/小范围使用：单管理员账号，无用户体系与权限分级；会话与限流计数保存在进程内存中。
- 服务会以自身用户身份运行 `yt-dlp`、`ffmpeg` 与 Python ASR 子进程；这些子进程继承服务进程的环境变量
  （包含配置的密钥）。请以低权限专用用户运行服务（参考 `deploy/youtube.service` 的加固配置）。
