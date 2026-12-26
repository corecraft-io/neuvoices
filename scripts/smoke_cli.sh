#!/usr/bin/env bash
# CLI 烟雾测试：单条 / 流式 / 批量 txt / 批量 jsonl / 单条失败隔离 / 克隆与复用。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

if [ ! -x bin/neuvoices ]; then
  go build -o bin/neuvoices ./cmd/neuvoices
fi

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

fail() {
  echo "FAIL: $*" >&2
  exit 1
}

check_wav() {
  local file="$1"
  [ -s "$file" ] || fail "输出文件为空: $file"
  [ "$(head -c 4 "$file")" = "RIFF" ] || fail "不是有效 WAV: $file"
  local size
  size="$(wc -c < "$file")"
  [ "$size" -gt 4000 ] || fail "文件过小: $file ($size bytes)"
  echo "OK  $file ($size bytes)"
}

NEUTRAL=--neural-engine=off

echo "== 1. 单条合成 =="
./bin/neuvoices synth --text "Hello from the CLI smoke test." --voice amelia --language en \
  --output "$TMP/single.wav" $NEUTRAL
check_wav "$TMP/single.wav"

echo "== 2. 流式合成 =="
./bin/neuvoices synth --text "Streaming smoke test with several words to make multiple chunks." --voice amelia \
  --stream --output "$TMP/stream.wav" $NEUTRAL
check_wav "$TMP/stream.wav"

echo "== 3. 批量（txt）=="
printf 'Line one in English.\n' > "$TMP/batch.txt"
./bin/neuvoices synth --input "$TMP/batch.txt" --voice amelia --language en --out-dir "$TMP/batch" $NEUTRAL
check_wav "$TMP/batch/0001_en_amelia.wav"

echo "== 4. 批量（jsonl）=="
printf '{"text":"JSONL job.","voice":"amelia","language":"en","output":"j.wav"}\n' > "$TMP/jobs.jsonl"
./bin/neuvoices synth --input "$TMP/jobs.jsonl" --out-dir "$TMP/jsonl" $NEUTRAL
check_wav "$TMP/jsonl/j.wav"

echo "== 5. 批量中单条失败不应中断且退出码为 1 =="
printf '{"text":"Good one.","voice":"amelia"}\n{"text":"Bad voice.","voice":"nobody"}\n' > "$TMP/bad.jsonl"
if ./bin/neuvoices synth --input "$TMP/bad.jsonl" --out-dir "$TMP/bad" $NEUTRAL >/dev/null 2>&1; then
  fail "存在失败任务时退出码应为 1"
fi
check_wav "$TMP/bad/0001_en_amelia.wav"

echo "== 6. 克隆与复用（需要 ../output/clone_ref.wav）=="
REF="$(cd .. && pwd)/output/clone_ref.wav"
if [ -f "$REF" ]; then
  TRANSCRIPT="The quick brown fox jumps over the lazy dog while the sun sets behind the quiet hills."
  ./bin/neuvoices clone --name smoke_voice --audio "$REF" --transcript "$TRANSCRIPT" \
    --say "Smoke test of the cloned voice." --data-dir "$TMP/data" --out-dir "$TMP/clone" $NEUTRAL
  [ -s "$TMP/data/voices/local/smoke_voice.mtv" ] || fail "缺少 .mtv"
  [ -s "$TMP/data/voices/local/smoke_voice.json" ] || fail "缺少 sidecar json"
  check_wav "$TMP/clone/smoke_voice_01.wav"

  ./bin/neuvoices clone --name reused --audio "$TMP/data/voices/local/smoke_voice.mtv" \
    --transcript "$TRANSCRIPT" --say "Reused voice file." --out-dir "$TMP/reuse" $NEUTRAL
  check_wav "$TMP/reuse/reused_01.wav"

  ./bin/neuvoices voices --data-dir "$TMP/data" | grep -q smoke_voice || fail "voices 未列出克隆音色"
  echo "OK  voices 列出克隆音色"
else
  echo "SKIP 参考录音 $REF 不存在，跳过克隆测试"
fi

echo "== 7. version =="
./bin/neuvoices version

echo "== 参数错误应返回退出码 2 =="
set +e
./bin/neuvoices synth --text "x" --output /tmp/unused.wav --input "$TMP/batch.txt" >/dev/null 2>&1
rc=$?
set -e
[ "$rc" -eq 2 ] || fail "参数错误退出码应为 2，实际 $rc"
echo "OK  参数错误退出码 2"

echo "CLI 烟雾测试全部通过"
