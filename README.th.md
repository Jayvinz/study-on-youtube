# Study on YouTube

[![CI](https://github.com/Jayvinz/study-on-youtube/actions/workflows/ci.yml/badge.svg)](https://github.com/Jayvinz/study-on-youtube/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/Jayvinz/study-on-youtube)](https://github.com/Jayvinz/study-on-youtube/releases)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

**ภาษา / Languages:** [简体中文](README.zh.md) | [English](README.md) | [日本語](README.ja.md) | [한국어](README.ko.md) | [العربية](README.ar.md) | [Русский](README.ru.md) | ไทย | [Bahasa Indonesia](README.id.md)

เปลี่ยนวิดีโอ YouTube ให้เป็นเวิร์กเบนช์การเรียนส่วนตัวที่มีทั้งการเตรียมเรียน แบบทดสอบ และบันทึกย่อ เมื่อวางลิงก์วิดีโอ เซิร์ฟเวอร์จะดำเนินการอัตโนมัติ:

- ดึงข้อมูลเมตาวิดีโอ (ชื่อ ความยาว บท ภาพปก) และแทร็กเสียงที่ดีที่สุดผ่าน yt-dlp (คุกกี้ + รันไทม์ JS)
- ดาวน์โหลด**เฉพาะเสียง** (m4a ก่อน ไม่ดาวน์โหลดไฟล์วิดีโอ) แล้วแปลงเป็น WAV โมโน 16 kHz ด้วย ffmpeg
- ถอดเสียง (ASR) พร้อมเวลา: ค่าเริ่มต้นใช้ TinyASR ในเครื่อง (หากล้มเหลวจะถอยไปใช้ SiliconFlow คลาวด์ Qwen3-ASR อัตโนมัติ) และมีตัวเรียก ModelScope Studio แบบทดลองด้วย
- แก้ไขข้อผิดพลาด/คำพ้องเสียง/เครื่องหมายวรรคตอนของ ASR ด้วย LLM (ปิดได้) แล้วแปลเป็น**ภาษาหลัก**ด้วย LLM หากภาษาต้นฉบับต่างจากภาษาหลัก
- สร้าง "บันทึกเตรียมเรียน" เป็นภาษาหลัก (บท จุดสำคัญ คำศัพท์ คำถามชวนคิด; ข้อความล้วน ไม่ตัดเฟรมภาพ)
- สร้างแบบทดสอบเลือกตอบ 6 ข้อพร้อมคำอธิบายเป็นภาษาหลัก

ไม่ต้องพึ่งคำบรรยายของ YouTube เอง หน้าศึกษามี YouTube IFrame Player ฝังอยู่ คำบรรยายและบันทึกทั้งหมดมาจากไปป์ไลน์ฝั่งเซิร์ฟเวอร์ บันทึกย่อรองรับ Markdown แสดงตัวอย่างสดและบันทึกอัตโนมัติ แทรกเวลาได้ และตัวเล่นรองรับโหมดกว้าง/เต็มจอ หยุด (ยกเลิก) หรือลบงานที่กำลังทำงานได้ รายการหน้าแรกมีการแบ่งหน้า (20 รายการต่อหน้า) และรายการโปรด (☆/★ เก็บใน SQLite ฐานข้อมูลเดิม migrate อัตโนมัติ)

## ภาษาหลักและส่วนติดต่อผู้ใช้ (8 ภาษา)

**ภาษาหลัก** (ภาษาเป้าหมายการแปล ภาษาของบันทึกเตรียมเรียนและแบบทดสอบ และภาษาหน้าเว็บเริ่มต้น) **ค่าเริ่มต้นคือภาษาจีน** ตั้งค่าได้ที่หน้าตั้งค่าหรือตัวแปร `PRIMARY_LANGUAGE` ข้อความในหน้าเว็บและเอกสารโครงการก็รองรับ 8 ภาษา พร้อมโหมดธีม สว่าง / มืด / ตามระบบ

| รหัส | ภาษา | ทิศทาง |
|---|---|---|
| `zh` (ค่าเริ่มต้น) | 中文 | LTR |
| `en` | English | LTR |
| `ja` | 日本語 | LTR |
| `ko` | 한국어 | LTR |
| `ar` | العربية | **RTL** |
| `ru` | Русский | LTR |
| `th` | ไทย | LTR |
| `id` | Bahasa Indonesia | LTR |

- **ภาษาหลัก (ภาษาเนื้อหา)**: `PRIMARY_LANGUAGE` (ค่าเริ่มต้น `zh`) เป็นค่าเริ่มต้น ผู้ดูแลระบบแก้ไขได้ที่ `/settings` โดยบันทึกในตาราง `settings` ของ SQLite และมีผลทันที (ฐานข้อมูลมีสิทธิ์เหนือ env; API `POST /api/settings/language` เนื้อหา `{"primaryLanguage":"ja"}` ส่งสตริงว่างเพื่อกลับไปใช้ค่า env) งานใหม่ใช้ภาษาหลักปัจจุบัน งานที่กำลังทำงานจะยึดภาษาหลักตอนเริ่มงาน งานเดิมไม่เปลี่ยน กด "ลองใหม่" เพื่อสร้างใหม่ตามภาษาหลักปัจจุบัน `/api/session` และ `/healthz` ส่ง `primaryLanguage` และรายการภาษาที่รองรับ
- **ภาษาหน้าเว็บ**: ค่าเริ่มต้นตามภาษาหลัก ทุกหน้ามีตัวเลือกภาษาที่มุมขวาบน (8 ภาษา แสดงชื่อท้องถิ่น) ตัวเลือกเก็บในเบราว์เซอร์ (`localStorage`) และมีผลกับข้อความหน้าเว็บเท่านั้น ไม่เปลี่ยนภาษาหลักของเนื้อหา เมื่อเลือกอาหรับเลย์เอาต์จะเปลี่ยนเป็นขวาไปซ้าย (RTL) อัตโนมัติ
- **ธีม**: มุมขวาบนของทุกหน้ามีตัวเลือก "ตามระบบ / สว่าง / มืด" เก็บใน `localStorage` และมีผลตั้งแต่การวาดหน้าแรก โหมดตามระบบจะตอบสนองการเปลี่ยนธีมของระบบปฏิบัติการทันที
- **เอกสาร**: README นี้มี 8 ภาษา (ดูลิงก์ด้านบน) และ `deploy/youtube.env.example` มี `PRIMARY_LANGUAGE` แล้ว

## ภาพหน้าจอ

ภาพทั้งหมดถ่ายจากเซิร์ฟเวอร์ที่ทำงานจริง แสดงงานจริงและเนื้อหาที่สร้างจริง

**หน้าแรก: วางลิงก์แล้วเริ่มเรียน**

![หน้าแรก: วางลิงก์ YouTube เพื่อเริ่มเรียน การ์ดงานแสดงภาพปก ชื่อ ช่อง ความยาว สถานะ รายการโปรด และตัวเลือกภาษา/ธีมที่มุมขวาบน](docs/screenshots/01-home.jpg)

วางลิงก์ YouTube แล้วกด "เริ่มเรียน" เซิร์ฟเวอร์จัดการจดจำ แก้ไข แปล และสร้างเนื้อหาให้ การ์ดแสดงภาพปก ชื่อ ช่อง ความยาว และสถานะ พร้อมการแบ่งหน้าและรายการโปรด ☆/★ และสามารถสลับภาษาหน้าเว็บกับธีมได้ทุกเมื่อจากมุมขวาบน

**หน้าศึกษา: วิดีโอ บันทึกเตรียมเรียน และบันทึกย่อเคียงข้างกัน**

![หน้าศึกษา: ตัวเล่น YouTube ด้านซ้าย แท็บบันทึกเตรียมเรียน/คำบรรยาย/แบบทดสอบด้านขวา และบันทึก Markdown บันทึกอัตโนมัติด้านล่าง](docs/screenshots/02-study.jpg)

**คำบรรยาย: คำบรรยายสองภาษาพร้อมเวลา**

![คำบรรยาย: ประโยคสองภาษาพร้อมเวลา เลือกภาษาหลัก/ต้นฉบับ/สองภาษาได้ คลิกบรรทัดใดก็กระโดดไปตำแหน่งนั้น](docs/screenshots/03-subtitles.jpg)

**แบบทดสอบ: ทดสอบความเข้าใจ**

![แบบทดสอบ: คำถามเลือกตอบและตัวเลือกที่สร้างอัตโนมัติเป็นภาษาหลัก](docs/screenshots/04-quiz.jpg)

**หน้าเว็บหลายภาษา: สลับได้ 8 ภาษาในคลิกเดียว**

![หน้าแรกภาษาอังกฤษ: เมนู ปุ่ม และข้อความสถานะเปลี่ยนเป็นภาษาอังกฤษ โดยรายการงานจริงยังเหมือนเดิม](docs/screenshots/05-english.jpg)

ตัวเลือกมุมขวาบนสลับภาษาหน้าเว็บได้ 8 ภาษา (中文 / English / 日本語 / 한국어 / العربية / Русский / ไทย / Bahasa Indonesia ค่าเริ่มต้นตามภาษาหลัก) การเลือกมีผลเฉพาะข้อความในเบราว์เซอร์นี้ ไม่เปลี่ยนภาษาหลักของเนื้อหา เมื่อเลือกอาหรับเลย์เอาต์จะเปลี่ยนเป็นขวาไปซ้าย (RTL)

**ธีม: สว่าง / มืด / ตามระบบ**

![หน้าแรกภาษาอาหรับโหมดมืด: เลย์เอาต์ขวาไปซ้ายและสีเข้ม](docs/screenshots/06-arabic-dark.jpg)

สลับ "ตามระบบ / สว่าง / มืด" ได้ที่มุมขวาบน มีผลตั้งแต่การวาดหน้าแรก และโหมดตามระบบจะตอบสนองการเปลี่ยนธีมของระบบปฏิบัติการทันที ภาพตัวอย่างเป็นภาษาอาหรับ + โหมดมืด (RTL)

**การตั้งค่า: กำหนดภาษาหลักทั่วระบบ**

![หน้าตั้งค่า: เมนูภาษาหลักแสดง 8 ภาษาและภาษาที่ใช้งานอยู่](docs/screenshots/07-settings.jpg)

ผู้ดูแลระบบเปลี่ยนภาษาหลักได้ที่หน้าตั้งค่า (ใช้กับการแปลงานใหม่ บันทึกเตรียมเรียน แบบทดสอบ และเป็นภาษาหน้าเว็บเริ่มต้น) บันทึกลง SQLite และมีผลทันที งานเดิมไม่ถูกแก้ไข
## ไปป์ไลน์คำบรรยาย (ASR)

```
yt-dlp ข้อมูลเมตา/บท/ภาพปก (คุกกี้ + รันไทม์ JS สำหรับ n-challenge)
  → yt-dlp ดาวน์โหลดเฉพาะเสียง: audio-src.m4a (ไม่มีวิดีโอ)
  → ffmpeg แปลงเป็น WAV โมโน 16 kHz
  → ASR (ค่าเริ่มต้น TinyASR ในเครื่องก่อน ถ้าล้มเหลวถอยไป SiliconFlow คลาวด์ Qwen3-ASR; modelscope-studio ทดลอง)
  → LLM แก้ไข (ASR_LLM_FIX=1; ชุดที่ตรวจไม่ผ่านคงข้อความ ASR เดิม)
  → LLM แปลเป็น PRIMARY_LANGUAGE (ข้ามหากภาษาต้นฉบับตรงแล้ว)
  → บันทึกเตรียมเรียน (ข้อความ) → แบบทดสอบ
```

yt-dlp ต้องใช้คุกกี้ (ไฟล์ Netscape `cookies.txt` ที่ `$DATA_DIR/cookies.txt` หรือ `YTDLP_COOKIES`) รันไทม์ JS (`bun`/`deno`/node ≥23.5 หรือ `YTDLP_JS_RUNTIME`) และ `yt-dlp-ejs` เพื่อผ่านการตรวจบอตและ n-challenge อัปเดตคุกกี้ได้ในหน้าเว็บ `/cookies` (ลากไฟล์ที่ส่งออกมาวาง ตรวจสอบ เขียนแบบ atomic สิทธิ์ 600 มีผลทันทีไม่ต้องรีสตาร์ต และไม่แสดงค่าคุกกี้)

ผู้ให้บริการ ASR (`ASR_PROVIDER`):

- `local` (ค่าเริ่มต้น): การรู้จำเสียงบน CPU แบบออฟไลน์ผ่าน [TinyASR](https://github.com/dkaraush/tinyasr) — ตัวช่วย Rust `tinyasr-cli` (`tools/tinyasr-cli`, ซอร์สอยู่ใน `third_party/tinyasr`) พร้อมชุดภาษา (~30–38 MB, 75 ภาษา) หากล้มเหลวจะถอยไปใช้ SiliconFlow คลาวด์ (`ASR_CLOUD_FALLBACK=1`, เปิดเป็นค่าเริ่มต้น, โมเดล `Qwen/Qwen3-ASR-1.7B`)
- `siliconflow`: แบ่งเสียงเป็นช่วงละ `ASR_CHUNK_SEC` (เริ่มต้น 120 วินาที) แล้วรู้จำบนคลาวด์ โมเดลเริ่มต้น `Qwen/Qwen3-ASR-1.7B` (หลายภาษา; `XingChenAGI/Xing-Audio4.0-ASR-Preview` รองรับเฉพาะอังกฤษ) หากล้มเหลวจะถอยไปใช้ TinyASR ในเครื่องเมื่อ `ASR_LOCAL_FALLBACK=1`
- `modelscope-studio` (ทดลอง): เรียก gradio API ของ ModelScope Studio GLM-ASR-Nano-2512 ต้องใช้ `MODELSCOPE_API_TOKEN` (`lib/asr_modelscope.py`)

โหมดคำบรรยายในหน้าศึกษา: **ภาษาหลัก / ต้นฉบับ / สองภาษา** (ค่าเริ่มต้นสองภาษา) ข้อมูลประโยคเป็น `{ start, end, text, orig }` โดยเก็บ `orig` เฉพาะเมื่อมีการแปล หากไม่มีปุ่ม "ต้นฉบับ" จะถูกปิดใช้งาน

## การรัน

เซิร์ฟเวอร์เขียนด้วย Go (`main.go` + `internal/`) มี dependency ตรงเพียง 2 ตัว (`modernc.org/sqlite` SQLite ล้วน Go, `golang.org/x/crypto/scrypt`) ไม่ต้องใช้ CGO หรือ Node ฟรอนต์เอนด์ `public/` ใช้ ES Module แบบเนทีฟไม่ต้อง build มีไบนารีพร้อมใช้สำหรับ Linux / macOS / Windows ที่ [Releases](https://github.com/Jayvinz/study-on-youtube/releases) (พร้อม `checksums.txt`)

```bash
go build -o ytstudy .              # Windows ได้ ytstudy.exe; รุ่น release เพิ่ม -ldflags "-X main.version=v0.12.0"
./ytstudy                          # ค่าเริ่มต้น http://127.0.0.1:8787
./ytstudy version                  # แสดงเวอร์ชัน
./ytstudy reset-auth               # ล้างข้อมูลผู้ดูแลที่บันทึกไว้ (เริ่มใหม่จะกลับเป็นค่าเริ่มต้น)
./ytstudy hash-password 'secret'   # สร้าง ADMIN_PASSWORD_HASH (รหัสผ่านเริ่มต้นทางเลือกผ่าน env)
./ytstudy retry-task <taskId>      # ลองงานใหม่จาก CLI (สำหรับผู้ดูแล)
go test ./...                      # รันการทดสอบ
```

ข้อกำหนด: Go ≥ 1.25; เครื่องมือ `ffmpeg`, `yt-dlp` (+ `pip install yt-dlp-ejs`), `bun` หรือ `deno` สำหรับ ASR ในเครื่องต้องมี `tinyasr-cli` (สร้างจาก `tools/tinyasr-cli` ด้วย `cargo build --release --locked` และ Rust ≥ 1.85 หรือดาวน์โหลดไบนารี Linux จาก Releases)

เมื่อเริ่มครั้งแรกให้เข้าสู่ระบบด้วยชื่อผู้ใช้ `admin` / รหัสผ่าน `123abc` การเข้าสู่ระบบครั้งแรกบังคับตั้งชื่อผู้ใช้และรหัสผ่านใหม่เพียงครั้งเดียว (รหัสผ่านเริ่มต้นจะใช้ไม่ได้ทันที) ข้อมูลรับรองเก็บเป็นแฮช scrypt ในตาราง `settings` ของ SQLite

## การตั้งค่าหลัก (ตัวแปรสภาพแวดล้อม)

| ตัวแปร | ค่าเริ่มต้น | คำอธิบาย |
|---|---|---|
| `HOST` / `PORT` | `127.0.0.1` / `8787` | ที่อยู่และพอร์ตที่รับฟัง (เปิดการป้องกันการเข้าสู่ระบบเป็นค่าเริ่มต้น) |
| `DATA_DIR` | `./data` | ฐานข้อมูล SQLite ไฟล์สื่อ คุกกี้ โมเดล |
| `PRIMARY_LANGUAGE` | `zh` | ภาษาหลัก: เป้าหมายการแปล ภาษาบันทึก/แบบทดสอบ ภาษาหน้าเว็บเริ่มต้น เลือกจาก `zh` / `en` / `ja` / `ko` / `ar` / `ru` / `th` / `id`; ค่าที่ไม่รองรับจะกลับเป็น `zh` ค่าที่บันทึกในหน้าตั้งค่ามีสิทธิ์เหนือค่านี้ |
| `PROXY` / `HTTPS_PROXY` | `http://127.0.0.1:7890` | พร็อกซีที่ส่งให้ yt-dlp คั่นด้วยจุลภาคเพื่อสลับเมื่อล้มเหลว `PROXY=` บังคับต่อตรง |
| `YTDLP` / `FFMPEG` | `yt-dlp` / `ffmpeg` | พาธโปรแกรม |
| `YTDLP_COOKIES` | `$DATA_DIR/cookies.txt` | ไฟล์คุกกี้ Netscape (ส่งเฉพาะเมื่อมีไฟล์) |
| `YTDLP_JS_RUNTIME` | ตรวจอัตโนมัติ `bun` → `deno` → `node`(≥23.5) | รันไทม์ JS สำหรับ yt-dlp |
| `LLM_BASE_URL` / `LLM_API_KEY` / `LLM_MODEL` | สำรอง `~/.omp/agent/models.yml` | ปลายทาง Chat Completions แบบ OpenAI สำหรับแก้ไข แปล บันทึก และแบบทดสอบ |
| `ASR_PROVIDER` | `local` | `local` / `siliconflow` / `modelscope-studio` |
| `ASR_CLOUD_FALLBACK` | `1` | ถอยไป SiliconFlow คลาวด์ (Qwen3-ASR) เมื่อ ASR ในเครื่องล้มเหลว (`ASR_PROVIDER=local`) |
| `ASR_LOCAL_FALLBACK` | `1` | ถอยไป TinyASR ในเครื่องเมื่อ ASR คลาวด์ล้มเหลว (`ASR_PROVIDER=siliconflow`) |
| `SILICONFLOW_API_KEY` | — | จำเป็นสำหรับ ASR คลาวด์ (สำรองเมื่อในเครื่องล้มเหลว หรือ `ASR_PROVIDER=siliconflow`) เก็บเฉพาะในไฟล์ env ของเซิร์ฟเวอร์ |
| `SILICONFLOW_ASR_MODEL` | `Qwen/Qwen3-ASR-1.7B` | โมเดล ASR คลาวด์ (`XingChenAGI/Xing-Audio4.0-ASR-Preview` รองรับเฉพาะอังกฤษ) |
| `ASR_BIN` / `ASR_MODEL` / `ASR_MODEL_DIR` | `bin/tinyasr-cli` (ถ้ามี) / `zh,en-ru-uk` / `$DATA_DIR/models` | การตั้งค่า TinyASR ในเครื่อง |
| `ASR_LLM_FIX` / `ASR_LLM_BATCH` / `LLM_CONCURRENCY` | `1` / `20` / `2` | การแก้ไขด้วย LLM และการทำงานพร้อมกัน |
| `ADMIN_PASSWORD_HASH` / `ADMIN_PASSWORD` | ว่าง | รหัสผ่านผู้ดูแลเริ่มต้นทางเลือกก่อนตั้งค่า ใช้เฉพาะเมื่อฐานข้อมูลยังไม่มีข้อมูลรับรอง |
| `COOKIE_SECURE` / `TRUST_PROXY` / `ALLOW_INSECURE_NO_AUTH` | `0` | แฟล็กคุกกี้ HTTPS / เชื่อส่วนหัวพร็อกซีย้อนกลับ / ปิดการเข้าสู่ระบบ (สำหรับดีบักในเครื่องเท่านั้น) |

รายการตัวแปรทั้งหมด (รวมการแบ่งช่วง เวลา และตัวเลือก ModelScope) อยู่ใน [README ภาษาจีน](README.zh.md#配置环境变量)

## ความปลอดภัย

- เปิดการป้องกันการเข้าสู่ระบบเป็นค่าเริ่มต้น `admin` / `123abc` ต้องเปลี่ยนเมื่อเข้าใช้ครั้งแรก (ตั้งค่าครั้งเดียว) เซสชันอยู่ในหน่วยความจำผ่านคุกกี้ `yt_session` (`HttpOnly; SameSite=Lax`) ผิด 5 ครั้งต่อ IP จะถูกล็อก 15 นาที
- ส่วนหัวความปลอดภัย: CSP, `X-Frame-Options: DENY`, `nosniff`, `Referrer-Policy`, `Permissions-Policy`, HSTS เมื่ออยู่หลัง HTTPS
- ไฟล์สถิติให้บริการตามรายการอนุญาตตายตัว `/media/*` ให้บริการเฉพาะรูปภาพในโฟลเดอร์สื่อ และ JSON API ต้องเข้าสู่ระบบ
- บันทึก Markdown ถูก escape ก่อนแสดงแท็กที่จำกัด (ไม่มี HTML ดิบ ลิงก์จำกัดเฉพาะ `http(s)` / `mailto`)
- ห้ามคอมมิต `cookies.txt`, `.env`, API key หรือไฟล์ฐานข้อมูล เมื่อ deploy สาธารณะให้วางหลัง reverse proxy HTTPS และตั้ง `TRUST_PROXY=1`, `COOKIE_SECURE=1`
- รายงานช่องโหว่แบบส่วนตัวตาม [SECURITY.md](SECURITY.md)

## การติดตั้ง Linux systemd (สรุป)

1. `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o ytstudy .` (หรือดาวน์โหลดไบนารี release)
2. ติดตั้งที่ `/opt/youtube` (ข้อมูลที่ `/var/lib/ytstudy`) ติดตั้ง `ffmpeg`, `yt-dlp` + `yt-dlp-ejs`, `bun` (หรือ `deno`) และวาง `tinyasr-cli` ไว้ที่ `/opt/youtube/bin/tinyasr-cli` (ใช้ไบนารี Linux จาก Releases ได้)
3. คัดลอก `deploy/youtube.env.example` ไป `/etc/ytstudy/youtube.env` (chmod 600) กรอก `LLM_*`, `SILICONFLOW_API_KEY`, พร็อกซี และ `PRIMARY_LANGUAGE` ถ้าต้องการ
4. วาง `cookies.txt` ที่ส่งออกไว้ที่ `/var/lib/ytstudy/cookies.txt` (chmod 600 เจ้าของ `youtube`)
5. ติดตั้ง `deploy/youtube.service` เป็น `/etc/systemd/system/youtube.service` แล้ว `systemctl daemon-reload && systemctl enable --now youtube.service`
6. ตรวจสุขภาพ: `curl -fsS http://127.0.0.1:8787/healthz` (คืน 200 หากปกติ 503 หากไม่ปกติ พร้อม `primaryLanguage`, `auth`, `queue` และการตรวจโปรแกรม)

คำสั่งทีละขั้น ตัวอย่าง Nginx reverse proxy หมายเหตุการดาวน์โหลดโมเดล และการแก้ปัญหา อยู่ใน [README ภาษาจีน](README.zh.md)

## การพัฒนาและการทดสอบ

```bash
gofmt -l .                                  # ควรไม่แสดงอะไร
go vet ./...
go test -count=1 ./...                      # การทดสอบหน่วย/บูรณาการฝั่งเซิร์ฟเวอร์
CGO_ENABLED=0 go build -o ytstudy .         # บิลด์ Go ล้วน (cross-compile ได้)
for f in public/*.js; do node --check "$f"; done
python3 -m py_compile lib/asr.py lib/asr_modelscope.py
```

CI (`.github/workflows/ci.yml`) รัน gofmt, go vet, `go test -race`, บิลด์ Go ล้วน และตรวจไวยากรณ์สคริปต์เมื่อ push/PR การ push แท็ก `v*` จะเรียก `.github/workflows/release.yml` เพื่อบิลด์ไบนารี Linux / macOS / Windows และสร้าง GitHub Release ดูแนวทางการมีส่วนร่วมที่ [CONTRIBUTING.md](CONTRIBUTING.md)

## สัญญาอนุญาต

MIT — ดู [LICENSE](LICENSE) เมื่อดาวน์โหลดและใช้เนื้อหา YouTube โปรดปฏิบัติตามกฎหมายท้องถิ่น ข้อกำหนดการให้บริการของ YouTube และเคารพสิทธิของผู้สร้าง
