# 本机1.411源码索引

2026-11-27按用户授权归档本机已安装1.411的源码更新。此分支保存客户端完整仓库基线、实装增量、构建脚本和静态配对身份；不包含玩家库、口令、密钥、运行日志或安装/运行二进制。本次仅发布源码，没有部署或启动服务器。

## 三套源码及配对关系

| 内容 | GitHub分支 | 源码身份 |
| --- | --- | --- |
| 本机1.411客户端 | [release/local-1.411-20261127](https://github.com/qqtang-dev-team/qqtang-dev/tree/release/local-1.411-20261127) | `7ff78902`完整树，加R2的20个源文件、4个WPF覆盖文件、实际控制器catalog及树外生成/安装源码 |
| 本机测试母版服务端 | [release/local-1.411-server-20261127](https://github.com/qqtang-dev-team/qqtang-dev/tree/release/local-1.411-server-20261127) | 完整干净提交`ed85d0c88f8e8f01470f11ccd1ae37e83f6a477c`，对应游戏程序`c345ee7c…` |
| 43服配套ED9服务端 | [release/server-ed9-1.411-20261127](https://github.com/qqtang-dev-team/qqtang-dev/tree/release/server-ed9-1.411-20261127) | `5a097644`加已物化的8个产品源文件、2个测试源文件，配对程序`ed9fefcb…` |

根目录的服务端代码继承客户端基线7ff，不冒充当前本机ed85或43的ED9；需要相应服务器时使用上表独立分支。旧`dev/dev_1.3`与`dev/dev_1.4`不由本次上传覆盖。

客户端的显示/安装版本为1.411 / 1.4.1.1。保留的基线`VERSION`文件仍是1.4.1.0；实际WPF AssemblyInfo、原生标题及1.411构建包装更新均在本分支，不以修改历史基线版本文件伪造一次新构建。

## 实装更新范围

- 根源码已包括商城异出口鉴权、此前本机原生帧/碰撞/拾取修复，以及R2断连确认、登录提示、冒险等级展示等实际源改动。
- 当前控制器/helper使用的模块catalog已直接物化到`internal/clientmodulepolicy/catalog-20261018.json`；其原overlay及配对构建脚本另保存在`1.411-client/release-pair`。
- 实装WPF的4个文本覆盖位于`cmd/qqt-launcher-wpf/Client`，包括1.411标识、1.4.1.1 Assembly版本及源美术Resource声明；源PNG/icon继续由仓库既有资产提供。
- 当前QQTSection补丁生成器、Client.exe ST登录提示生成器、最终Python2.3界面合成脚本和R2完整/轻量安装源码保存在`1.411-client`原相对层级。
- 最终UI身份是`a998bfa6…`、`97363f91…`、`38a3f022…`。较早childapproved的`d0b6…/7c00…/e426…`不是当前实装UI。

逐文件来源与原始/LF规范化SHA-256见[源码输入清单](1.411-client/source-inputs.json)，当前主要安装组件的完整SHA-256见[配对身份](1.411-client/installed-components.json)。清单只记录产品身份，不包含二进制内容。自定义源码哈希与Git文本换行转换分开记录。

## 构建与复现边界

原生模块维持x86 ABI；游戏界面维持Python2.3兼容。控制器和登录helper的当前配对构建实际使用Go1.26.9、Windows amd64、CGO=0；不要沿用较早文案里helper为386的描述。helper构建需用`-X qqtang/internal/tooling/winlaunch.shopExpectedNativeSHA=<配对原生模块SHA>`绑定目标模块，不能省略。

本分支保存源码和原构建配方，未在此次上传中重新编译、运行游戏或重测历史夹具，不声称逐字节重建已通过。树外原始配方保留本机路径及交付布局，作为来源证据；不要把它们当成无资源、任意目录下即可直接执行的安装入口。

闭源旧引擎原始Client.exe/QQTSection、三份基础PYC、Python2.3运行库、美术/安装资源及已删构建driver属于外部复现输入，不随源码上传。最终UI算法保留了基础marshal载荷；`candidate/check-python23.exe`的精确原驱动源码尚未找到，不能把另一份compile-ui23.cpp冒认为它。完整包art-helper目录也不在当前可用输入中。

当前安装的登录公告文本与先前安装清单记录有一项差异，已在配对身份中如实记录，未借源码上传改变其内容。不能以同一个“1.411”显示号证明任意玩家整包和本机完全相同。

本次源码定位由GPT-6.1-Sol / xhigh分项复核，主窗口整合并独立检查来源、上传范围和远端身份。
