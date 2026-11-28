#!/bin/bash
# Build only. Does not install the App, launch Wine/game, install tools, or disable Gatekeeper.
set -euo pipefail
export PATH=/usr/bin:/bin:/usr/sbin:/sbin
ROOT="$(cd "$(dirname "$0")" && pwd)"
APP="$ROOT/堂屿旧梦测试服.app"
MODE="${1:-dmg}"
case "$MODE" in check|dmg) ;; *) echo 'Usage: Finalize-On-Mac.command [check|dmg]' >&2; exit 1;; esac
[ "$(uname -s)" = Darwin ] || { echo '此步骤需要 Mac。Windows 组装结果不是已验证的 DMG。' >&2; exit 1; }
STAGE='' MOUNT='' WORK=''
finish() {
    status=$?; trap - EXIT
    if [ -n "$MOUNT" ]; then hdiutil detach "$MOUNT" >/dev/null 2>&1 || true; fi
    # Only remove directories allocated by this invocation under the fixed temporary root.
    for dir in "$STAGE" "$WORK"; do case "$dir" in /private/tmp/qqt-mac-test.*) rm -rf -- "$dir";; esac; done
    [ "$status" -eq 0 ] || echo '未完成。请保留输出错误；不要将此候选标为 Mac 运行通过。' >&2
    if [ -t 0 ] && [ "${QQT_NO_PAUSE:-0}" != 1 ]; then printf '\n按回车关闭窗口。'; read -r _answer || true; fi
    exit "$status"
}
trap finish EXIT
(cd "$ROOT" && shasum -a 256 -c immutable-inputs.sha256 >/dev/null)
plutil -lint "$APP/Contents/Info.plist"
[ "$(/usr/libexec/PlistBuddy -c 'Print :CFBundleIdentifier' "$APP/Contents/Info.plist")" = com.hjqqt.client.test ]
[ "$(/usr/libexec/PlistBuddy -c 'Print :CFBundleShortVersionString' "$APP/Contents/Info.plist")" = 1.3 ]
VERSION=$(/usr/libexec/PlistBuddy -c 'Print :CFBundleVersion' "$APP/Contents/Info.plist")
DEST="$ROOT/QQTang-Mac-Test-v1.3-$VERSION.dmg"
if [ "$MODE" = dmg ] && [ -e "$DEST" ]; then echo 'DMG 已存在，请使用新的构建目录。' >&2; exit 1; fi
bash -n "$APP/Contents/Resources/launch.sh"
(cd "$APP/Contents/Resources/ClientPayload" && shasum -a 256 -c ../client-files.sha256 >/dev/null)
EXPECTED=7990a26fb2b081258bad8b49c641fc1743a716e601238fec7139eb9abdc9cb50
ACTUAL=$(shasum -a 256 "$APP/Contents/Resources/Wine/bin/wineserver" | awk '{print $1}')
[ "$EXPECTED" = "$ACTUAL" ] || { echo 'Wine 引擎校验失败。' >&2; exit 1; }
echo '客户端载荷、测试服标识、版本和 Wine 校验通过。'
[ "$MODE" != check ] || exit 0
command -v xcrun >/dev/null
xcrun --find clang >/dev/null
WORK=$(mktemp -d /private/tmp/qqt-mac-test.XXXXXX)
STAGE=$(mktemp -d /private/tmp/qqt-mac-test.XXXXXX)
for cpu in arm64 x86_64; do
    xcrun clang -arch "$cpu" -mmacosx-version-min=11.0 -fobjc-arc -O2 -Wall -framework Cocoa \
        "$ROOT/Sources/Launcher.m" -o "$WORK/Launcher-$cpu"
done
lipo -create "$WORK/Launcher-arm64" "$WORK/Launcher-x86_64" -output "$WORK/Launcher"
lipo -verify_arch arm64 x86_64 "$WORK/Launcher"
cp "$WORK/Launcher" "$APP/Contents/MacOS/Launcher"
chmod 755 "$APP/Contents/MacOS/Launcher" "$APP/Contents/Resources/launch.sh"
codesign --force --sign - "$APP"
codesign --verify --deep --strict "$APP"
ditto "$APP" "$STAGE/堂屿旧梦测试服.app"
cp "$ROOT/安装与打包说明.txt" "$STAGE/安装说明.txt"
ln -s /Applications "$STAGE/Applications"
# Freeze the signed App and compare the actual mounted DMG byte for byte.
(cd "$APP" && find . -type f -exec shasum -a 256 {} \; | LC_ALL=C sort) >"$ROOT/signed-app.sha256"
hdiutil create -volname '堂屿旧梦测试服 v1.3' -srcfolder "$STAGE" -format UDZO "$DEST"
hdiutil verify "$DEST"
mkdir "$WORK/mount"
hdiutil attach -readonly -nobrowse -mountpoint "$WORK/mount" "$DEST" >/dev/null
MOUNT="$WORK/mount"
codesign --verify --deep --strict "$MOUNT/堂屿旧梦测试服.app"
(cd "$MOUNT/堂屿旧梦测试服.app" && shasum -a 256 -c "$ROOT/signed-app.sha256" >/dev/null)
[ "$(readlink "$MOUNT/Applications")" = /Applications ]
hdiutil detach "$MOUNT"; MOUNT=''
(cd "$ROOT" && shasum -a 256 "$(basename "$DEST")") >"$DEST.sha256"
{
    printf 'status=dmg_created_and_mounted_verified\nmac_gameplay_tested=false\nsignature=ad-hoc\nnotarized=false\n'
    printf 'display_version=v1.3\ncompatibility_version=7\nserver_ip=152.136.174.65\n'
    printf 'build=%s\n' "$VERSION"
    sw_vers
    uname -m
    xcrun clang --version
} >"$ROOT/mac-finalization.txt"
echo "已生成并挂载校验：$DEST"
echo '这是本地签名候选；尚未验证 Mac 登录、对局或 Apple 公证。'
