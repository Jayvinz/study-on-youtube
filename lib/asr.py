#!/usr/bin/env python3
"""Local speech recognition with faster-whisper (CPU, int8).

Reads an audio file, prints one JSON object on stdout:
{"language": "...", "language_probability": ..., "duration": ..., "segments": [{"start": 0.0, "end": 1.0, "text": "..."}]}
Progress/log lines from dependencies go to stderr.

长音频支持分块并行识别（--workers）：
  - 按 RMS 能量在每块目标边界附近寻找最安静的切点（约 400ms 窗口），避免从词中间切开；
  - 每块在独立进程中识别（Linux fork 共享音频内存，Windows 用 spawn），时间戳加上块偏移；
  - 未指定 --language 时，按各块「语音时长 × 语言概率」选出主语言，对语言判定不一致的块用主语言重跑一次。
"""

import argparse
import json
import multiprocessing
import os
import sys
import wave

# fork 模式下由父进程在创建进程池前赋值，子进程通过继承（写时复制）拿到同一份音频数组
_AUDIO = None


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


def _decode_full(path):
    """把音频解码为 16k mono float32 numpy 数组；失败返回 (None, 0) 由调用方回退单进程。"""
    try:
        audio = load_audio(path)
        if not isinstance(audio, str):
            return audio, 16000
        from faster_whisper.audio import decode_audio
        return decode_audio(path, sampling_rate=16000), 16000
    except Exception:
        return None, 0


def _transcribe(model, audio, lang):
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
    return raw_segments, info


