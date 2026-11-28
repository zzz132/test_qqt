# 参与开发

公开仓库面向服务端、启动器、协议实现和静态客户端兼容补丁的开发。原始客户端、账号数据、日志、抓包和个人运行状态不得提交。

提交前从仓库根目录运行：

```powershell
go test ./... -count=1
go vet ./...
go build ./cmd/...
pwsh -File cmd/qqt-launcher-wpf/tests/smoke.ps1
```

修复应以源码、协议、抓包或可复现实验为依据。不要用现象猜测协议，也不要加入与当前风险无关的限制和配置。

完整发行包构建还需要：

- Go 1.26；
- Python 3.10 或更新版本；
- Windows AMD64 GCC（ONNX Runtime 的 CGO 构建）；
- Visual Studio Build Tools、MSBuild 和 .NET Framework 4.8 targeting pack；
- 构建 Linux 二进制时所需的 AMD64、ARM64 交叉 GCC。

两个静态客户端适配器的 NASM 源码位于 `scripts/asm/`，已生成的 4 KiB
载荷随 Go 源码一同版本化，普通构建不要求安装 NASM。修改汇编后安装 NASM 并运行：

```powershell
go generate ./internal/tooling/clientpatch
```

原始客户端的准备方法见 [client/original/README.md](client/original/README.md)，构建资源说明见 [build-assets/README.md](build-assets/README.md)。

从独立、干净的源码目录构建配套客户端和服务端 ZIP：

```powershell
pwsh -File scripts/build-release.ps1 -Name QQTang-20261001 -ClientServerIP 180.188.24.87 -PortableOnly
```

`-PortableOnly` 输出两份可解压使用的 ZIP，不要求 Inno Setup；默认构建仍输出安装程序。
服务器包包含 Windows、Linux AMD64 和 ARM64 二进制及对应运行库；只需要 Windows 时追加
`-WindowsOnly`。每份包的 `release-manifest.json` 保存源码版本及文件 SHA256。
新加密过图协议要求客户端与服务端成对升级，构建发行包本身不会部署公网服务器。

整合已核对的高清 UI 时，追加 `-HDAssetRoot "高清素材发行包的 runtime/client-patched 目录"`。
构建器只接入清单对应的原始 DIMG、索引和高清像素平面，不从素材包复制旧程序或个人数据。
索引、每份像素 SHA256 及原图逻辑几何必须与 `assets/dot-hd-20261001/manifest.json` 一致；
6 帧保留项不覆盖当前构建。发行证据 `runtime/patches/dot-hd-assets.json` 记录本次构建的正式渲染器哈希。

GNU Windows 编译器不支持部分中文临时路径时，追加 `-BuildTempDirectory "现有的英文构建临时目录"`。
它只设置构建进程的 TEMP、TMP 和 GOTMPDIR，不修改系统环境变量；Go 编译缓存仍沿用当前 GOCACHE。
