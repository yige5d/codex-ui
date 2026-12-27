#!/usr/bin/env bash
# 把 codex-ui 打成飞牛 fnOS 的 .fpk 安装包。
#
#   ./packaging/fnos/build.sh            # 构建并签名（需要已导入 fnpack 开发者证书）
#   ./packaging/fnos/build.sh --nosign   # 本机调试用签名跳过（不要分发）
#
# 产物：packaging/fnos/dist/CodexUI-<版本>.fpk
# 版本：可用环境变量 V=0.1.10 覆盖，manifest 里的 version 会同步改写。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
V="${V:-0.1.10}"
NOSIGN=0
if [[ "${1:-}" == "--nosign" ]]; then NOSIGN=1; fi
if ! command -v fnpack >/dev/null 2>&1; then
    echo "找不到 fnpack（飞牛开发者工具），请先安装 fnpack 1.3+" >&2
    exit 1
fi

cd "$ROOT"
echo "==> 构建单二进制（V=$V）"
make release V="$V"

STAGE="$ROOT/packaging/fnos/dist/CodexUI"
rm -rf "$STAGE"
mkdir -p "$STAGE"
cp -a "$ROOT/packaging/fnos/CodexUI/." "$STAGE/"
mkdir -p "$STAGE/app/bin" "$STAGE/app/share"
install -m 0755 "$ROOT/bin/codexui" "$STAGE/app/bin/codexui"
cp "$ROOT/LICENSE" "$ROOT/NOTICE" "$ROOT/THIRD_PARTY_NOTICES.md" "$STAGE/app/share/"
sed -i -E "s/^version[[:space:]]*=.*/version                    = ${V}/" "$STAGE/manifest"
find "$STAGE" -name .DS_Store -delete

echo "==> 打包 fpk"
cd "$STAGE"
if [[ "$NOSIGN" == "1" ]]; then
    fnpack build --nosign
else
    fnpack build
fi
mkdir -p "$ROOT/packaging/fnos/dist"
mv -f "$STAGE/CodexUI.fpk" "$ROOT/packaging/fnos/dist/CodexUI-${V}.fpk"
echo "==> 完成：$ROOT/packaging/fnos/dist/CodexUI-${V}.fpk"
