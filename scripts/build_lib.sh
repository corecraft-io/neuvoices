#!/usr/bin/env bash
# 构建 libneutts（来自 runtime/ 子模块，需先 git submodule update --init --recursive）
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
RT="$ROOT/runtime/runtime"
BUILD="$RT/build"

if [ ! -f "$RT/CMakeLists.txt" ]; then
  echo "缺少 runtime 源码：请先执行 git submodule update --init --recursive" >&2
  exit 1
fi

git -C "$ROOT/runtime" submodule update --init --depth 1 >/dev/null 2>&1 || true

cmake -S "$RT" -B "$BUILD" \
  -DCMAKE_BUILD_TYPE=Release \
  -DNEUTTS_SHARED=ON \
  -DNEUTTS_TELEMETRY_DEFAULT=0
cmake --build "$BUILD" -j --config Release

# 把动态库复制到干净的 native/lib：Go 的 cgo 会拒绝 -L 目录树中存在 .spec 文件的路径
# （build/ 里含 ICU 源码打包文件 icu.spec），因此不能直接链接 build 目录。
mkdir -p "$ROOT/native/lib"
cp "$BUILD"/libneutts.* "$ROOT/native/lib/"

echo "libneutts 构建完成：$ROOT/native/lib/libneutts.$( [ "$(uname)" = "Darwin" ] && echo dylib || echo so )"