def _pick_cuts(audio, sr, workers):
    """在等分目标点附近寻找最安静的时刻作为切点（返回采样点下标）。"""
    import numpy as np
    n = len(audio)
    dur = n / sr
    win = max(1, int(0.4 * sr))
    step = max(1, int(0.05 * sr))
    cuts = []
    for i in range(1, workers):
        target = int(n * i / workers)
        search = int(min(10.0, dur / workers / 3) * sr)
        lo = max(0, target - search)
        hi = min(n - win, target + search)
        if hi <= lo:
            cuts.append(target)
            continue
        best_p, best_v = target, None
        for p in range(lo, hi + 1, step):
            seg = audio[p:p + win]
            v = float(np.mean(seg * seg))
            if best_v is None or v < best_v - 1e-12 or (abs(v - best_v) <= 1e-12 and abs(p - target) < abs(best_p - target)):
                best_v, best_p = v, p
        cuts.append(best_p + win // 2)
    return cuts


def _worker_init(parent_pid):
    # 父进程被取消任务杀死时，让子进程自动收到 SIGTERM，避免留下孤儿识别进程
    try:
        import ctypes
        import signal as _sig
        libc = ctypes.CDLL("libc.so.6", use_errno=True)
        libc.prctl(1, int(_sig.SIGTERM))  # PR_SET_PDEATHSIG
        if parent_pid and os.getppid() != parent_pid:
            os._exit(1)
    except Exception:
        pass


def _worker(job):
    from faster_whisper import WhisperModel
    global _AUDIO
    audio = job.get("audio")
    if audio is None:
        audio = _AUDIO[job["start_sample"]:job["end_sample"]]
    model = WhisperModel(job["model_ref"], **job["model_kwargs"])
    raw_segments, info = _transcribe(model, audio, job.get("language") or None)
    offset = float(job.get("offset", 0.0))
    segments = []
    for seg in raw_segments:
        text = (seg.text or "").strip()
        if not text:
            continue
        segments.append({
            "start": round(offset + float(seg.start), 2),
            "end": round(offset + float(seg.end), 2),
            "text": text,
        })
    return {
        "index": job.get("index", 0),
        "language": info.language or job.get("language") or "",
        "language_probability": float(info.language_probability or 0),
        "duration": float(info.duration or 0),
        "segments": segments,
    }


def _run_jobs(jobs, workers, start_method):
    ctx = multiprocessing.get_context(start_method)
    pool = ctx.Pool(processes=workers, initializer=_worker_init, initargs=(os.getpid(),))
    try:
        return pool.map(_worker, jobs, chunksize=1)
    finally:
        try:
            pool.close()
        finally:
            pool.join()


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("audio")
    parser.add_argument("--model", default="small")
    parser.add_argument("--model-dir", default="")
    parser.add_argument("--language", default="")
    parser.add_argument("--compute-type", default="int8")
    parser.add_argument("--threads", type=int, default=0)
    parser.add_argument("--workers", type=int, default=0, help="并行识别的分块进程数；0=自动，1=单进程")
    args = parser.parse_args()

    from faster_whisper import WhisperModel

    base_kwargs = {"device": "cpu", "compute_type": args.compute_type or "int8"}
    model_ref = args.model
    if args.model_dir:
        os.makedirs(args.model_dir, exist_ok=True)
        # 预下载模型统一放在 <ASR_MODEL_DIR>/<ASR_MODEL>/（如 models/small/model.bin）
        local_dir = os.path.join(args.model_dir, args.model)
        if not os.path.isdir(model_ref) and os.path.isfile(os.path.join(local_dir, "model.bin")):
            model_ref = local_dir
        elif not os.path.isdir(model_ref):
            base_kwargs["download_root"] = args.model_dir
            # 已缓存时避免联网检查（HF 直连不通时不会卡住）
            try:
                from faster_whisper.utils import download_model
                model_ref = download_model(args.model, output_dir=args.model_dir, local_files_only=True)
            except Exception:
                model_ref = args.model

    lang = (args.language or "").strip()
    if lang.lower() in ("", "auto"):
        lang = None

    audio, sr = _decode_full(args.audio)
    duration = float(len(audio) / sr) if (audio is not None and sr) else 0.0
    cpu = os.cpu_count() or 4

    if args.workers and args.workers > 0:
        workers = args.workers
    elif duration < 60:
        workers = 1
    elif duration < 180:
        workers = min(2, max(1, cpu // 4))
    else:
        workers = min(4, max(1, cpu // 4))
    if audio is None or duration <= 0:
        workers = 1
    # 每块至少约 20 秒，避免短音频切出无意义的碎片
    workers = max(1, min(workers, int(duration // 20) or 1))

    full_duration = duration
    results = None

    if workers > 1:
        cuts = _pick_cuts(audio, sr, workers)
        bounds = [0] + [int(c) for c in cuts] + [len(audio)]
        n_chunks = len(bounds) - 1
        # 每进程线程数：显式 --threads 优先；默认约为「总核数的一半」均分到各进程（实测 16 核上 4×2 最优）
        if args.threads > 0:
            per_threads = args.threads
        else:
            per_threads = max(2, cpu // (n_chunks * 2))
        # 防止总线程数超过核数造成 CTranslate2 严重退化（如 4 进程 × 8 线程）
        if per_threads * n_chunks > cpu:
            per_threads = max(1, cpu // n_chunks)
        worker_kwargs = dict(base_kwargs)
        if per_threads > 0:
            worker_kwargs["cpu_threads"] = per_threads
        use_fork = "fork" in multiprocessing.get_all_start_methods()
        global _AUDIO
        if use_fork:
            _AUDIO = audio
        jobs = []
        for i in range(len(bounds) - 1):
            s0, s1 = bounds[i], bounds[i + 1]
            job = {
                "index": i,
                "model_ref": model_ref,
                "model_kwargs": worker_kwargs,
                "language": lang,
                "offset": s0 / sr,
                "start_sample": s0,
                "end_sample": s1,
            }
            if not use_fork:
                job["audio"] = audio[s0:s1]
            jobs.append(job)
        results = _run_jobs(jobs, len(jobs), "fork" if use_fork else "spawn")

        # 各块语言自动检测结果不一致时，用语音时长加权选出主语言并重跑异常块
        if lang is None:
            weights = {}
            for r in results:
                speech = sum(float(s["end"]) - float(s["start"]) for s in r["segments"])
                if speech <= 0:
                    continue
                w = weights.setdefault(r["language"], [0.0, 0.0])
                w[0] += speech
                w[1] += speech * r["language_probability"]
            if weights:
                chosen = max(weights.items(), key=lambda kv: kv[1][0])[0]
                for i, r in enumerate(results):
                    if r["language"] != chosen and r["segments"]:
                        job = dict(jobs[i])
                        job["language"] = chosen
                        results[i] = _worker(job)

        segments = []
        for r in results:
            segments.extend(r["segments"])
        segments.sort(key=lambda s: (s["start"], s["end"]))
        for i, seg in enumerate(segments):
            if seg["end"] <= seg["start"]:
                nxt = segments[i + 1]["start"] if i + 1 < len(segments) else None
                seg["end"] = nxt if (nxt is not None and nxt > seg["start"]) else round(seg["start"] + 3, 2)
            if full_duration and seg["end"] > full_duration:
                seg["end"] = round(full_duration, 2)
            if full_duration and seg["start"] > full_duration:
                seg["start"] = round(full_duration, 2)

        speech = sum(float(s["end"]) - float(s["start"]) for s in segments)
        chosen_lang, prob = "", 0.0
        if speech > 0:
            acc = {}
            for r in results:
                sp = sum(float(s["end"]) - float(s["start"]) for s in r["segments"])
                if sp <= 0:
                    continue
                a = acc.setdefault(r["language"], [0.0, 0.0])
                a[0] += sp
                a[1] += sp * r["language_probability"]
            if acc:
                chosen_lang = max(acc.items(), key=lambda kv: kv[1][0])[0]
                prob = acc[chosen_lang][1] / acc[chosen_lang][0]
        out = {
            "language": chosen_lang or lang or "",
            "language_probability": float(prob),
            "duration": float(full_duration or (sum(r["duration"] for r in results))),
            "segments": segments,
        }
        if not segments:
            # 分块没有产出时回退整段单进程识别
            results = None
        else:
            json.dump(out, sys.stdout, ensure_ascii=False)
            sys.stdout.write("\n")
            return 0

    # 单进程路径（短音频、--workers 1、无法解码或分块无产出回退）
    kwargs = dict(base_kwargs)
    if args.threads and args.threads > 0:
        kwargs["cpu_threads"] = args.threads
    model = WhisperModel(model_ref, **kwargs)
    audio_in = audio if audio is not None else load_audio(args.audio)
    raw_segments, info = _transcribe(model, audio_in, lang)

    segments = []
    for seg in raw_segments:
        text = (seg.text or "").strip()
        if not text:
            continue
        segments.append({
            "start": round(float(seg.start), 2),
            "end": round(float(seg.end), 2),
            "text": text,
        })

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
