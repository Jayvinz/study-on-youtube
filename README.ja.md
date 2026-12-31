# Study on YouTube

[![CI](https://github.com/Jayvinz/study-on-youtube/actions/workflows/ci.yml/badge.svg)](https://github.com/Jayvinz/study-on-youtube/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/Jayvinz/study-on-youtube)](https://github.com/Jayvinz/study-on-youtube/releases)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

**言語 / Languages:** [简体中文](README.zh.md) | [English](README.md) | 日本語 | [한국어](README.ko.md) | [العربية](README.ar.md) | [Русский](README.ru.md) | [ไทย](README.th.md) | [Bahasa Indonesia](README.id.md)

YouTube の動画を「予習・クイズ・メモ」ができる個人用学習ワークベンチに変えるツールです。動画リンクを貼ると、サーバー側で自動的に以下を実行します。

- yt-dlp（cookies + JS ランタイム）で動画情報（タイトル、長さ、チャプター、サムネイル）と最適な音声トラックを取得
- **音声のみ**（m4a 優先）をダウンロード（動画ファイルは取得しない）し、ffmpeg で 16kHz モノラル WAV に変換
- 音声認識（ASR）でタイムスタンプ付きセグメントを生成：既定はローカル TinyASR（失敗時はクラウド SiliconFlow の Qwen3-ASR に自動フォールバック）。実験的な ModelScope Studio 呼び出しも同梱
- LLM で認識誤り・同音異義語・句読点を校正（無効化可能）。音声言語が**主言語**と異なる場合は LLM で主言語へ翻訳
- 主言語で「予習ノート」（チャプター、要点、用語、考えるべき問い。テキストのみでフレーム抽出なし）を生成
- 主言語で 6 問の単一選択クイズと解説を生成

YouTube 標準の字幕には依存しません。学習ページは YouTube IFrame Player を埋め込み、字幕とノートはサーバーのパイプラインから提供されます。メモは Markdown リアルタイムプレビューと自動保存に対応し、現在の再生時間の挿入、ワイド表示・全画面表示も可能です。実行中のタスクは停止（キャンセル）・削除でき、一覧はページネーション（1 ページ 20 件）とお気に入り（☆/★、SQLite に保存、旧 DB は自動移行）に対応します。

## 主言語と UI（8 言語）

**主言語**（翻訳先、予習ノート、クイズの言語、画面の既定表示言語）は**既定で中国語**で、設定ページまたは環境変数 `PRIMARY_LANGUAGE` で変更できます。UI 文言とプロジェクト文書も 8 言語に対応し、ライト / ダーク / システムの外観モードを備えます。

| コード | 言語 | 文字方向 |
|---|---|---|
| `zh`（既定） | 中文 | LTR |
| `en` | English | LTR |
| `ja` | 日本語 | LTR |
| `ko` | 한국어 | LTR |
| `ar` | العربية | **RTL** |
| `ru` | Русский | LTR |
| `th` | ไทย | LTR |
| `id` | Bahasa Indonesia | LTR |

- **主言語（コンテンツ言語）**：`PRIMARY_LANGUAGE`（既定 `zh`）が初期値。管理者は `/settings` でいつでも変更でき、SQLite の `settings` テーブルに保存されて即時反映されます（DB が環境変数より優先。API は `POST /api/settings/language`、本文 `{"primaryLanguage":"ja"}`、空文字で環境変数の既定値に戻る）。新しいタスクは現在の主言語で生成され、実行中のタスクは開始時の主言語に固定されます。既存タスクは変更されず、「再試行」で現在の主言語により再生成されます。`/api/session` と `/healthz` は `primaryLanguage` と対応言語一覧を返します。
- **表示言語**：既定は主言語に追従。全ページ右上の言語セレクタ（8 言語、各言語の自称で表示）で切り替えられ、ブラウザの `localStorage` に保存されます。切替は UI 文言のみに影響し、コンテンツの主言語は変わりません。アラビア語選択時はレイアウトが右から左（RTL）になります。
- **外観モード**：全ページ右上で「システムに従う / ライト / ダーク」を切り替え可能。`localStorage` に保存され初回描画から適用されます。システム追従時は OS の配色変更に即時対応します。
- **ドキュメント**：本書は 8 言語版を提供しています（上部の言語リンク参照）。`deploy/youtube.env.example` に `PRIMARY_LANGUAGE` を含みます。

## スクリーンショット

いずれも実際に稼働中のサービスで撮影した、実タスクと実生成コンテンツの画面です。

**ホーム：リンクを貼るだけで学習開始**

![ホーム：YouTube リンクを貼って学習を開始。カードにサムネイル・タイトル・チャンネル・長さ・状態を表示し、お気に入りと右上の言語・外観切替に対応](docs/screenshots/01-home.jpg)

YouTube リンクを貼って「学習を開始」を押すと、サーバーが認識・校正・翻訳・コンテンツ生成を自動で行います。カードにはサムネイル・タイトル・チャンネル・長さ・状態を表示し、ページネーションと ☆/★ お気に入りに対応。右上でいつでも表示言語と外観モードを切り替えられます。

**学習ページ：動画・予習ノート・メモを同じ画面に**

![学習ページ：左に YouTube プレーヤー、右に予習ノートと字幕/クイズタブ、下に自動保存の Markdown メモ](docs/screenshots/02-study.jpg)

**字幕：タイムスタンプ付きの対訳字幕**

![字幕：主言語・原文・対訳の 3 モード切替とタイムスタンプ付きセグメント。クリックで該当箇所へ移動](docs/screenshots/03-subtitles.jpg)

**クイズ：学んだ内容をすぐ確認**

![クイズ：動画内容から自動生成された主言語の単一選択問題と選択肢](docs/screenshots/04-quiz.jpg)

**多言語 UI：8 言語をワンクリックで切替**

![英語表示のホーム：ナビゲーション・ボタン・状態文言が英語になり、実タスク一覧はそのまま](docs/screenshots/05-english.jpg)

右上のセレクターで UI 言語を 8 言語（中文 / English / 日本語 / 한국어 / العربية / Русский / ไทย / Bahasa Indonesia、既定は主言語に追従）から選べます。切替は現在のブラウザーの UI 文言のみに影響し、コンテンツの主言語は変わりません。アラビア語を選ぶと右から左（RTL）レイアウトに切り替わります。

**外観モード：ライト / ダーク / システム追従**

![アラビア語＋ダークモードのホーム：右から左レイアウトと暗色配色](docs/screenshots/06-arabic-dark.jpg)

右上で「システムに従う / ライト / ダーク」を切替可能。初回描画から適用され、システム追従時は OS の配色変更に即時対応します。図はアラビア語＋ダークモード（RTL レイアウト）。

**設定：グローバルな主言語を構成**

![設定ページ：主言語のドロップダウンに 8 言語と現在の有効言語を表示](docs/screenshots/07-settings.jpg)

管理者は「設定」ページで主言語（新しいタスクの翻訳・予習ノート・クイズの言語、および既定の表示言語）を変更できます。保存すると SQLite に書き込まれ即時反映され、既存タスクの内容は変更されません。
## 字幕パイプライン（ASR）

```
yt-dlp メタデータ/チャプター/サムネイル（cookies + JS ランタイムで n-challenge 対応）
  → yt-dlp は最適な音声のみ取得 audio-src.m4a（動画は取得しない）
  → ffmpeg で 16kHz モノラル WAV に変換
  → ASR（既定はローカル TinyASR 優先、失敗時はクラウド SiliconFlow Qwen3-ASR にフォールバック、modelscope-studio は実験的）
  → LLM 校正（ASR_LLM_FIX=1、検証失敗バッチは ASR 原文を保持）
  → 主言語へ LLM 翻訳（音声言語と主言語が同じ場合はスキップ）
  → 予習ノート（テキスト）→ クイズ
```

yt-dlp では cookies（Netscape 形式の `cookies.txt` を `$DATA_DIR/cookies.txt` または `YTDLP_COOKIES` に配置）、JS ランタイム（`bun`/`deno`/node ≥23.5、または `YTDLP_JS_RUNTIME`）、`yt-dlp-ejs` が必要です。cookies は Web UI の `/cookies` からドラッグ＆ドロップで更新でき、検証後に権限 600 でアトミック書き込みされ、再起動不要で反映されます（cookie の値は表示されません）。

ASR プロバイダー（`ASR_PROVIDER`、既定は `local`）：

- `local`（既定）: [TinyASR](https://github.com/dkaraush/tinyasr) によるオフライン CPU 認識。Rust ヘルパー `tinyasr-cli`（`tools/tinyasr-cli`、ソースは `third_party/tinyasr` に同梱）と言語パック（約 30–38 MB、75 言語）を使用。失敗時はクラウド SiliconFlow（`ASR_CLOUD_FALLBACK=1`、既定で有効、既定モデル `Qwen/Qwen3-ASR-1.7B`）へ自動フォールバック。
- `siliconflow`: `ASR_CHUNK_SEC`（既定 120 秒）ごとに分割してクラウド認識。既定モデル `Qwen/Qwen3-ASR-1.7B`（多言語対応、`XingChenAGI/Xing-Audio4.0-ASR-Preview` は英語専用）。失敗時は `ASR_LOCAL_FALLBACK=1` でローカル TinyASR へフォールバック。
- `modelscope-studio`（実験的）: ModelScope Studio GLM-ASR-Nano-2512 の gradio API を呼び出す。`MODELSCOPE_API_TOKEN` が必要（`lib/asr_modelscope.py`）。

学習ページの字幕モードは**主言語 / 原文 / 対訳**（既定は対訳）。セグメント形式は `{ start, end, text, orig }` で、`orig` は翻訳が行われた場合のみ保存されます（原文がない場合は「原文」ボタンが無効になります）。

## 実行

サーバーは Go 実装（`main.go` + `internal/`）です。直接の Go 依存は 2 つだけ（`modernc.org/sqlite` の純 Go SQLite ドライバー、`golang.org/x/crypto/scrypt`）で、CGO も Node ランタイムも不要です。フロントエンド `public/` はビルド不要のネイティブ ES Module です。Linux / macOS / Windows のビルド済みバイナリは [Releases](https://github.com/Jayvinz/study-on-youtube/releases) にあります（`checksums.txt` 付き）。

```bash
go build -o ytstudy .              # Windows では ytstudy.exe。リリースビルドは -ldflags "-X main.version=v0.12.0"
./ytstudy                          # 既定 http://127.0.0.1:8787
./ytstudy version                  # バージョン表示
./ytstudy reset-auth               # 保存済み管理者認証情報を削除（次回起動で初期認証情報に戻る）
./ytstudy hash-password 'secret'   # ADMIN_PASSWORD_HASH を生成（環境変数で初期パスワード指定する場合）
./ytstudy retry-task <taskId>      # CLI からタスクを再試行（運用向け）
go test ./...                      # テスト実行
```

必要な環境：Go ≥ 1.25。実行時ツール：`ffmpeg`、`yt-dlp`（＋ `pip install yt-dlp-ejs`）、`bun` または `deno`。ローカル ASR には `tinyasr-cli`（Rust ≥ 1.85 で `tools/tinyasr-cli` を `cargo build --release --locked`、または Releases の Linux 版を取得）が必要です。

初回起動後は既定ユーザー名 `admin` / 既定パスワード `123abc` でログインします。初回ログイン時には新しいユーザー名とパスワードの一度きりの設定が必須で、完了すると既定パスワードは即座に無効になります（認証情報は scrypt ハッシュとして SQLite の `settings` テーブルに保存）。

## 主な設定（環境変数）

| 変数 | 既定値 | 説明 |
|---|---|---|
| `HOST` / `PORT` | `127.0.0.1` / `8787` | 待ち受けアドレスとポート（既定でログイン保護有効） |
| `DATA_DIR` | `./data` | SQLite DB、メディア、cookies、モデル |
| `PRIMARY_LANGUAGE` | `zh` | 主言語：翻訳先、予習ノート・クイズの言語、表示言語の初期値。`zh` / `en` / `ja` / `ko` / `ar` / `ru` / `th` / `id`。不正値は `zh` にフォールバック。設定ページの値が優先 |
| `PROXY` / `HTTPS_PROXY` | `http://127.0.0.1:7890` | yt-dlp 用プロキシ（カンマ区切りで複数候補・自動切替、`PROXY=` で直結強制） |
| `YTDLP` / `FFMPEG` | `yt-dlp` / `ffmpeg` | 実行ファイルパス |
| `YTDLP_COOKIES` | `$DATA_DIR/cookies.txt` | Netscape 形式 cookies ファイル（存在する場合のみ渡す） |
| `YTDLP_JS_RUNTIME` | 自動検出 `bun` → `deno` → `node`(≥23.5) | yt-dlp の JS ランタイム |
| `LLM_BASE_URL` / `LLM_API_KEY` / `LLM_MODEL` | `~/.omp/agent/models.yml` にフォールバック | OpenAI 互換 Chat Completions（校正・翻訳・ノート・クイズ） |
| `ASR_PROVIDER` | `local` | `local` / `siliconflow` / `modelscope-studio` |
| `ASR_CLOUD_FALLBACK` | `1` | `ASR_PROVIDER=local` でローカル失敗時にクラウド SiliconFlow（Qwen3-ASR）へフォールバック |
| `ASR_LOCAL_FALLBACK` | `1` | `ASR_PROVIDER=siliconflow` でクラウド ASR 失敗時にローカル TinyASR へフォールバック |
| `SILICONFLOW_API_KEY` | — | クラウド ASR（ローカル失敗時のフォールバック / `ASR_PROVIDER=siliconflow`）に必要。サーバーの env ファイルのみに記載 |
| `SILICONFLOW_ASR_MODEL` | `Qwen/Qwen3-ASR-1.7B` | クラウド ASR モデル（`XingChenAGI/Xing-Audio4.0-ASR-Preview` は英語専用） |
| `ASR_BIN` / `ASR_MODEL` / `ASR_MODEL_DIR` | `bin/tinyasr-cli`（存在時）/ `zh,en-ru-uk` / `$DATA_DIR/models` | ローカル TinyASR 設定 |
| `ASR_LLM_FIX` / `ASR_LLM_BATCH` / `LLM_CONCURRENCY` | `1` / `20` / `2` | LLM 校正と並列度 |
| `ADMIN_PASSWORD_HASH` / `ADMIN_PASSWORD` | 空 | 設定前の任意の初期管理者パスワード（DB に認証情報がない場合のみ有効） |
| `COOKIE_SECURE` / `TRUST_PROXY` / `ALLOW_INSECURE_NO_AUTH` | `0` | HTTPS Cookie / リバースプロキシ信頼 / ログイン無効化（ローカル検証用のみ） |

分割長・タイムアウト・ModelScope オプションなど全変数は[中国語 README](README.zh.md#配置环境变量)を参照してください。

## セキュリティ

- 既定でログイン保護が有効。初期 `admin` / `123abc` は初回ログイン時に一度だけ変更必須。セッションはメモリ内の `yt_session` Cookie（`HttpOnly; SameSite=Lax`）、同一 IP で 5 回失敗すると 15 分ロック。
- セキュリティヘッダー：CSP、`X-Frame-Options: DENY`、`nosniff`、`Referrer-Policy`、`Permissions-Policy`、HTTPS 時 HSTS。
- 静的ファイルは固定ホワイトリスト、`/media/*` はメディアディレクトリ内の画像拡張子のみ、JSON API は認証必須。
- Markdown メモは全体をエスケープした上で限定タグのみ生成（生 HTML 不可、リンクは `http(s)` / `mailto` のみ）。
- `cookies.txt`、`.env`、API キー、DB ファイルをコミットしないでください。公開環境では HTTPS リバースプロキシの背後に置き `TRUST_PROXY=1`、`COOKIE_SECURE=1` を設定してください。
- 脆弱性は [SECURITY.md](SECURITY.md) に従い非公開で報告してください。

## Linux systemd デプロイ（概要）

1. `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o ytstudy .`（または Release バイナリを利用）。
2. `/opt/youtube` に配置（データは `/var/lib/ytstudy`）。`ffmpeg`、`yt-dlp` + `yt-dlp-ejs`、`bun`（または `deno`）をインストールし、ローカル ASR 用の `tinyasr-cli` を `/opt/youtube/bin/tinyasr-cli` に配置（Releases の Linux 版を使用可）。
3. `deploy/youtube.env.example` を `/etc/ytstudy/youtube.env` にコピー（chmod 600）し、`LLM_*`、`SILICONFLOW_API_KEY`、プロキシ、必要なら `PRIMARY_LANGUAGE` を記入。
4. エクスポートした `cookies.txt` を `/var/lib/ytstudy/cookies.txt` に配置（chmod 600、所有者 `youtube`）。
5. `deploy/youtube.service` を `/etc/systemd/system/youtube.service` に配置し、`systemctl daemon-reload && systemctl enable --now youtube.service`。
6. ヘルスチェック：`curl -fsS http://127.0.0.1:8787/healthz`（正常なら 200、異常なら 503。`primaryLanguage`、`auth`、`queue`、実行ファイル確認を含む）。

詳細な手順、Nginx リバースプロキシ例、モデルダウンロード、トラブルシューティングは[中国語 README](README.zh.md)を参照してください。

## 開発とテスト

```bash
gofmt -l .                                  # 出力なしであること
go vet ./...
go test -count=1 ./...                      # バックエンドの単体・結合テスト
CGO_ENABLED=0 go build -o ytstudy .         # 純 Go ビルド（クロスコンパイル可）
for f in public/*.js; do node --check "$f"; done
python3 -m py_compile lib/asr.py lib/asr_modelscope.py
```

CI（`.github/workflows/ci.yml`）は push / PR 時に gofmt、go vet、`go test -race`、純 Go ビルド、スクリプト構文チェックを実行します。`v*` タグの push で `.github/workflows/release.yml` が Linux / macOS / Windows バイナリをビルドし GitHub Release を作成します。貢献の詳細は [CONTRIBUTING.md](CONTRIBUTING.md) を参照してください。

## ライセンス

MIT — [LICENSE](LICENSE) を参照。YouTube コンテンツのダウンロード・利用時は、地域の法令と YouTube 利用規約を遵守し、クリエイターの権利を尊重してください。
