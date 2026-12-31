//! ytstudy 本地 ASR 命令行（TinyASR）：读 16kHz 单声道 16-bit PCM WAV，
//! 输出一行 JSON：{"language","language_probability","duration","segments":[{"start","end","text"}]}。
//!
//! 模型目录（--model-dir）内文件：
//!   silero_vad.onnx        必需（VAD，TinyASR 加载模型时一并传入）
//!   <pack>.tzf             语言包（--models 指定，逗号分隔；未指定则取目录下全部 .tzf）
//!   tinylid.bin            --language auto 时必需（语种识别）
//!   tinypar.tpar           可选（段落格式化；ytstudy 不用，忽略）

use std::path::{Path, PathBuf};
use std::process::ExitCode;

use tinyasr::{lid, Models, Transcription, Word, DEFAULT_BEAM, SAMPLE_RATE};

const USAGE: &str = "用法: tinyasr-cli <audio.wav> [--model-dir DIR] [--models zh,en-ru-uk] [--language auto|zh] [--threads N] [--beam N]";

struct Args {
    audio: PathBuf,
    model_dir: PathBuf,
    models: Vec<String>,
    language: String,
    threads: usize,
    beam: usize,
}

struct Pack {
    name: String,
    path: PathBuf,
}

#[derive(Debug, Clone, PartialEq)]
struct Segment {
    start: f32,
    end: f32,
    text: String,
}

fn main() -> ExitCode {
    if std::env::args().skip(1).any(|a| a == "-h" || a == "--help") {
        println!("{USAGE}");
        return ExitCode::SUCCESS;
    }
    match run() {
        Ok(json) => {
            println!("{json}");
            ExitCode::SUCCESS
        }
        Err(msg) => {
            eprintln!("{msg}");
            ExitCode::from(1)
        }
    }
}

fn run() -> Result<String, String> {
    let args = parse_args()?;
    let pcm = read_wav_16k_mono_s16(&args.audio)?;
    if pcm.is_empty() {
        return Err("音频为空".to_string());
    }
    let duration = pcm.len() as f64 / f64::from(SAMPLE_RATE);
    let vad_path = args.model_dir.join("silero_vad.onnx");
    if !vad_path.is_file() {
        return Err(format!(
            "缺少模型文件 {}（检查 ASR_MODEL_DIR，或让 ytstudy 自动下载）",
            vad_path.display()
        ));
    }
    let packs = resolve_packs(&args)?;
    let threads = if args.threads > 0 {
        args.threads
    } else {
        std::thread::available_parallelism()
            .map(|n| n.get())
            .unwrap_or(1)
            .min(8)
    };
    let (models, lang, prob) = select_and_load(&args, &packs, &vad_path, &pcm, threads)?;
    let mut tr = Transcription::new(&models, &lang, args.beam.max(1))
        .map_err(|e| format!("初始化识别失败: {e}"))?;
    tr.push(&pcm);
    tr.finish();
    let used_lang = tr.lang().to_string();
    let mut words: Vec<Word> = Vec::new();
    for piece in tr.by_ref() {
        words.extend(piece);
    }
    drop(tr);
    drop(models);
    let segments = build_segments(&words);
    if segments.is_empty() {
        return Err("语音识别未得到任何字幕内容".to_string());
    }
    Ok(render_json(&used_lang, prob, duration, &segments))
}

fn parse_args() -> Result<Args, String> {
    parse_args_from(std::env::args().skip(1))
}

fn parse_args_from<I: Iterator<Item = String>>(mut it: I) -> Result<Args, String> {
    let mut audio: Option<PathBuf> = None;
    let mut model_dir: Option<PathBuf> = None;
    let mut models_raw: Option<String> = None;
    let mut language = String::from("auto");
    let mut threads = 0usize;
    let mut beam = DEFAULT_BEAM;
    while let Some(arg) = it.next() {
        let mut next_value = |name: &str| {
            it.next()
                .ok_or_else(|| format!("{name} 缺少参数值（{USAGE}）"))
        };
        match arg.as_str() {
            "--model-dir" => model_dir = Some(PathBuf::from(next_value("--model-dir")?)),
            "--models" => models_raw = Some(next_value("--models")?),
            "--language" => language = next_value("--language")?,
            "--threads" => {
                threads = next_value("--threads")?
                    .parse()
                    .map_err(|_| "--threads 需要正整数".to_string())?
            }
            "--beam" => {
                beam = next_value("--beam")?
                    .parse()
                    .map_err(|_| "--beam 需要正整数".to_string())?
            }
            other if other.starts_with("--") => {
                return Err(format!("未知参数 {other}（{USAGE}）"))
            }
            other => {
                if audio.is_some() {
                    return Err(format!("多余的参数 {other}（{USAGE}）"));
                }
                audio = Some(PathBuf::from(other));
            }
        }
    }
    let audio = audio.ok_or_else(|| format!("缺少音频文件参数（{USAGE}）"))?;
    let model_dir = model_dir.unwrap_or_else(|| PathBuf::from("."));
    let models = match models_raw {
        Some(raw) => split_model_names(&raw)?,
        None => scan_packs(&model_dir)?,
    };
    Ok(Args {
        audio,
        model_dir,
        models,
        language,
        threads,
        beam,
    })
}

