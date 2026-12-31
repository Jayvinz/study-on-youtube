# 参与贡献

感谢对本项目的关注！欢迎提交 Issue 和 Pull Request。

## 开发环境

- Go ≥ 1.25（`go.mod` 声明）
- 可选：`ffmpeg`、`yt-dlp`（含 `yt-dlp-ejs`）、JS 运行时（`bun` / `deno` / Node ≥ 23.5）、Rust ≥ 1.85（构建本地 ASR `tools/tinyasr-cli`），
  用于在本地跑通完整任务管线
- 可选：Node.js（仅用于前端 `public/*.js` 语法检查）、Python 3（仅用于 `lib/asr_modelscope.py` 语法检查）

## 本地构建与测试

```bash
gofmt -l .                      # 应无输出
go vet ./...
go test -count=1 ./...
CGO_ENABLED=0 go build -o ytstudy .
./ytstudy version
```

前端、Python 脚本与本地 ASR 命令行（Rust）的检查：

```bash
for f in public/*.js; do node --check "$f"; done
python3 -m py_compile lib/asr_modelscope.py
(cd tools/tinyasr-cli && cargo test --locked && cargo build --release --locked)
```

CI（`.github/workflows/ci.yml`） 会在 push 与 Pull Request 时执行以上检查（含 `go test -race`、Linux 纯 Go 构建与 `tinyasr-cli` 测试/构建）。

## 提交 Pull Request

1. 从最新的 `main` 创建分支，例如 `fix/xxx`、`feat/xxx`。
2. 修改代码并补充/更新对应的单元测试；涉及接口或配置的改动请同步更新 README 与 `deploy/youtube.env.example`。
3. 提交前确保 `gofmt`、`go vet`、`go test ./...` 全部通过；提交信息保持简洁明了（说明"做了什么、为什么"）。
4. 创建 PR，说明改动内容、验证方式与可能的影响；等 CI 通过后合并。

## 报告问题

- 请提供版本（`./ytstudy version` 或 release 标签）、运行环境（OS、部署方式）、复现步骤与相关日志（注意脱敏）。
- **不要**在 Issue / PR 中粘贴 `cookies.txt`、API Key、管理员密码哈希或真实 `.env` 内容。
- 安全漏洞请按 [SECURITY.md](SECURITY.md) 私下报告。

## 代码约定

- 后端为纯 Go（无 CGO），保持依赖精简；平台相关逻辑放在 `internal/executil` 并用构建标签区分。
- 本地 ASR 由 `tools/tinyasr-cli`（Rust，TinyASR 源码内置于 `third_party/tinyasr`，零第三方依赖）提供，Go 端通过子进程调用并解析其 JSON 输出；升级 TinyASR 时同步更新 `third_party/tinyasr` 与 `UPSTREAM.txt`。
- 前端为原生 ES Module（无构建步骤），所有动态文本必须经 `esc()` 或 `textContent` 输出，避免 XSS。
- 保持旧 SQLite 表结构与 HTTP 接口兼容，数据库升级采用"打开时自动迁移"的方式。
- 代码注释与界面文案以简体中文为主。
