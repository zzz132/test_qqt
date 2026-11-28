#!/bin/bash
set -euo pipefail
export PATH=/usr/bin:/bin:/usr/sbin:/sbin
RESOURCES="$(cd "$(dirname "$0")" && pwd)"
# Channel identity is fixed. Do not accept a production data-directory override.
DATA="$HOME/Library/Application Support/com.hjqqt.client.test/test"
mkdir -p "$DATA/Logs" "$DATA/Versions"
exec 3>&1
exec >>"$DATA/Logs/launcher.log" 2>&1
emit() { printf 'QQT_STARTUP_PROGRESS {"stage":"mac","message":"%s","discovering":true}\n' "$1" >&3; }
fail() { emit "$1"; exit 1; }
[ "$(uname -s)" = Darwin ] || fail '此客户端需要 macOS'
/usr/bin/arch -x86_64 /usr/bin/true || exit 72
LOCK="$DATA/launch.lock"
mkdir "$LOCK" 2>/dev/null || fail '测试服客户端正在运行或上次进程未退出，请先关闭后重试'
printf '%s\n' "$$" >"$LOCK/pid"
export WINEPREFIX="$DATA/Prefix"
export WINEARCH=win64 WINEDEBUG=-all MVK_CONFIG_LOG_LEVEL=0
export WINEDLLOVERRIDES='mshtml,winemenubuilder.exe=;d3d8=n,b'
export LANG=zh_CN.UTF-8 LC_ALL=zh_CN.UTF-8
export DYLD_FALLBACK_LIBRARY_PATH="$RESOURCES/Wine/lib:/usr/lib"
WINE="$RESOURCES/Wine/bin/wine"
SERVER="$RESOURCES/Wine/bin/wineserver"
VERSION='@QQT_BUILD_ID@'
CLIENT="$DATA/Versions/$VERSION"
CANCEL="$LOCK/cancel"
READY="$LOCK/ready"
CHILD='' TIMER='' WATCHER='' PREPARING=''
cleanup() {
    status=$?
    trap - EXIT TERM INT HUP
    : >"$CANCEL"
    for pid in "$TIMER" "$WATCHER"; do
        [ -z "$pid" ] || { kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; }
    done
    # WINEPREFIX is private to this channel and protected by the launch lock.
    "$SERVER" -k >/dev/null 2>&1 || true
    if [ -n "$CHILD" ]; then kill "$CHILD" 2>/dev/null || true; wait "$CHILD" 2>/dev/null || true; fi
    rm -f "$LOCK/pid" "$CANCEL" "$READY" "$LOCK/result.json"
    rmdir "$LOCK" 2>/dev/null || true
    exit "$status"
}
trap cleanup EXIT
trap 'exit 130' TERM INT HUP
wait_run() { "$@" & CHILD=$!; wait "$CHILD"; CHILD=''; }
# The shell owns the private prefix before acknowledging the Windows handshake.
PARENT=$PPID
( while kill -0 "$PARENT" 2>/dev/null; do sleep 2; done; kill -TERM "$$" 2>/dev/null || true ) & WATCHER=$!
# Provisioning includes copying and hashing the full payload; it has its own bound.
( sleep 1200; kill -TERM "$$" 2>/dev/null || true ) & TIMER=$!
emit '正在校验发行载荷'
wait_run /bin/bash -c 'cd "$1" && /usr/bin/shasum -a 256 -c "$2" >/dev/null' _ "$RESOURCES/ClientPayload" "$RESOURCES/client-files.sha256"
if [ ! -d "$CLIENT" ]; then
    AVAILABLE=$(df -Pk "$DATA" | awk 'END {print $4}')
    REQUIRED=$(( (@QQT_PAYLOAD_BYTES@ * 2 + 1073741824) / 1024 ))
    [ "$AVAILABLE" -gt "$REQUIRED" ] || fail '可用磁盘空间不足，无法准备测试服客户端'
    PREPARING="$DATA/Versions/.preparing-$VERSION-$$"
    [ ! -e "$PREPARING" ] || fail '准备目录已存在，请检查上次启动日志'
    emit '正在准备测试服独立运行目录'
    wait_run /usr/bin/ditto "$RESOURCES/ClientPayload" "$PREPARING"
    wait_run /bin/bash -c 'cd "$1" && /usr/bin/shasum -a 256 -c "$2" >/dev/null' _ "$PREPARING" "$RESOURCES/client-files.sha256"
    # Retain only the player's display/input settings; never migrate server endpoints or code.
    if [ -L "$DATA/Current" ] && [ -f "$DATA/Current/runtime/client-patched/config/GameCFG.ini" ]; then
        cp "$DATA/Current/runtime/client-patched/config/GameCFG.ini" "$PREPARING/runtime/client-patched/config/GameCFG.ini"
    fi
    mv "$PREPARING" "$CLIENT"
    PREPARING=''
fi
if [ ! -f "$DATA/.prefix-ready-$VERSION" ]; then
    emit '正在准备 Wine 和中文字体'
    wait_run "$WINE" wineboot.exe -u
    mkdir -p "$WINEPREFIX/drive_c/windows/Fonts"
    cp "$RESOURCES/Fonts/QQTangUI-Regular.ttf" "$RESOURCES/Fonts/QQTangUI-Bold.ttf" "$WINEPREFIX/drive_c/windows/Fonts/"
    wait_run "$WINE" regedit.exe /S "$RESOURCES/chinese-fonts.reg"
    touch "$DATA/.prefix-ready-$VERSION"
fi
ln -sfn "Versions/$VERSION" "$DATA/Current"
kill "$TIMER" 2>/dev/null || true; wait "$TIMER" 2>/dev/null || true; TIMER=''
if [ "${1:-}" = '--prepare-only' ]; then printf 'PREPARED\n' >&3; exit 0; fi
emit '正在检查客户端并连接测试服'
ROOT_WIN=$("$WINE" winepath.exe -w "$CLIENT" | tr -d '\r')
CANCEL_WIN=$("$WINE" winepath.exe -w "$CANCEL" | tr -d '\r')
READY_WIN=$("$WINE" winepath.exe -w "$READY" | tr -d '\r')
# The Cocoa parent keeps this shell alive; the watcher cleans this prefix if it disappears.
touch "$READY"
(
    sleep 480
    : >"$CANCEL"
    printf 'QQT_STARTUP_PROGRESS {"stage":"timeout","message":"启动超过 8 分钟，正在取消，请重试","discovering":true}\n' >&3
    sleep 10
    kill -TERM "$$" 2>/dev/null || true
) & TIMER=$!
cd "$CLIENT"
set +e
"$WINE" runtime/bin/qqt-launcher-core.exe -root "$ROOT_WIN" -action start-client -native-login \
    -startup-progress -startup-cancel "$CANCEL_WIN" -startup-ready "$READY_WIN" >"$LOCK/result.json" 2>&3 &
CHILD=$!
wait "$CHILD"; STATUS=$?; CHILD=''
set -e
kill "$TIMER" 2>/dev/null || true; wait "$TIMER" 2>/dev/null || true; TIMER=''
# Controller exit code AND JSON result are checked by Cocoa; never log account status JSON.
printf 'QQT_STARTUP_RESULT ' >&3
tr -d '\r\n' <"$LOCK/result.json" >&3
printf '\n' >&3
rm -f "$LOCK/result.json"
[ "$STATUS" -eq 0 ] || exit "$STATUS"
wait_run "$SERVER" -w
