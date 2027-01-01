#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""neuvoices 本地旁白流水线：分段合成 → 语速质检 → 长段拆块修复 → 拼轨/响度归一。

引擎二选一：
  - CLI（默认）：直接调用仓库的 bin/neuvoices（无需服务、无需鉴权，单次进程批量处理）。
  - API：设置 --api-url / NEUVOICES_BASE_URL 后调用本地 neuvoicesd 的 REST API
    （POST /api/v1/synthesize；需服务端配置 Auth.APIKey，并设置 NEUVOICES_API_KEY）。

用法：
  python3 neuvoices_narration.py synth --segments narration.json --out-dir audio/ --cap 2
  python3 neuvoices_narration.py check --segments narration.json --audio-dir audio/
  python3 neuvoices_narration.py fix   --segments narration.json --audio-dir audio/ --auto
  python3 neuvoices_narration.py mix   --segments narration.json --audio-dir audio/ \
      --out narration_full.wav --loudnorm -14
"""
import argparse
import json
import os
import re
import shutil
import subprocess
import sys
import time
import urllib.error as uerr
import urllib.request as ureq
import wave

RATE_LO, RATE_HI = 3.5, 8.0     # 中文有效字/秒：<3.5 判 SLOW，>8.0 判 FAST（正常约 5.2~6.0）
DEFAULT_CHUNK_MAX = 60          # 单块有效字数上限；控在 30 秒合成上限内
SEG_RETRY = 2
FFMPEG = shutil.which("ffmpeg") or "/usr/local/bin/ffmpeg"


def log(tag, msg):
    print(f"[{tag}] {msg}", flush=True)


def strip_proxies():
    """清除所有 *_PROXY：代理会劫持 127.0.0.1 本地服务请求。"""
    for k in list(os.environ):
        if k.upper().endswith("_PROXY"):
            os.environ.pop(k, None)
    os.environ["NO_PROXY"] = "127.0.0.1,localhost"
    os.environ["no_proxy"] = "127.0.0.1,localhost"


def find_root():
    """定位 neuvoices 仓库根目录：优先 NEUVOICES_ROOT，其次从脚本路径向上查找。"""
    env_root = os.environ.get("NEUVOICES_ROOT")
    if env_root:
        return os.path.abspath(os.path.expanduser(env_root))
    p = os.path.dirname(os.path.realpath(__file__))
    while True:
        if os.path.isfile(os.path.join(p, "go.mod")) and os.path.isdir(os.path.join(p, "cmd", "neuvoices")):
            return p
        parent = os.path.dirname(p)
        if parent == p:
            break
        p = parent
    for cand in (os.getcwd(), "/opt/neuvoices", "/usr/local/neuvoices"):
        if os.path.isfile(os.path.join(cand, "go.mod")) or os.path.isfile(os.path.join(cand, "bin", "neuvoices")):
            return os.path.abspath(cand)
    raise RuntimeError("找不到 neuvoices 仓库，请设置环境变量 NEUVOICES_ROOT=/path/to/neuvoices")


ROOT = find_root()
CLI_BIN = os.environ.get("NEUVOICES_BIN") or os.path.join(ROOT, "bin", "neuvoices")
if not os.path.isfile(CLI_BIN):
    CLI_BIN = shutil.which("neuvoices") or CLI_BIN


def first_existing(env_name, candidates):
    v = os.environ.get(env_name)
    if v:
        return v
    for c in candidates:
        if c and os.path.exists(c):
            return c
    return candidates[0] if candidates else ""


MODEL_DIR = first_existing("NEUVOICES_MODEL_DIR", [
    os.path.join(ROOT, "models"),
    os.path.join(os.path.dirname(ROOT), "neutts-mini-1"),
])
VOICES_DIR = first_existing("NEUVOICES_VOICES_DIR", [os.path.join(ROOT, "assets", "voices")])
FRONTEND_DATA_DIR = first_existing("NEUVOICES_FRONTEND_DATA_DIR", [os.path.join(ROOT, "assets", "neutts-data")])
DATA_DIR = first_existing("NEUVOICES_DATA_DIR", [os.path.join(ROOT, "data")])
REF_VOICES_DIR = os.path.abspath(os.path.join(os.path.dirname(os.path.realpath(__file__)),
                                              "..", "assets", "reference_voices"))


def ensure_reference_voices():
    """安装 skill 自带的男女参考音色（.mtv + .json）到 <data-dir>/voices/local，供 --voice 直接使用。"""
    if not os.path.isdir(REF_VOICES_DIR):
        return
    dst = os.path.join(DATA_DIR, "voices", "local")
    os.makedirs(dst, exist_ok=True)
    for name in ("zh_female_ref", "zh_male_ref"):
        for ext in (".mtv", ".json"):
            src_file = os.path.join(REF_VOICES_DIR, name + ext)
            dst_file = os.path.join(dst, name + ext)
            if os.path.isfile(src_file) and not os.path.isfile(dst_file):
                shutil.copy2(src_file, dst_file)


class ApiError(RuntimeError):
    def __init__(self, status, code, message):
        super().__init__(f"HTTP {status} {code}: {message}")
        self.status = status
        self.code = code
        self.message = message


def cli_common_args():
    args = []
    if MODEL_DIR:
        args += ["--model-dir", MODEL_DIR]
    if VOICES_DIR:
        args += ["--voices-dir", VOICES_DIR]
    if FRONTEND_DATA_DIR:
        args += ["--frontend-data-dir", FRONTEND_DATA_DIR]
    if DATA_DIR:
        args += ["--data-dir", DATA_DIR]
    return args


def api_base(args):
    return (getattr(args, "api_url", None) or os.environ.get("NEUVOICES_BASE_URL") or "").rstrip("/")


def api_key(args):
    return getattr(args, "api_key", None) or os.environ.get("NEUVOICES_API_KEY") or ""


def use_api(args):
    engine = getattr(args, "engine", "auto")
    if engine == "api":
        return True
    if engine == "cli":
        return False
    return bool(api_base(args))


def api_health(base):
    url = f"{base}/api/v1/health"
    try:
        with ureq.urlopen(url, timeout=5) as r:
            payload = json.loads(r.read().decode("utf-8", "ignore"))
        return payload.get("ok") is True and payload.get("engineReady") is True
    except Exception:
        return False


def api_synth(base, key, text, voice, language, seed, out_wav, timeout=120):
    payload = {"text": text, "language": language}
    if voice:
        payload["voice"] = voice
    if seed is not None:
        payload["seed"] = int(seed)
    headers = {"Content-Type": "application/json"}
    if key:
        headers["X-API-Key"] = key
    last = None
    for attempt in range(1 + SEG_RETRY):
        try:
            req = ureq.Request(base + "/api/v1/synthesize",
                               data=json.dumps(payload).encode("utf-8"),
                               headers=headers, method="POST")
            with ureq.urlopen(req, timeout=timeout) as r:
                audio = r.read()
            if len(audio) < 44 or audio[:4] != b"RIFF":
                last = f"返回非 WAV（{len(audio)}B）"
            else:
                tmp = out_wav + ".tmp"
                with open(tmp, "wb") as f:
                    f.write(audio)
                os.replace(tmp, out_wav)
                return True
        except uerr.HTTPError as e:
            body = e.read().decode("utf-8", "ignore")
            code, msg = "", body[:200]
            try:
                d = json.loads(body)
                code, msg = d.get("code", ""), d.get("message", msg)
            except Exception:
                pass
            last = f"HTTP {e.code} {code}: {msg}"
            if e.code in (400, 401, 403, 404):
                break
        except Exception as e:
            last = str(e)
        if attempt < SEG_RETRY:
            time.sleep(1.0)
    log("neuvoices", f"API 合成失败：{last}")
    return False


def load_segments(path):
    """读旁白段 JSON：兼容 list / {"segments":[...]} / {"items":[...]}。"""
    with open(path, encoding="utf-8") as f:
        d = json.load(f)
    raw = d if isinstance(d, list) else (d.get("segments") or d.get("items") or [])
    segs = []
    for i, s in enumerate(raw):
        sid = str(s.get("seg_id") or s.get("id") or f"{i + 1:03d}").strip()
        if not sid or sid in (".", "..") or "/" in sid or "\\" in sid:
            raise ValueError(f"非法分段 ID: {sid!r}")
        text = (s.get("text") or s.get("narr") or "").strip()
        segs.append({
            "id": sid,
            "text": text,
            "voice": (s.get("voice") or s.get("speaker") or "").strip(),
            "language": (s.get("language") or "").strip(),
            "seed": s.get("seed"),
            "pause_after_sec": float(s.get("pause_after_sec") or 0.0),
        })
    if not segs:
        raise ValueError(f"{path} 里没有旁白段")
    return segs


def count_chars(text):
    """有效字数：只数中文/字母/数字，忽略空白与标点。"""
    return len(re.findall(r"[\u4e00-\u9fffA-Za-z0-9]", text or ""))


def wav_info(path):
    try:
        with wave.open(path, "rb") as w:
            frames = w.getnframes()
            rate = w.getframerate()
            return {
                "duration": frames / float(rate) if rate else 0.0,
                "rate": rate,
                "channels": w.getnchannels(),
                "sampwidth": w.getsampwidth(),
            }
    except Exception:
        return None


def rate_of(path, text):
    info = wav_info(path)
    if not info or info["duration"] <= 0:
        return None, None
    return count_chars(text) / info["duration"], info["duration"]


def split_chunks(text, chunk_max=DEFAULT_CHUNK_MAX):
    """按句末标点分组，单句超限再按句内标点/硬切，保证每块 ≤ chunk_max 有效字数。"""
    parts = [p for p in re.split(r"(?<=[。！？!?；;])", text) if p.strip()]
    chunks, cur = [], ""
    for p in parts:
        if count_chars(p) > chunk_max:
            if cur:
                chunks.append(cur)
                cur = ""
            chunks.extend(_split_long(p, chunk_max))
            continue
        if count_chars(cur) + count_chars(p) <= chunk_max:
            cur += p
        else:
            if cur:
                chunks.append(cur)
            cur = p
    if cur:
        chunks.append(cur)
    return chunks


def _split_long(sent, chunk_max):
    subs = [s for s in re.split(r"(?<=[，,、：:])", sent) if s.strip()]
    out, cur = [], ""
    for s in subs:
        while count_chars(s) > chunk_max:
            if cur:
                out.append(cur)
                cur = ""
            # 按有效字符数硬切（保留标点）
            n, cut = 0, len(s)
            for idx, ch in enumerate(s):
                if re.match(r"[\u4e00-\u9fffA-Za-z0-9]", ch):
                    n += 1
                if n >= chunk_max:
                    cut = idx + 1
                    break
            out.append(s[:cut])
            s = s[cut:]
        if count_chars(cur) + count_chars(s) <= chunk_max:
            cur += s
        else:
            if cur:
                out.append(cur)
            cur = s
    if cur:
        out.append(cur)
    return out


def synth_one(args, text, voice, language, seed, out_wav):
    """合成单段到 out_wav；返回是否成功。"""
    if use_api(args):
        base = api_base(args)
        if not base:
            raise RuntimeError("缺少 API 地址：请设置 --api-url 或 NEUVOICES_BASE_URL")
        return api_synth(base, api_key(args), text, voice, language, seed, out_wav)
    if not os.path.isfile(CLI_BIN):
        raise RuntimeError(f"找不到 CLI：{CLI_BIN}（先在仓库执行 make cli，或设置 NEUVOICES_BIN）")
    cmd = [CLI_BIN, "synth"] + cli_common_args() + [
        "--text", text, "--language", language or "en", "--output", out_wav,
    ]
    if voice:
        cmd += ["--voice", voice]
    if seed is not None:
        cmd += ["--seed", str(seed)]
    for attempt in range(1 + SEG_RETRY):
        r = subprocess.run(cmd, capture_output=True, text=True)
        if r.returncode == 0 and os.path.isfile(out_wav) and os.path.getsize(out_wav) > 44:
            return True
        log("neuvoices", f"CLI 第{attempt + 1}次失败：{(r.stderr or r.stdout).strip()[:200]}")
        if attempt < SEG_RETRY:
            time.sleep(1.0)
    return False


# ---------------- 子命令 ----------------

def cmd_synth(args):
    strip_proxies()
    ensure_reference_voices()
    segs = load_segments(args.segments)
    if args.cap is not None:
        segs = segs[:args.cap]
    os.makedirs(args.out_dir, exist_ok=True)

    pending = []
    skipped = 0
    for s in segs:
        if not s["text"]:
            log("synth", f"{s['id']} 文本为空，跳过")
            continue
        out = os.path.join(args.out_dir, f"{s['id']}.wav")
        if not args.force and os.path.isfile(out) and os.path.getsize(out) > 44:
            skipped += 1
            continue
        pending.append(s)
    log("synth", f"段数={len(segs)} ｜ 待合成={len(pending)} ｜ 已跳过={skipped} ｜ "
                 f"引擎={'api' if use_api(args) else 'cli'}")

    failed = []
    t0 = time.time()
    if use_api(args):
        base = api_base(args)
        if not base:
            log("synth", "❌ API 模式需要 --api-url 或 NEUVOICES_BASE_URL")
            return 1
        if not api_health(base):
            log("synth", f"❌ 服务未就绪或未启动：{base}/api/v1/health（请确认 engineReady=true）")
            return 1
        for s in pending:
            out = os.path.join(args.out_dir, f"{s['id']}.wav")
            voice = s["voice"] or args.voice
            lang = s["language"] or args.language
            seed = s["seed"] if s["seed"] is not None else args.seed
            if api_synth(base, api_key(args), s["text"], voice, lang, seed, out):
                log("synth", f"{s['id']} ✅ {voice or 'default'}/{lang} → {out}")
            else:
                failed.append(s["id"])
    else:
        # CLI：一次进程批量合成（只加载一次模型）；失败/缺失段再逐段重试
        batch_path = os.path.join(args.out_dir, ".neuvoices_batch.json")
        jobs = []
        for s in pending:
            job = {"id": s["id"], "text": s["text"]}
            if s["voice"] or args.voice:
                job["voice"] = s["voice"] or args.voice
            if s["language"] or args.language:
                job["language"] = s["language"] or args.language
            seed = s["seed"] if s["seed"] is not None else args.seed
            if seed is not None:
                job["seed"] = int(seed)
            jobs.append(job)
        if jobs:
            with open(batch_path, "w", encoding="utf-8") as f:
                json.dump({"segments": jobs}, f, ensure_ascii=False, indent=2)
            if not os.path.isfile(CLI_BIN):
                log("synth", f"❌ 找不到 CLI：{CLI_BIN}（先执行 make cli 或设置 NEUVOICES_BIN）")
                return 1
            cmd = [CLI_BIN, "synth"] + cli_common_args() + [
                "--input", batch_path, "--out-dir", args.out_dir,
            ]
            if args.voice:
                cmd += ["--voice", args.voice]
            if args.language:
                cmd += ["--language", args.language]
            r = subprocess.run(cmd)
            if r.returncode != 0:
                log("synth", f"批量 CLI 返回码 {r.returncode}，逐段重试未完成项")
        for s in pending:
            out = os.path.join(args.out_dir, f"{s['id']}.wav")
            if os.path.isfile(out) and os.path.getsize(out) > 44:
                continue
            voice = s["voice"] or args.voice
            lang = s["language"] or args.language
            seed = s["seed"] if s["seed"] is not None else args.seed
            if synth_one(args, s["text"], voice, lang, seed, out):
                log("synth", f"{s['id']} ✅ 重试成功 → {out}")
            else:
                failed.append(s["id"])

    done = len(pending) - len(failed)
    log("synth", f"完成 {done}/{len(pending)} 段（跳过 {skipped}），失败 {failed}，"
                 f"耗时 {time.time() - t0:.1f}s")
    return 1 if failed else 0


def cmd_check(args):
    segs = load_segments(args.segments)
    rows = []
    for s in segs:
        wav = os.path.join(args.audio_dir, f"{s['id']}.wav")
        n = count_chars(s["text"])
        if not os.path.isfile(wav):
            rows.append({"seg": s["id"], "chars": n, "dur": None, "rate": None, "flag": "MISSING"})
            continue
        rate, dur = rate_of(wav, s["text"])
        r = round(rate, 2) if rate is not None else None
        flag = ("MISSING" if r is None else
                "SLOW" if r < args.rate_lo else
                "FAST" if r > args.rate_hi else "OK")
        rows.append({"seg": s["id"], "chars": n, "dur": round(dur, 2) if dur else None,
                     "rate": r, "flag": flag})
    bad = [r for r in rows if r["flag"] != "OK"]
    rates = [r["rate"] for r in rows if r["rate"]]
    avg = round(sum(rates) / len(rates), 2) if rates else 0
    if args.json:
        print(json.dumps({"avg_rate": avg, "bad": bad, "rows": rows}, ensure_ascii=False, indent=2))
    else:
        print(f"🎚️  语速校验 ｜ 正常约 5.2–6.0 ｜ 异常 <{args.rate_lo}(SLOW) / >{args.rate_hi}(FAST)")
        print(f"{'✅' if not bad else '⚠️'}  段数 {len(rows)} ｜ 均速 {avg} ｜ 异常 {len(bad)}\n")
        for r in (bad if args.slow_only else rows):
            if r["flag"] == "OK" and not args.slow_only:
                continue
            print(f"   {r['flag']:7s} {r['seg']}  {r['chars']} 字 / {r['dur']}s = {r['rate']} 字/秒")
        if bad:
            print(f"\n→ 用 fix 子命令按段拆块重合成："
                  f" --segments {args.segments} --audio-dir {args.audio_dir} --segs {' '.join(r['seg'] for r in bad)}")
    return 1 if bad else 0


def concat_wav_files(paths, out):
    """原生拼接同格式 PCM WAV（无外部依赖）；先写临时文件再原子替换。"""
    infos = []
    for p in paths:
        info = wav_info(p)
        if not info:
            raise RuntimeError(f"无法读取 WAV: {p}")
        infos.append((p, info))
    base = infos[0][1]
    tmp = out + ".tmp.wav"
    with wave.open(tmp, "wb") as w:
        w.setnchannels(base["channels"])
        w.setsampwidth(base["sampwidth"])
        w.setframerate(base["rate"])
        for p, info in infos:
            if (info["channels"], info["sampwidth"], info["rate"]) != (
                    base["channels"], base["sampwidth"], base["rate"]):
                raise RuntimeError(f"WAV 格式不一致，无法拼接：{p}")
            with wave.open(p, "rb") as r:
                w.writeframes(r.readframes(r.getnframes()))
    os.replace(tmp, out)


def cmd_fix(args):
    strip_proxies()
    ensure_reference_voices()
    segs = load_segments(args.segments)
    by_id = {s["id"]: s for s in segs}
    targets = list(args.segs)
    if args.auto:
        targets = []
        for s in segs:
            wav = os.path.join(args.audio_dir, f"{s['id']}.wav")
            if not os.path.isfile(wav):
                continue
            rate, _ = rate_of(wav, s["text"])
            if rate is not None and (rate < args.rate_lo or rate > args.rate_hi):
                targets.append(s["id"])
        log("fix", f"自动检出异常段 {targets}")
    if not targets:
        log("fix", "没有需要修复的段 ✅")
        return 0

    tmp_dir = os.path.join(args.audio_dir, ".fix_tmp")
    os.makedirs(tmp_dir, exist_ok=True)
    failed = []
    for sid in targets:
        s = by_id.get(sid)
        if not s:
            log("fix", f"{sid} 不在段表里，跳过")
            continue
        chunks = split_chunks(s["text"], args.chunk_max)
        log("fix", f"{sid}：{count_chars(s['text'])} 字 → {len(chunks)} 块 "
                   f"{[count_chars(c) for c in chunks]}")
        names = []
        ok = True
        for i, c in enumerate(chunks):
            chunk_wav = os.path.join(tmp_dir, f"c_{sid}_{i:02d}.wav")
            voice = s["voice"] or args.voice
            lang = s["language"] or args.language
            seed = s["seed"] if s["seed"] is not None else args.seed
            if not synth_one(args, c, voice, lang, seed, chunk_wav):
                log("fix", f"{sid} 第 {i} 块合成失败")
                ok = False
                break
            names.append(chunk_wav)
        if not ok:
            failed.append(sid)
            continue
        out = os.path.join(args.audio_dir, f"{sid}.wav")
        concat_wav_files(names, out)
        rate, dur = rate_of(out, s["text"])
        log("fix", f"{sid} ✅ {dur:.2f}s → {rate:.2f} 字/秒" if rate else f"{sid} ✅ 已重合成")
    return 1 if failed else 0


def cmd_mix(args):
    segs = load_segments(args.segments)
    out_dir_abs = os.path.dirname(os.path.abspath(args.out))
    os.makedirs(out_dir_abs, exist_ok=True)
    parts = []
    for s in segs:
        wav = os.path.join(args.audio_dir, f"{s['id']}.wav")
        if not os.path.isfile(wav):
            log("mix", f"⚠️ 缺少 {wav}，跳过")
            continue
        parts.append((wav, s["pause_after_sec"]))
    if not parts:
        log("mix", "❌ 没有可拼接的 wav")
        return 1

    base = wav_info(parts[0][0])
    tmp = os.path.abspath(args.out) + ".tmp.wav"
    with wave.open(tmp, "wb") as w:
        w.setnchannels(base["channels"])
        w.setsampwidth(base["sampwidth"])
        w.setframerate(base["rate"])
        frame_bytes = base["channels"] * base["sampwidth"]
        for wav, pause in parts:
            with wave.open(wav, "rb") as r:
                w.writeframes(r.readframes(r.getnframes()))
            if pause > 0:
                w.writeframes(b"\x00" * int(round(base["rate"] * pause)) * frame_bytes)
    os.replace(tmp, args.out)
    total = wav_info(args.out)["duration"]
    log("mix", f"拼接完成：{len(parts)} 段 → {args.out}（{total:.2f}s，{base['rate']}Hz）")

    if args.loudnorm is not None:
        if not os.path.isfile(FFMPEG):
            log("mix", "❌ 找不到 ffmpeg，无法执行 loudnorm")
            return 1
        norm = os.path.abspath(args.out) + ".norm.wav"
        af = f"loudnorm=I={args.loudnorm}:TP={args.tp}:LRA=11"
        cmd = [FFMPEG, "-y", "-v", "error", "-i", args.out, "-af", af,
               "-ar", str(base["rate"]), "-ac", str(base["channels"]),
               "-c:a", "pcm_s16le", norm]
        rc = subprocess.run(cmd, capture_output=True).returncode
        if rc != 0:
            log("mix", "❌ loudnorm 失败")
            return 1
        os.replace(norm, args.out)
        log("mix", f"loudnorm 完成：I={args.loudnorm} LUFS / TP={args.tp} dBFS")
    return 0


def main():
    ap = argparse.ArgumentParser(description="neuvoices 本地旁白流水线")
    sub = ap.add_subparsers(dest="cmd", required=True)

    def add_engine_args(p):
        p.add_argument("--engine", choices=["auto", "cli", "api"], default="auto",
                       help="auto: 设置了 --api-url/NEUVOICES_BASE_URL 则走 API，否则用 CLI")
        p.add_argument("--api-url", default=None, help="neuvoicesd 地址，如 http://127.0.0.1:8888")
        p.add_argument("--api-key", default=None, help="服务端 Auth.APIKey（或 NEUVOICES_API_KEY）")
        p.add_argument("--seed", type=int, default=None, help="全局固定种子（段内 seed 优先）")

    def add_defaults(p):
        p.add_argument("--voice", default="", help="默认音色；段内 voice/speaker 优先；留空按语言取首个内置音色")
        p.add_argument("--language", default="zh", help="默认语言代码（默认 zh）")

    p = sub.add_parser("synth", help="分段合成")
    p.add_argument("--segments", required=True)
    p.add_argument("--out-dir", required=True)
    p.add_argument("--cap", type=int, default=None, help="只处理前 N 段（冒烟）")
    p.add_argument("--force", action="store_true", help="覆盖已存在的 wav（默认跳过续跑）")
    add_defaults(p)
    add_engine_args(p)
    p.set_defaults(func=cmd_synth)

    p = sub.add_parser("check", help="语速质检")
    p.add_argument("--segments", required=True)
    p.add_argument("--audio-dir", required=True)
    p.add_argument("--rate-lo", type=float, default=RATE_LO)
    p.add_argument("--rate-hi", type=float, default=RATE_HI)
    p.add_argument("--json", action="store_true")
    p.add_argument("--slow-only", action="store_true")
    p.set_defaults(func=cmd_check)

    p = sub.add_parser("fix", help="长段拆块修复")
    p.add_argument("--segments", required=True)
    p.add_argument("--audio-dir", required=True)
    p.add_argument("--segs", nargs="*", default=[])
    p.add_argument("--auto", action="store_true")
    p.add_argument("--chunk-max", type=int, default=DEFAULT_CHUNK_MAX)
    p.add_argument("--rate-lo", type=float, default=RATE_LO)
    p.add_argument("--rate-hi", type=float, default=RATE_HI)
    add_defaults(p)
    add_engine_args(p)
    p.set_defaults(func=cmd_fix)

    p = sub.add_parser("mix", help="拼轨 + 可选 loudnorm")
    p.add_argument("--segments", required=True)
    p.add_argument("--audio-dir", required=True)
    p.add_argument("--out", required=True)
    p.add_argument("--loudnorm", type=float, default=None, help="目标 LUFS，如 -14")
    p.add_argument("--tp", type=float, default=-1.0)
    p.set_defaults(func=cmd_mix)

    args = ap.parse_args()
    try:
        return args.func(args)
    except Exception as e:
        log("neuvoices", f"❌ {e}")
        return 1


if __name__ == "__main__":
    sys.exit(main())