fn valid_pack_name(name: &str) -> bool {
    let mut chars = name.chars();
    match chars.next() {
        Some(c) if c.is_ascii_alphanumeric() => {}
        _ => return false,
    }
    chars.all(|c| c.is_ascii_alphanumeric() || matches!(c, '-' | '_' | '.'))
}

fn split_model_names(raw: &str) -> Result<Vec<String>, String> {
    let mut out = Vec::new();
    for part in raw.split(',') {
        let name = part.trim();
        if name.is_empty() {
            continue;
        }
        if !valid_pack_name(name) {
            return Err(format!("ASR_MODEL 中的模型包名不合法: {name}"));
        }
        if !out.iter().any(|n| n == name) {
            out.push(name.to_string());
        }
    }
    if out.is_empty() {
        return Err("ASR_MODEL 为空：请配置 TinyASR 语言包（如 zh,en-ru-uk）".to_string());
    }
    Ok(out)
}

fn scan_packs(dir: &Path) -> Result<Vec<String>, String> {
    let entries = std::fs::read_dir(dir)
        .map_err(|e| format!("读取模型目录失败 {}: {e}", dir.display()))?;
    let mut names = Vec::new();
    for entry in entries.flatten() {
        let path = entry.path();
        if path.extension().and_then(|e| e.to_str()) == Some("tzf") {
            if let Some(stem) = path.file_stem().and_then(|s| s.to_str()) {
                names.push(stem.to_string());
            }
        }
    }
    names.sort();
    if names.is_empty() {
        return Err(format!(
            "模型目录 {} 中没有 .tzf 语言包（检查 ASR_MODEL / ASR_MODEL_DIR）",
            dir.display()
        ));
    }
    Ok(names)
}

fn resolve_packs(args: &Args) -> Result<Vec<Pack>, String> {
    let mut packs = Vec::with_capacity(args.models.len());
    for name in &args.models {
        let path = args.model_dir.join(format!("{name}.tzf"));
        if !path.is_file() {
            return Err(format!(
                "缺少模型包 {}（检查 ASR_MODEL 与 ASR_MODEL_DIR）",
                path.display()
            ));
        }
        packs.push(Pack {
            name: name.clone(),
            path,
        });
    }
    Ok(packs)
}

fn load_pack(pack: &Pack, vad: &Path) -> Result<Models, String> {
    Models::load_file(&pack.path, vad)
        .map_err(|e| format!("加载模型包 {} 失败: {e}", pack.name))
}

fn norm_lang(s: &str) -> String {
    s.trim().to_ascii_lowercase().replace('_', "-")
}

fn lang_matches(code: &str, want: &str) -> bool {
    let c = norm_lang(code);
    let w = norm_lang(want);
    if c.is_empty() || w.is_empty() {
        return false;
    }
    c == w
        || c.split('-').next() == Some(w.as_str())
        || w.split('-').next() == Some(c.as_str())
}

fn find_lang(models: &Models, want: &str) -> Option<String> {
    models
        .langs()
        .into_iter()
        .find(|code| lang_matches(code, want))
        .map(str::to_string)
}

