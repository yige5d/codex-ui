#!/usr/bin/env bash
# 备用方案：不经过飞牛应用中心，直接运行已编译的单二进制 codexui。
#
# 默认复用可写的 /vol1/@appdata/CodexUI（保留现有提供商/会话/Codex 登录态），
# 不可写时落到 $HOME/.codexui。连接方式为直连 TCP 端口（需在面板「设置 → 访问」
# 里开启端口访问并设置访问密码；端口默认 3141）。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
BIN="${CODEXUI_BIN:-$ROOT/bin/codexui}"

if [[ ! -x "$BIN" ]]; then
    echo "找不到可执行文件：$BIN" >&2
    echo "先在仓库根目录构建：make release V=0.1.2" >&2
    exit 1
fi

DEFAULT_DATA="$HOME/.codexui"
if [[ -z "${CODEXUI_DATA_DIR:-}" && -w "/vol1/@appdata/CodexUI" ]]; then
    DEFAULT_DATA="/vol1/@appdata/CodexUI"
fi
DATA_DIR="${CODEXUI_DATA_DIR:-$DEFAULT_DATA}"
mkdir -p "$DATA_DIR"

export CODEXUI_DATA_DIR="$DATA_DIR"
export CODEXUI_CLAUDE_HOME="${CODEXUI_CLAUDE_HOME:-$DATA_DIR/claude}"
export CODEXUI_CODEX_HOME="${CODEXUI_CODEX_HOME:-$DATA_DIR/codex/home}"
export CODEXUI_CODEX_VERSIONS="${CODEXUI_CODEX_VERSIONS:-$DATA_DIR/codex/versions}"
export CODEXUI_ADMIN_SOCK="${CODEXUI_ADMIN_SOCK:-$DATA_DIR/standalone.sock}"
export CODEXUI_TCP_HOST="${CODEXUI_TCP_HOST:-0.0.0.0}"

echo "==> 直接运行：$BIN"
echo "    数据目录：$DATA_DIR"
echo "    TCP 绑定：$CODEXUI_TCP_HOST（端口与访问密码在面板「设置 → 访问」里配置）"
echo "    如应用中心版仍在运行，请先在应用中心停止它，避免共用数据目录。"
echo "    临时本机诊断可加参数：--debug=127.0.0.1:3456"
exec "$BIN" "$@"
