#!/usr/bin/env bash
# 个人自用：构建未签名 fpk（不用于分发）。
#
# 与 build.sh --nosign 的区别：必须显式给版本号，且默认拒绝覆盖已存在的同版本
# 产物，避免把新包误当成旧版本安装。需要重建同版本时显式加 FORCE=1。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
V="${1:-${V:-}}"

if [[ -z "$V" ]]; then
    echo "必须显式指定版本号，避免同版本误装。" >&2
    echo "用法：$0 <版本>    或    V=<版本> $0" >&2
    echo "示例：$0 0.1.2" >&2
    exit 2
fi
if [[ ! "$V" =~ ^[0-9]+\.[0-9]+\.[0-9]+([.-][0-9A-Za-z.-]+)?$ ]]; then
    echo "版本号不合法：$V（需要类似 0.1.2 的格式）" >&2
    exit 2
fi

OUT="$ROOT/packaging/fnos/dist/CodexUI-${V}.fpk"
if [[ -e "$OUT" && "${FORCE:-0}" != "1" ]]; then
    echo "已存在同版本产物：$OUT" >&2
    echo "请递增版本号（例如 0.1.17）；确实要重建同版本请加 FORCE=1。" >&2
    exit 3
fi

echo "==> 构建个人自用未签名包：CodexUI ${V}（请勿对外分发）"
V="$V" "$ROOT/packaging/fnos/build.sh" --nosign

echo
echo "完成：$OUT"
echo "安装：飞牛应用中心 → 手动安装 → 选择上面的 fpk。"
echo "升级：请用新的版本号重新构建/安装；数据目录 /vol1/@appdata/CodexUI 会保留。"
