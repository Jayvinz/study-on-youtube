#!/usr/bin/env python3
"""Local speech recognition with faster-whisper (CPU, int8).

Reads an audio file, prints one JSON object on stdout:
{"language": "...", "language_probability": ..., "duration": ..., "segments": [{"start": 0.0, "end": 1.0, "text": "..."}]}
Progress/log lines from dependencies go to stderr.
"""

import argparse
import json
import os
import sys
import wave


def load_audio(path):
    """16k mono s16le WAV → float32 numpy array（绕过 PyAV 版本差异）；其它格式交给 faster-whisper 解码。"""
    if not path.lower().endswith(".wav"):
        return path
    try:
        with wave.open(path, "rb") as w:
            if w.getnchannels() == 1 and w.getsampwidth() == 2 and w.getframerate() == 16000:
                import numpy as np
                frames = w.readframes(w.getnframes())
                return np.frombuffer(frames, dtype=np.int16).astype(np.float32) / 32768.0
    except Exception:
        pass
    return path


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("audio")
    parser.add_argument("--model", default="small")
    parser.add_argument("--model-dir", default="")
    parser.add_argument("--language", default="")
    parser.add_argument("--compute-type", default="int8")
    parser.add_argument("--threads", type=int, default=0)
    args = parser.parse_args()

    from faster_whisper import WhisperModel

    kwargs = {"device": "cpu", "compute_type": args.compute_type or "int8"}
    model_ref = args.model
    if args.model_dir:
        os.makedirs(args.model_dir, exist_ok=True)
        # 预下载模型统一放在 <ASR_MODEL_DIR>/<ASR_MODEL>/（如 models/small/model.bin）
        local_dir = os.path.join(args.model_dir, args.model)
        if not os.path.isdir(model_ref) and os.path.isfile(os.path.join(local_dir, "model.bin")):
            model_ref = local_dir
        elif not os.path.isdir(model_ref):
            kwargs["download_root"] = args.model_dir
            # 已缓存时避免联网检查（HF 直连不通时不会卡住）
            try:
                from faster_whisper.utils import download_model
                model_ref = download_model(args.model, output_dir=args.model_dir, local_files_only=True)
            except Exception:
                model_ref = args.model
    if args.threads and args.threads > 0:
        kwargs["cpu_threads"] = args.threads

    model = WhisperModel(model_ref, **kwargs)
    lang = (args.language or "").strip()
    if lang.lower() in ("", "auto"):
        lang = None

    audio = load_audio(args.audio)

    def run(vad_filter):
        seg_iter, info = model.transcribe(
            audio,
            language=lang,
            beam_size=5,
            vad_filter=vad_filter,
            vad_parameters={"min_silence_duration_ms": 500} if vad_filter else None,
            condition_on_previous_text=False,
        )
        return list(seg_iter), info

    raw_segments, info = run(True)
    if not raw_segments:
        # 音乐/哼唱等被 VAD 过滤时退回整段识别，避免空字幕
        raw_segments, info = run(False)

    segments = []
    for seg in raw_segments:
        text = (seg.text or "").strip()
        if not text:
            continue
        start = round(float(seg.start), 2)
        end = round(float(seg.end), 2)
        segments.append({"start": start, "end": end, "text": text})

    out = {
        "language": info.language or lang or "",
        "language_probability": float(info.language_probability or 0),
        "duration": float(info.duration or 0),
        "segments": segments,
    }
    json.dump(out, sys.stdout, ensure_ascii=False)
    sys.stdout.write("\n")
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except KeyboardInterrupt:
        sys.exit(130)
