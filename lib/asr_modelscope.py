#!/usr/bin/env python3
"""Optional ModelScope Studio ASR provider (gradio_api protocol).

Requires MODELSCOPE_API_TOKEN (passed via env, never argv). Defaults target
https://gswyhq-glm-asr-nano-2512.api-inference.modelscope.net (GLM-ASR-Nano-2512
studio, Fun-ASR-Nano + Qwen3-ForcedAligner). The studio's ASR tab returns plain
text; timestamps come from its SRT generation API. API names are auto-discovered
from /gradio_api/config, or override with MODELSCOPE_ASR_API / MODELSCOPE_SRT_API.

Prints one JSON object on stdout, same shape as lib/asr.py:
{"language": "...", "language_probability": 0, "duration": ..., "segments": [{"start": 0.0, "end": 1.0, "text": "..."}]}
"""

import argparse
import datetime
import json
import mimetypes
import os
import re
import sys
import urllib.error
import urllib.request
import uuid


def request(method, url, token, data=None, headers=None, timeout=300):
    hdrs = {"Authorization": "Bearer " + token}
    if headers:
        hdrs.update(headers)
    req = urllib.request.Request(url, data=data, headers=hdrs, method=method)
    return urllib.request.urlopen(req, timeout=timeout)


def get_json(url, token, timeout=60):
    with request("GET", url, token, timeout=timeout) as resp:
        return json.loads(resp.read().decode("utf-8"))


def post_json(url, token, payload, timeout=120):
    body = json.dumps(payload).encode("utf-8")
    with request("POST", url, token, data=body, headers={"Content-Type": "application/json"}, timeout=timeout) as resp:
        raw = resp.read().decode("utf-8")
    return json.loads(raw) if raw.strip() else {}


def upload_file(base, token, audio_path):
    boundary = "----ytstudy" + uuid.uuid4().hex
    mime = mimetypes.guess_type(audio_path)[0] or "application/octet-stream"
    filename = os.path.basename(audio_path)
    with open(audio_path, "rb") as f:
        content = f.read()
    parts = [
        f"--{boundary}\r\n".encode(),
        f'Content-Disposition: form-data; name="files"; filename="{filename}"\r\n'.encode(),
        f"Content-Type: {mime}\r\n\r\n".encode(),
        content,
        f"\r\n--{boundary}--\r\n".encode(),
    ]
    body = b"".join(parts)
    url = base + "/gradio_api/upload"
    with request("POST", url, token, data=body, headers={"Content-Type": f"multipart/form-data; boundary={boundary}"}, timeout=300) as resp:
        uploaded = json.loads(resp.read().decode("utf-8"))
    if not isinstance(uploaded, list) or not uploaded:
        raise RuntimeError("ModelScope 上传音频失败")
    return uploaded[0]


def call_api(base, token, api_name, data, timeout=1200):
    start = post_json(f"{base}/gradio_api/call/{api_name}", token, {"data": data}, timeout=120)
    event_id = start.get("event_id")
    if not event_id:
        raise RuntimeError(f"ModelScope 调用 {api_name} 未返回 event_id: {start}")
    last = None
    with request("GET", f"{base}/gradio_api/call/{api_name}/{event_id}", token, timeout=timeout) as stream:
        for raw in stream:
            line = raw.decode("utf-8", errors="replace").rstrip("\r\n")
            if line.startswith("data: ") and line != "data: null":
                last = line[6:]
            elif line.startswith("event: error"):
                last = None
    if last is None:
        raise RuntimeError(f"ModelScope 调用 {api_name} 未收到结果")
    try:
        return json.loads(last)
    except json.JSONDecodeError:
        return last


def discover_apis(config, asr_api, srt_api):
    deps = [d for d in (config.get("dependencies") or []) if d.get("api_name")]
    names = [str(d["api_name"]) for d in deps]
    if not asr_api:
        cand = [n for n in names if re.search(r"(^|/|_)(asr|transcrib|recogniz)", n, re.I)]
        asr_api = cand[0] if cand else ""
    if not srt_api:
        cand = [n for n in names if re.search(r"srt|subtitle|caption", n, re.I)]
        srt_api = cand[0] if cand else ""
    return asr_api, srt_api


