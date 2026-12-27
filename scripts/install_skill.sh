#!/usr/bin/env bash
# 安装 neuvoices-tts skill 到全局 skill 目录（默认 ~/.agents/skills/neuvoices-tts，软链到仓库）。
# 安装后脚本会通过软链目标自动定位仓库根目录；也可用 NEUVOICES_ROOT 显式指定。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DEST_DIR="${NEUVOICES_SKILLS_DIR:-$HOME/.agents/skills}"
SRC="$ROOT/skills/neuvoices-tts"

if [ ! -f "$SRC/SKILL.md" ]; then
  echo "错误：找不到 skill 源目录 $SRC" >&2
  exit 1
fi
mkdir -p "$DEST_DIR"
ln -sfn "$SRC" "$DEST_DIR/neuvoices-tts"
echo "skill 已安装：$DEST_DIR/neuvoices-tts -> $SRC"
echo "可执行 chmod +x \"$SRC/scripts/neuvoices_narration.py\" 或直接用 python3 调用。"