fn select_and_load(
    args: &Args,
    packs: &[Pack],
    vad: &Path,
    pcm: &[f32],
    threads: usize,
) -> Result<(Models, String, f32), String> {
    let want = args.language.trim();
    if !(want.is_empty() || want.eq_ignore_ascii_case("auto")) {
        for pack in packs {
            let models = load_pack(pack, vad)?;
            if let Some(code) = find_lang(&models, want) {
                return Ok((models, code, 1.0));
            }
        }
        let mut avail = Vec::new();
        for pack in packs {
            let models = load_pack(pack, vad)?;
            avail.push(format!("{}: {}", pack.name, models.langs().join("/")));
        }
        return Err(format!(
            "模型包不含语言 {want}（已配置 {}）；请把包含该语言的包加入 ASR_MODEL（如 en-ru-uk、ja、ko）",
            avail.join("；")
        ));
    }

    // 自动检测：tinylid 在已配置模型包的语言里选一个，再用对应包识别
    let lid_path = args.model_dir.join("tinylid.bin");
    if !lid_path.is_file() {
        return Err(format!(
            "缺少语言识别模型 {}（ASR_LANG 留空自动检测时需要；也可显式设置 ASR_LANG）",
            lid_path.display()
        ));
    }
    let vad_bytes = std::fs::read(vad).map_err(|e| format!("读取 VAD 模型失败: {e}"))?;
    let mut lid = lid::Model::from_file(&lid_path).map_err(|e| format!("加载 tinylid 失败: {e}"))?;
    lid.set_vad(&vad_bytes)
        .map_err(|e| format!("tinylid 初始化 VAD 失败: {e}"))?;
    lid.set_threads(threads);

    let mut candidates: Vec<String> = Vec::new();
    for pack in packs {
        let models = load_pack(pack, vad)?;
        for code in models.langs() {
            if !candidates.iter().any(|c| c == code) {
                candidates.push(code.to_string());
            }
        }
    }
    let cand_refs: Vec<&str> = candidates.iter().map(String::as_str).collect();
    let (detected, prob) = lid.detect(pcm, &cand_refs).ok_or_else(|| {
        format!(
            "语种识别失败：未检测到语音，或语言不在已配置模型包（{}）中",
            packs
                .iter()
                .map(|p| p.name.as_str())
                .collect::<Vec<_>>()
                .join(", ")
        )
    })?;
    drop(lid);
    for pack in packs {
        let models = load_pack(pack, vad)?;
        if let Some(code) = find_lang(&models, &detected) {
            return Ok((models, code, prob));
        }
    }
    Err(format!("语种识别结果 {detected} 不在已配置模型包中"))
}

fn read_wav_16k_mono_s16(path: &Path) -> Result<Vec<f32>, String> {
    let data = std::fs::read(path).map_err(|e| format!("读取音频失败 {}: {e}", path.display()))?;
    parse_wav_16k_mono_s16(&data)
}

fn parse_wav_16k_mono_s16(data: &[u8]) -> Result<Vec<f32>, String> {
    if data.len() < 12 || &data[0..4] != b"RIFF" || &data[8..12] != b"WAVE" {
        return Err("音频不是 WAV 文件（需要 16kHz 单声道 16-bit PCM WAV）".to_string());
    }
    let mut pos = 12usize;
    let mut fmt: Option<(u16, u16, u32, u16)> = None;
    let mut pcm: Option<&[u8]> = None;
    while pos + 8 <= data.len() && (fmt.is_none() || pcm.is_none()) {
        let id = &data[pos..pos + 4];
        let size = u32::from_le_bytes([data[pos + 4], data[pos + 5], data[pos + 6], data[pos + 7]])
            as usize;
        let body_start = pos + 8;
        let body_end = body_start.saturating_add(size).min(data.len());
        if id == b"fmt " && body_end - body_start >= 16 {
            let b = &data[body_start..body_end];
            fmt = Some((
                u16::from_le_bytes([b[0], b[1]]),
                u16::from_le_bytes([b[2], b[3]]),
                u32::from_le_bytes([b[4], b[5], b[6], b[7]]),
                u16::from_le_bytes([b[14], b[15]]),
            ));
        } else if id == b"data" {
            pcm = Some(&data[body_start..body_end]);
        }
        pos = body_end.saturating_add(size & 1);
    }
    let (format, channels, rate, bits) = fmt.ok_or("WAV 缺少 fmt 块")?;
    if format != 1 || channels != 1 || rate != SAMPLE_RATE || bits != 16 {
        return Err(format!(
            "不支持的 WAV 格式（format={format} channels={channels} rate={rate} bits={bits}）；需要 16kHz 单声道 16-bit PCM"
        ));
    }
    let pcm = pcm.ok_or("WAV 缺少 data 块")?;
    Ok(pcm
        .chunks_exact(2)
        .map(|c| f32::from(i16::from_le_bytes([c[0], c[1]])) / 32768.0)
        .collect())
}

fn is_sentence_end(c: char) -> bool {
    matches!(c, '.' | '!' | '?' | '。' | '！' | '？' | '…' | '；' | ';')
}

fn is_cjk_end(c: char) -> bool {
    matches!(c, '。' | '！' | '？' | '…' | '；')
}

