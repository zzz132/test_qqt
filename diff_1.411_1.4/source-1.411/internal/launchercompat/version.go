// Package launchercompat owns the compatibility identity shared by the
// launcher controller and the login helper. It deliberately does not depend
// on Client.exe's legacy file version.
package launchercompat

// CurrentVersion is the compatibility version of the distributed launcher
// package. This value is synchronized by the release version tool.
// Increase it only when a server-side change requires a matching
// launcher/client package update.
const CurrentVersion uint32 = 12

// DefaultUpdateMessage is used when the server configuration does not supply
// a custom message.
const DefaultUpdateMessage = "客户端版本过旧，请下载并安装 1.4.1 客户端后再登录。"
