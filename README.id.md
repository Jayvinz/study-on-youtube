# Study on YouTube

[![CI](https://github.com/Jayvinz/study-on-youtube/actions/workflows/ci.yml/badge.svg)](https://github.com/Jayvinz/study-on-youtube/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/Jayvinz/study-on-youtube)](https://github.com/Jayvinz/study-on-youtube/releases)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

**Bahasa / Languages:** [简体中文](README.zh.md) | [English](README.md) | [日本語](README.ja.md) | [한국어](README.ko.md) | [العربية](README.ar.md) | [Русский](README.ru.md) | [ไทย](README.th.md) | Bahasa Indonesia

Ubah video YouTube menjadi ruang belajar pribadi dengan pratinjau, kuis, dan catatan. Setelah Anda menempelkan tautan video, server otomatis:

- Mengambil metadata video (judul, durasi, bab, thumbnail) dan trek audio terbaik melalui yt-dlp (cookie + runtime JS)
- Mengunduh **audio saja** (utamakan m4a, tanpa file video) lalu mengonversinya ke WAV mono 16 kHz dengan ffmpeg
- Mentranskripsi ucapan (ASR) dengan stempel waktu: default TinyASR lokal (jika gagal otomatis jatuh ke SiliconFlow cloud Qwen3-ASR); juga tersedia pemanggil ModelScope Studio eksperimental
- Memperbaiki kesalahan ASR/homofon/tanda baca dengan LLM (bisa dimatikan), lalu menerjemahkan ke **bahasa utama** bila berbeda dari bahasa audio
- Menghasilkan "panduan belajar" dalam bahasa utama (bab, poin kunci, istilah, pertanyaan; teks saja, tanpa ekstraksi frame)
- Menghasilkan 6 soal kuis pilihan tunggal beserta penjelasan dalam bahasa utama

Tidak bergantung pada subtitle bawaan YouTube. Halaman belajar menyematkan YouTube IFrame Player; subtitle dan panduan semuanya berasal dari pipeline server. Catatan mendukung pratinjau langsung Markdown dan simpan otomatis, bisa menyisipkan stempel waktu saat ini; pemutar mendukung mode lebar/layar penuh. Tugas yang berjalan bisa dihentikan (dibatalkan) atau dihapus; daftar beranda mendukung halaman (20 per halaman) dan favorit (☆/★, tersimpan di SQLite, database lama dimigrasi otomatis).

## Bahasa utama & antarmuka (8 bahasa)

**Bahasa utama** (target terjemahan, bahasa panduan belajar, kuis, dan tampilan default) **berdefault bahasa Tionghoa** dan dapat diatur di halaman Pengaturan atau melalui `PRIMARY_LANGUAGE`. Teks antarmuka dan dokumentasi proyek juga tersedia dalam 8 bahasa, dengan mode tampilan Terang / Gelap / Ikuti sistem.

| Kode | Bahasa | Arah |
|---|---|---|
| `zh` (default) | 中文 | LTR |
| `en` | English | LTR |
| `ja` | 日本語 | LTR |
| `ko` | 한국어 | LTR |
| `ar` | العربية | **RTL** |
| `ru` | Русский | LTR |
| `th` | ไทย | LTR |
| `id` | Bahasa Indonesia | LTR |

- **Bahasa utama (bahasa konten)**: `PRIMARY_LANGUAGE` (default `zh`) memberikan nilai awal. Admin dapat mengubahnya di `/settings`; disimpan di tabel `settings` SQLite dan langsung berlaku (DB mengalahkan env; API `POST /api/settings/language` dengan body `{"primaryLanguage":"ja"}`, string kosong mengembalikan ke nilai env). Tugas baru memakai bahasa utama saat ini; tugas yang berjalan mengunci bahasa utama saat mulai; tugas lama tidak berubah dan dapat dibuat ulang lewat tombol Coba lagi. `/api/session` dan `/healthz` mengembalikan `primaryLanguage` dan daftar bahasa yang didukung.
- **Bahasa antarmuka**: default mengikuti bahasa utama; setiap halaman punya pemilih bahasa di kanan atas (8 bahasa, ditampilkan dengan nama aslinya). Pilihan disimpan di browser (`localStorage`) dan hanya memengaruhi teks antarmuka, tidak mengubah bahasa konten. Memilih Arab mengubah tata letak menjadi kanan-ke-kiri (RTL).
- **Tampilan**: setiap halaman punya pemilih "Ikuti sistem / Terang / Gelap" di kanan atas, disimpan di `localStorage` dan diterapkan sebelum render pertama; mode sistem mengikuti perubahan tema OS secara langsung.
- **Dokumentasi**: README ini tersedia dalam 8 bahasa (tautan di atas); `deploy/youtube.env.example` menyertakan `PRIMARY_LANGUAGE`.

## Tangkapan layar

Semua tangkapan layar diambil dari layanan yang benar-benar berjalan, menampilkan tugas nyata dan konten yang benar-benar dihasilkan.

**Beranda: tempel tautan dan mulai belajar**

![Beranda: tempel tautan YouTube untuk mulai belajar; kartu tugas menampilkan thumbnail, judul, kanal, durasi, status, favorit, serta pemilih bahasa/tema di kanan atas](docs/screenshots/01-home.jpg)

Tempel tautan YouTube lalu klik "Mulai belajar"; server menangani pengenalan, koreksi, terjemahan, dan pembuatan konten. Kartu menampilkan thumbnail, judul, kanal, durasi, dan status, dengan halaman dan favorit ☆/★; dari kanan atas Anda dapat beralih bahasa antarmuka dan tampilan kapan saja.

**Halaman belajar: video, panduan belajar, dan catatan berdampingan**

![Halaman belajar: pemutar YouTube di kiri, tab panduan belajar/transkrip/kuis di kanan, catatan Markdown simpan otomatis di bawah](docs/screenshots/02-study.jpg)

**Transkrip: subtitle dwibahasa dengan stempel waktu**

![Transkrip: segmen dwibahasa dengan stempel waktu dan mode bahasa utama / asli / dwibahasa; klik baris untuk melompat](docs/screenshots/03-subtitles.jpg)

**Kuis: uji pemahaman**

![Kuis: soal pilihan tunggal dan opsi yang dibuat otomatis dalam bahasa utama](docs/screenshots/04-quiz.jpg)

**UI multibahasa: beralih di antara 8 bahasa sekali klik**

![Beranda berbahasa Inggris: navigasi, tombol, dan teks status berubah ke bahasa Inggris sementara daftar tugas nyata tetap sama](docs/screenshots/05-english.jpg)

Pemilih di kanan atas mengganti bahasa antarmuka di antara 8 bahasa (中文 / English / 日本語 / 한국어 / العربية / Русский / ไทย / Bahasa Indonesia, default mengikuti bahasa utama). Pilihan hanya memengaruhi teks antarmuka di browser ini, bukan bahasa konten. Memilih Arab mengubah tata letak menjadi kanan-ke-kiri (RTL).

**Tampilan: Terang / Gelap / Ikuti sistem**

![Beranda bahasa Arab mode gelap: tata letak kanan-ke-kiri dengan warna gelap](docs/screenshots/06-arabic-dark.jpg)

Beralih antara "Ikuti sistem / Terang / Gelap" di kanan atas, diterapkan sebelum render pertama; mode sistem mengikuti perubahan tema OS secara langsung. Gambar menunjukkan bahasa Arab + mode gelap (tata letak RTL).

**Pengaturan: atur bahasa utama global**

![Halaman Pengaturan: dropdown bahasa utama menampilkan 8 bahasa dan bahasa yang sedang aktif](docs/screenshots/07-settings.jpg)

Admin dapat mengubah bahasa utama di halaman Pengaturan (untuk terjemahan tugas baru, panduan belajar, kuis, dan bahasa UI default). Disimpan di SQLite dan langsung berlaku; konten tugas lama tidak diubah.
## Pipeline subtitle (ASR)

```
yt-dlp metadata/bab/thumbnail (cookie + runtime JS untuk n-challenge)
  → yt-dlp mengunduh audio saja: audio-src.m4a (tanpa video)
  → ffmpeg mengonversi ke WAV mono 16 kHz
  → ASR (default TinyASR lokal lebih dulu, jatuh ke SiliconFlow cloud Qwen3-ASR jika gagal; modelscope-studio eksperimental)
  → koreksi LLM (ASR_LLM_FIX=1; batch yang gagal validasi mempertahankan teks ASR asli)
  → terjemahan LLM ke PRIMARY_LANGUAGE (dilewati bila bahasa audio sudah sama)
  → panduan belajar (teks) → kuis
```

yt-dlp memerlukan cookie (file Netscape `cookies.txt` di `$DATA_DIR/cookies.txt` atau `YTDLP_COOKIES`), runtime JS (`bun`/`deno`/node ≥23.5 atau `YTDLP_JS_RUNTIME`), dan `yt-dlp-ejs` untuk melewati pemeriksaan bot dan n-challenge. Cookie juga dapat diperbarui di UI web `/cookies` (seret-lepas file ekspor, divalidasi, ditulis atomik mode 600, langsung berlaku tanpa restart; nilai cookie tidak pernah ditampilkan).

Penyedia ASR (`ASR_PROVIDER`):

- `local` (default): ASR CPU offline via [TinyASR](https://github.com/dkaraush/tinyasr) — helper Rust `tinyasr-cli` (`tools/tinyasr-cli`, sumber disertakan di `third_party/tinyasr`) dengan paket bahasa (~30–38 MB, 75 bahasa). Jika gagal otomatis jatuh ke SiliconFlow cloud (`ASR_CLOUD_FALLBACK=1`, default aktif, model `Qwen/Qwen3-ASR-1.7B`).
- `siliconflow`: memecah audio per `ASR_CHUNK_SEC` (default 120 detik) lalu mengenali di cloud. Model default `Qwen/Qwen3-ASR-1.7B` (multibahasa; `XingChenAGI/Xing-Audio4.0-ASR-Preview` hanya bahasa Inggris). Jika gagal jatuh ke TinyASR lokal saat `ASR_LOCAL_FALLBACK=1`.
- `modelscope-studio` (eksperimental): memanggil API gradio ModelScope Studio GLM-ASR-Nano-2512; memerlukan `MODELSCOPE_API_TOKEN` (`lib/asr_modelscope.py`).

Mode transkrip di halaman belajar: **bahasa utama / asli / dwibahasa** (default dwibahasa). Segmen berbentuk `{ start, end, text, orig }`; `orig` hanya disimpan bila ada terjemahan, jika tidak tombol "Asli" dinonaktifkan.

## Menjalankan

Server diimplementasikan dengan Go (`main.go` + `internal/`): hanya dua dependensi Go langsung (`modernc.org/sqlite` SQLite Go murni, `golang.org/x/crypto/scrypt`), tanpa CGO maupun Node. Frontend `public/` memakai ES Module native tanpa langkah build. Biner siap pakai untuk Linux / macOS / Windows tersedia di [Releases](https://github.com/Jayvinz/study-on-youtube/releases) (dengan `checksums.txt`).

```bash
go build -o ytstudy .              # Windows menghasilkan ytstudy.exe; build rilis menambahkan -ldflags "-X main.version=v0.12.0"
./ytstudy                          # default http://127.0.0.1:8787
./ytstudy version                  # tampilkan versi
./ytstudy reset-auth               # hapus kredensial admin tersimpan (kredensial awal kembali saat start berikutnya)
./ytstudy hash-password 'secret'   # buat ADMIN_PASSWORD_HASH (kata sandi awal opsional via env)
./ytstudy retry-task <taskId>      # coba ulang tugas dari CLI (operasional)
go test ./...                      # jalankan tes
```

Kebutuhan: Go ≥ 1.25; alat runtime `ffmpeg`, `yt-dlp` (+ `pip install yt-dlp-ejs`), `bun` atau `deno`. Untuk ASR lokal perlu `tinyasr-cli` (build `tools/tinyasr-cli` dengan `cargo build --release --locked` dan Rust ≥ 1.85, atau unduh biner Linux dari Releases).

Saat pertama kali start, masuk dengan nama pengguna default `admin` / kata sandi default `123abc`; login pertama mewajibkan pengaturan sekali jalan untuk nama pengguna dan kata sandi baru (kata sandi default langsung tidak berlaku). Kredensial disimpan sebagai hash scrypt di tabel `settings` SQLite.

## Konfigurasi utama (variabel lingkungan)

| Variabel | Default | Keterangan |
|---|---|---|
| `HOST` / `PORT` | `127.0.0.1` / `8787` | Alamat dan port (perlindungan login aktif secara default) |
| `DATA_DIR` | `./data` | Database SQLite, media, cookie, model |
| `PRIMARY_LANGUAGE` | `zh` | Bahasa utama: target terjemahan, bahasa panduan/kuis, bahasa UI default. Salah satu dari `zh` / `en` / `ja` / `ko` / `ar` / `ru` / `th` / `id`; nilai tak dikenal kembali ke `zh`. Nilai di halaman Pengaturan mengalahkan ini |
| `PROXY` / `HTTPS_PROXY` | `http://127.0.0.1:7890` | Proksi untuk yt-dlp; kandidat dipisah koma dengan failover; `PROXY=` paksa langsung |
| `YTDLP` / `FFMPEG` | `yt-dlp` / `ffmpeg` | Path executable |
| `YTDLP_COOKIES` | `$DATA_DIR/cookies.txt` | File cookie Netscape (hanya diteruskan bila ada) |
| `YTDLP_JS_RUNTIME` | deteksi otomatis `bun` → `deno` → `node`(≥23.5) | Runtime JS untuk yt-dlp |
| `LLM_BASE_URL` / `LLM_API_KEY` / `LLM_MODEL` | cadangan `~/.omp/agent/models.yml` | Endpoint Chat Completions kompatibel OpenAI untuk koreksi, terjemahan, panduan, dan kuis |
| `ASR_PROVIDER` | `local` | `local` / `siliconflow` / `modelscope-studio` |
| `ASR_CLOUD_FALLBACK` | `1` | Jatuh ke SiliconFlow cloud (Qwen3-ASR) bila ASR lokal gagal (`ASR_PROVIDER=local`) |
| `ASR_LOCAL_FALLBACK` | `1` | Jatuh ke TinyASR lokal bila ASR cloud gagal (`ASR_PROVIDER=siliconflow`) |
| `SILICONFLOW_API_KEY` | — | Diperlukan untuk ASR cloud (fallback saat lokal gagal, atau `ASR_PROVIDER=siliconflow`); simpan hanya di file env server |
| `SILICONFLOW_ASR_MODEL` | `Qwen/Qwen3-ASR-1.7B` | Model ASR cloud (`XingChenAGI/Xing-Audio4.0-ASR-Preview` hanya bahasa Inggris) |
| `ASR_BIN` / `ASR_MODEL` / `ASR_MODEL_DIR` | `bin/tinyasr-cli` (jika ada) / `zh,en-ru-uk` / `$DATA_DIR/models` | Pengaturan TinyASR lokal |
| `ASR_LLM_FIX` / `ASR_LLM_BATCH` / `LLM_CONCURRENCY` | `1` / `20` / `2` | Koreksi LLM dan konkurensi |
| `ADMIN_PASSWORD_HASH` / `ADMIN_PASSWORD` | kosong | Kata sandi admin awal opsional sebelum penyiapan; hanya berlaku selama DB belum punya kredensial |
| `COOKIE_SECURE` / `TRUST_PROXY` / `ALLOW_INSECURE_NO_AUTH` | `0` | Flag cookie HTTPS / percaya header proksi balik / matikan login (hanya debug lokal) |

Daftar lengkap variabel (termasuk pemecahan, batas waktu, dan opsi ModelScope) ada di [README Tionghoa](README.zh.md#配置环境变量).

## Keamanan

- Perlindungan login aktif secara default; `admin` / `123abc` awal harus diganti saat login pertama (penyiapan sekali jalan). Sesi disimpan di memori melalui cookie `yt_session` (`HttpOnly; SameSite=Lax`); 5 percobaan gagal per IP mengunci 15 menit.
- Header keamanan: CSP, `X-Frame-Options: DENY`, `nosniff`, `Referrer-Policy`, `Permissions-Policy`, HSTS di belakang HTTPS.
- File statis dilayani dari daftar putih tetap; `/media/*` hanya melayani ekstensi gambar di direktori media; API JSON memerlukan autentikasi.
- Catatan Markdown di-escape sebelum merender himpunan tag terbatas (tanpa HTML mentah, tautan dibatasi `http(s)` / `mailto`).
- Jangan commit `cookies.txt`, `.env`, kunci API, atau file database. Untuk deployment publik letakkan layanan di belakang reverse proxy HTTPS dan atur `TRUST_PROXY=1`, `COOKIE_SECURE=1`.
- Laporkan kerentanan secara privat sesuai [SECURITY.md](SECURITY.md).

## Deployment systemd Linux (ringkas)

1. `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o ytstudy .` (atau unduh biner rilis).
2. Pasang ke `/opt/youtube` (data di `/var/lib/ytstudy`), pasang `ffmpeg`, `yt-dlp` + `yt-dlp-ejs`, `bun` (atau `deno`), lalu letakkan `tinyasr-cli` di `/opt/youtube/bin/tinyasr-cli` (bisa pakai biner Linux dari Releases).
3. Salin `deploy/youtube.env.example` ke `/etc/ytstudy/youtube.env` (chmod 600), isi `LLM_*`, `SILICONFLOW_API_KEY`, proksi, dan `PRIMARY_LANGUAGE` opsional.
4. Letakkan `cookies.txt` hasil ekspor di `/var/lib/ytstudy/cookies.txt` (chmod 600, pemilik `youtube`).
5. Pasang `deploy/youtube.service` sebagai `/etc/systemd/system/youtube.service`, lalu `systemctl daemon-reload && systemctl enable --now youtube.service`.
6. Pemeriksaan kesehatan: `curl -fsS http://127.0.0.1:8787/healthz` (200 jika sehat, 503 jika tidak, termasuk `primaryLanguage`, `auth`, `queue`, dan pemeriksaan executable).

Perintah langkah demi langkah, contoh reverse proxy Nginx, catatan unduhan model, dan pemecahan masalah ada di [README Tionghoa](README.zh.md).

## Pengembangan & pengujian

```bash
gofmt -l .                                  # seharusnya tidak mencetak apa pun
go vet ./...
go test -count=1 ./...                      # tes unit/integrasi backend
CGO_ENABLED=0 go build -o ytstudy .         # build Go murni (bisa cross-compile)
for f in public/*.js; do node --check "$f"; done
python3 -m py_compile lib/asr.py lib/asr_modelscope.py
```

CI (`.github/workflows/ci.yml`) menjalankan gofmt, go vet, `go test -race`, build Go murni, dan pemeriksaan sintaks skrip pada push/PR; push tag `v*` memicu `.github/workflows/release.yml` untuk membangun biner Linux / macOS / Windows dan membuat GitHub Release. Lihat [CONTRIBUTING.md](CONTRIBUTING.md) untuk panduan kontribusi.

## Lisensi

MIT — lihat [LICENSE](LICENSE). Saat mengunduh dan menggunakan konten YouTube, patuhi hukum setempat, Ketentuan Layanan YouTube, dan hormati hak kreator.