def build_args(config, dependency, audio_path, language):
    comps = {c.get("id"): c for c in (config.get("components") or [])}
    file_data = {
        "path": audio_path,
        "orig_name": os.path.basename(audio_path),
        "mime_type": mimetypes.guess_type(audio_path)[0] or "audio/wav",
        "meta": {"_type": "gradio.FileData"},
    }
    args = []
    used_file = False
    for cid in dependency.get("inputs") or []:
        comp = comps.get(cid) or {}
        ctype = str(comp.get("type") or "").lower()
        props = comp.get("props") or {}
        if not used_file and ("audio" in ctype or "file" in ctype or re.search(r"音频|audio|语音", str(props.get("label") or ""), re.I)):
            args.append(file_data)
            used_file = True
        elif "language" in str(props.get("label") or "").lower() or "语言" in str(props.get("label") or ""):
            args.append(language or "auto")
        else:
            val = props.get("value")
            args.append(val if val is not None else "")
    if not used_file:
        args.insert(0, file_data)
    return args


def extract_text(value):
    if value is None:
        return ""
    if isinstance(value, str):
        return value
    if isinstance(value, list):
        return "\n".join(x for x in (extract_text(v) for v in value) if x)
    if isinstance(value, dict):
        for key in ("text", "value", "srt", "data"):
            if key in value:
                t = extract_text(value[key])
                if t:
                    return t
        return ""
    return str(value)


def parse_time(s):
    s = s.strip().replace(",", ".")
    h, m, rest = s.split(":")
    return int(h) * 3600 + int(m) * 60 + float(rest)


def parse_srt(text):
    text = text.replace("\ufeff", "").replace("\r\n", "\n").replace("\r", "\n")
    segments = []
    for block in re.split(r"\n\s*\n", text):
        lines = [ln.strip() for ln in block.split("\n") if ln.strip()]
        if len(lines) < 3:
            continue
        time_idx = next((i for i, ln in enumerate(lines) if "-->" in ln), -1)
        if time_idx < 0 or time_idx + 1 >= len(lines):
            continue
        left, right = lines[time_idx].split("-->", 1)
        try:
            start = parse_time(left)
            end = parse_time(right)
        except Exception:
            continue
        body = " ".join(lines[time_idx + 1:]).strip()
        body = re.sub(r"<[^>]+>", "", body).strip()
        if body:
            segments.append({"start": round(start, 2), "end": round(end, 2), "text": body})
    return segments


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("audio")
    ap.add_argument("--base-url", required=True)
    ap.add_argument("--asr-api", default="")
    ap.add_argument("--srt-api", default="")
    ap.add_argument("--language", default="")
    args = ap.parse_args()

    token = os.environ.get("MODELSCOPE_API_TOKEN", "").strip()
    if not token:
        print("ASR_PROVIDER=modelscope-studio 需要设置 MODELSCOPE_API_TOKEN", file=sys.stderr)
        return 2

    base = args.base_url.rstrip("/")
    config = get_json(base + "/gradio_api/config", token, timeout=60)
    asr_api, srt_api = discover_apis(config, args.asr_api, args.srt_api)
    if not srt_api:
        print("未找到 SRT 生成 API；可用 MODELSCOPE_SRT_API 指定（可用 API：" +
              ", ".join(d.get("api_name", "") for d in config.get("dependencies") or [] if d.get("api_name")) + "）",
              file=sys.stderr)
        return 2

    uploaded = upload_file(base, token, args.audio)
    deps = {d.get("api_name"): d for d in (config.get("dependencies") or []) if d.get("api_name")}

    # ASR 纯文本接口先跑一遍（保留其输出作为语言判断/降级信息），时间戳以 SRT 接口为准
    asr_text = ""
    if asr_api and asr_api in deps:
        payload = build_args(config, deps[asr_api], uploaded, args.language)
        try:
            res = call_api(base, token, asr_api, payload)
            asr_text = extract_text(res)
        except Exception as e:
            print(f"[modelscope] ASR API {asr_api} 调用失败，继续尝试 SRT：{e}", file=sys.stderr)

    srt_payload = build_args(config, deps[srt_api], uploaded, args.language)
    srt_res = call_api(base, token, srt_api, srt_payload)
    srt_text = extract_text(srt_res)
    segments = parse_srt(srt_text)
    if not segments and asr_text:
        print("SRT 接口返回内容无法解析时间戳，且纯文本接口无时间轴", file=sys.stderr)
        return 2
    if not segments:
        print("ModelScope 返回的 SRT 为空或无法解析", file=sys.stderr)
        return 2

    duration = max(seg["end"] for seg in segments)
    out = {
        "language": args.language or "",
        "language_probability": 0,
        "duration": duration,
        "segments": segments,
        "provider": "modelscope-studio",
        "raw_text": asr_text[:4000],
    }
    json.dump(out, sys.stdout, ensure_ascii=False)
    sys.stdout.write("\n")
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except KeyboardInterrupt:
        sys.exit(130)
