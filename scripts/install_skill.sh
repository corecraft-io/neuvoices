#!/usr/bin/env bash
# 安装 neuvoices-tts 与 mili-tts skill 到全局 skill 目录（默认 ~/.agents/skills，软链到仓库）。
# 安装后脚本会通过软链目标自动定位仓库根目录；也可用 NEUVOICES_ROOT 显式指定。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DEST_DIR="${NEUVOICES_SKILLS_DIR:-$HOME/.agents/skills}"

mkdir -p "$DEST_DIR"
for name in neuvoices-tts mili-tts; do
  SRC="$ROOT/skills/$name"
  if [ ! -f "$SRC/SKILL.md" ]; then
    echo "错误：找不到 skill 源目录 $SRC" >&2
    exit 1
  fi
  ln -sfn "$SRC" "$DEST_DIR/$name"
  echo "skill 已安装：$DEST_DIR/$name -> $SRC"
done

echo "neuvoices-tts 入口：python3 \"$ROOT/skills/neuvoices-tts/scripts/neuvoices_narration.py\" --help"
echo "mili-tts 入口：node \"$ROOT/skills/mili-tts/scripts/mili_tts.mjs\" help"
echo "mili-tts 已内置 assets（模型 + WASM），可复制 skills/mili-tts 目录直接独立分发。"
