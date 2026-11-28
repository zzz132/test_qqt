# 第三方组件

本仓库的构建资源包含以下第三方组件：

- 1.4 的离线贴图构建使用 Zenju 的 xBRZ。源码保留原版权声明和许可证。[固定上游版本](https://github.com/atheros/xbrzscale/tree/a2d8dce723e8fab548bf8460b46eeebfc64abca6) · [许可文本](scripts/art-upscale-xbrz/upstream/License.txt)

- Microsoft ONNX Runtime 1.29.0，MIT License；许可文本位于 `build-assets/onnxruntime/LICENSE`。
- 注册 IP 风险快照使用 X4BNet 的机房／VPN 地址列表，MIT，许可位于 `internal/server/registrationip/X4B-LICENSE.txt`；Tor Project 公开出口地址，以及 Spamhaus DROP 网络列表。精确来源 URL、上游内容 SHA256、采集时间、到期时间、Spamhaus 原始版权／条款／数据时间保存在 `internal/server/registrationip/default-rules.json` 各条来源中；使用与刷新方式见 `docs/注册IP来源限制-20261017.md`。这些列表只是来源分类，不是对玩家作弊的认定。
- xdis 6.1.7，GPL；许可文本位于 `build-assets/pytools/xdis-6.1.7.dist-info/licenses/COPYING`。
- Click 8.4.2；许可文本位于 `build-assets/pytools/click-8.4.2.dist-info/licenses/LICENSE.txt`。
- Colorama 0.4.6；许可文本位于 `build-assets/pytools/colorama-0.4.6.dist-info/licenses/LICENSE.txt`。
- pefile 2024.8.26；许可文本位于 `build-assets/pytools/pefile-2024.8.26.dist-info/LICENSE`。
- six 1.17.0，MIT License；许可文本位于 `build-assets/pytools/six-1.17.0.dist-info/LICENSE`。
- Inno Setup 6.7.3，原始版权与许可保留于 `build-assets/inno-setup/6.7.3/license.txt`，仅作为构建工具使用。
- 字心坊小呀小布丁字体，来自用户提供的字体与 Inno Setup 补充包，权利归原字体权利方所有；仅用于生成登录面板图片，字体文件不随游戏客户端分发。补充包未附字体许可文本。

Go 模块依赖及其精确版本记录在 `go.mod`、`go.sum` 中。`build-assets/original-client` 保留构建使用的原始客户端基线，资源缓存与高清输入的来源记录见 `docs/build-dependencies.md`；这些原始游戏素材的权利仍归原权利方所有。