/// 把 TinyASR 的词（带标点、join 标记）归并成 ytstudy 的句级分段：
/// 句末标点（英文至少 8 字符、中文至少 4 字符才切，避免 "Mr." 被拆开）、≥0.8s 停顿、≥120 字符或 ≥20s 强制切分。
fn build_segments(words: &[Word]) -> Vec<Segment> {
    let mut out = Vec::new();
    let mut text = String::new();
    let mut chars = 0usize;
    let mut start = 0.0f32;
    for (i, w) in words.iter().enumerate() {
        if text.is_empty() {
            start = w.start;
        } else if !w.join {
            text.push(' ');
            chars += 1;
        }
        text.push_str(&w.text);
        chars += w.text.chars().count();
        let next_gap = words
            .get(i + 1)
            .map(|n| n.start - w.end)
            .unwrap_or(f32::INFINITY);
        let last = i + 1 == words.len();
        let tail = w.text.trim_end().chars().last();
        let ends_sentence = tail.map(is_sentence_end).unwrap_or(false);
        let cjk_end = tail.map(is_cjk_end).unwrap_or(false);
        let close = last
            || next_gap >= 0.8
            || (ends_sentence && (chars >= 8 || (cjk_end && chars >= 4)))
            || chars >= 120
            || (w.end - start) >= 20.0;
        if close {
            let trimmed = text.trim().to_string();
            if !trimmed.is_empty() {
                let end = if w.end > start { w.end } else { start + 0.01 };
                out.push(Segment {
                    start,
                    end,
                    text: trimmed,
                });
            }
            text.clear();
            chars = 0;
        }
    }
    out
}

fn json_escape(s: &str) -> String {
    let mut out = String::with_capacity(s.len() + 2);
    for c in s.chars() {
        match c {
            '"' => out.push_str("\\\""),
            '\\' => out.push_str("\\\\"),
            '\n' => out.push_str("\\n"),
            '\r' => out.push_str("\\r"),
            '\t' => out.push_str("\\t"),
            c if (c as u32) < 0x20 => out.push_str(&format!("\\u{:04x}", c as u32)),
            c => out.push(c),
        }
    }
    out
}

fn render_json(lang: &str, prob: f32, duration: f64, segments: &[Segment]) -> String {
    let mut out = format!(
        "{{\"language\":\"{}\",\"language_probability\":{:.3},\"duration\":{:.2},\"segments\":[",
        json_escape(lang),
        prob,
        duration
    );
    for (i, s) in segments.iter().enumerate() {
        if i > 0 {
            out.push(',');
        }
        out.push_str(&format!(
            "{{\"start\":{:.2},\"end\":{:.2},\"text\":\"{}\"}}",
            s.start,
            s.end,
            json_escape(&s.text)
        ));
    }
    out.push_str("]}");
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    fn word(text: &str, start: f32, end: f32, join: bool) -> Word {
        Word {
            text: text.to_string(),
            start,
            end,
            join,
        }
    }

    #[test]
    fn segments_keep_abbreviation_and_split_sentences() {
        let ws = vec![
            word("Mr.", 0.0, 0.3, false),
            word("Quilter", 0.35, 0.9, false),
            word("is", 0.95, 1.1, false),
            word("here.", 1.15, 1.6, false),
            word("Next", 3.0, 3.4, false),
            word("sentence.", 3.45, 4.0, false),
        ];
        let segs = build_segments(&ws);
        assert_eq!(segs.len(), 2);
        assert_eq!(segs[0].text, "Mr. Quilter is here.");
        assert_eq!(segs[1].text, "Next sentence.");
        assert!((segs[0].start - 0.0).abs() < 1e-6 && (segs[0].end - 1.6).abs() < 1e-6);
    }

    #[test]
    fn segments_cjk_join_without_spaces() {
        let ws = vec![
            word("今天", 0.0, 0.4, false),
            word("天气", 0.4, 0.8, true),
            word("不错。", 0.8, 1.2, true),
            word("我们", 1.5, 1.9, false),
            word("走吧。", 1.9, 2.3, true),
        ];
        let segs = build_segments(&ws);
        assert_eq!(segs.len(), 2);
        assert_eq!(segs[0].text, "今天天气不错。");
        assert_eq!(segs[1].text, "我们走吧。");
    }

    #[test]
    fn segments_split_on_pause_and_max_length() {
        let ws = vec![
            word("one", 0.0, 0.2, false),
            word("two", 0.3, 0.5, false),
            word("three", 1.6, 1.8, false),
        ];
        let segs = build_segments(&ws);
        assert_eq!(segs.len(), 2);
        assert_eq!(segs[0].text, "one two");
        assert_eq!(segs[1].text, "three");

        let many: Vec<Word> = (0..130)
            .map(|i| word("字", i as f32 * 0.1, i as f32 * 0.1 + 0.1, true))
            .collect();
        let segs = build_segments(&many);
        assert!(segs.len() >= 2);
        assert!(segs.iter().all(|s| s.text.chars().count() <= 120));
    }

    #[test]
    fn lang_matching_handles_variants() {
        assert!(lang_matches("zh", "zh"));
        assert!(lang_matches("zh", "zh-Hans"));
        assert!(lang_matches("en-US", "en"));
        assert!(lang_matches("uz-Cyrl", "uz"));
        assert!(!lang_matches("en", "zh"));
        assert!(!lang_matches("", "en"));
    }

    #[test]
    fn model_names_validated() {
        assert_eq!(
            split_model_names(" zh , en-ru-uk ").unwrap(),
            vec!["zh".to_string(), "en-ru-uk".to_string()]
        );
        assert!(split_model_names("").is_err());
        assert!(split_model_names("../etc/passwd").is_err());
        assert!(split_model_names("zh/../x").is_err());
    }

    #[test]
    fn wav_parsing_skips_extra_chunks() {
        // RIFF/WAVE + fmt(16) + LIST(4) + data(2 samples)
        let mut wav = Vec::new();
        wav.extend_from_slice(b"RIFF");
        wav.extend_from_slice(&0u32.to_le_bytes());
        wav.extend_from_slice(b"WAVE");
        wav.extend_from_slice(b"fmt ");
        wav.extend_from_slice(&16u32.to_le_bytes());
        wav.extend_from_slice(&1u16.to_le_bytes()); // PCM
        wav.extend_from_slice(&1u16.to_le_bytes()); // mono
        wav.extend_from_slice(&16000u32.to_le_bytes());
        wav.extend_from_slice(&32000u32.to_le_bytes());
        wav.extend_from_slice(&2u16.to_le_bytes());
        wav.extend_from_slice(&16u16.to_le_bytes());
        wav.extend_from_slice(b"LIST");
        wav.extend_from_slice(&4u32.to_le_bytes());
        wav.extend_from_slice(b"INFO");
        wav.extend_from_slice(b"data");
        wav.extend_from_slice(&4u32.to_le_bytes());
        wav.extend_from_slice(&1000i16.to_le_bytes());
        wav.extend_from_slice(&(-1000i16).to_le_bytes());
        let pcm = parse_wav_16k_mono_s16(&wav).unwrap();
        assert_eq!(pcm.len(), 2);
        assert!((pcm[0] - 1000.0 / 32768.0).abs() < 1e-6);
        assert!((pcm[1] + 1000.0 / 32768.0).abs() < 1e-6);

        // 非 16k 单声道应报错
        let mut bad = wav.clone();
        bad[24] = 2; // channels = 2
        assert!(parse_wav_16k_mono_s16(&bad).is_err());
        assert!(parse_wav_16k_mono_s16(b"not a wav").is_err());
    }

    #[test]
    fn parse_args_matches_go_argv() {
        let argv = [
            "a.wav",
            "--model-dir",
            "/m",
            "--models",
            "zh,en-ru-uk",
            "--language",
            "zh",
            "--threads",
            "4",
        ];
        let a = parse_args_from(argv.iter().map(|s| s.to_string())).unwrap();
        assert_eq!(a.audio, PathBuf::from("a.wav"));
        assert_eq!(a.model_dir, PathBuf::from("/m"));
        assert_eq!(a.models, vec!["zh".to_string(), "en-ru-uk".to_string()]);
        assert_eq!(a.language, "zh");
        assert_eq!(a.threads, 4);
        assert_eq!(a.beam, DEFAULT_BEAM);

        // Go 在未设置 ASR_LANG / ASR_THREADS 时的参数
        let a = parse_args_from(["a.wav", "--model-dir", "/m", "--models", "zh", "--language", "auto"].iter().map(|s| s.to_string())).unwrap();
        assert_eq!(a.language, "auto");
        assert_eq!(a.threads, 0);
        assert!(parse_args_from(["--models", "zh"].iter().map(|s| s.to_string())).is_err());
        assert!(parse_args_from(["a.wav", "--bogus"].iter().map(|s| s.to_string())).is_err());
    }

    #[test]
    fn json_output_is_escaped() {
        let segs = vec![Segment {
            start: 0.1,
            end: 1.2,
            text: "say \"hi\"\n".to_string(),
        }];
        let json = render_json("en", 0.987, 1.5, &segs);
        assert!(json.contains("\"language\":\"en\""));
        assert!(json.contains("\"text\":\"say \\\"hi\\\"\\n\""));
        assert!(json.contains("\"language_probability\":0.987"));
    }
}
