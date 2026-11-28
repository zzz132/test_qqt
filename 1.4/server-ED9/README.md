# QQ堂开发协作仓库

## 当前开发分支（2026-10-22）

QQ堂各窗口后续统一基于远端 `dev/dev_1.3` 开始工作，完成并验证的修改提交到该分支。原工作树和未完成修改保留；推送前整合目标分支的最新内容，使用正常非强制推送。此前默认提交到 `main` 的约定由本条接续，历史提交与发布记录保留。详见 [仓库协作约定](AGENTS.md)。

切换源码分支不代表安装或部署。正式服当前禁止部署；本地资源优先、紫水晶新特效排除及既有验证边界继续有效。

当前基线来自 2026-09-16 的本地源码 `qqt-src-9yue15`，用于管理员之间同步服务端、启动器与客户端补丁工具的修改。

## 2026-10-01 更新与下载

累计功能与修复已合入 main：400 房间、日志限量、糖币显示与余额、键位保存、挂机卡加成叠加、4:3 渲染、GM 封号/封 IP、排行榜、探险安全结算、探险经验隔离、多人 UDP 同步及 Boss 掉落修复。团队原有网管奖励、房间管理和 Boss 准入改动保留。

[完整客户端与服务端 R2 安装包／ZIP](https://github.com/qqtang-dev-team/qqtang-dev/releases/tag/v2026.10.01-r2-sync-boss)。该测试发布固定于 `800339a`，不代表此后 main 的每项改动都已重新打包；下载页包含校验值和待实机验收项。

## 内容

- `cmd/`：服务端、启动器及补丁工具入口。
- `internal/`：协议、游戏规则、任务、合成、婚姻、存档及自动化测试。
- `configs/`：本地开发默认配置和 AI 模型；配置中的初始账号是示例数据。
- `data/`：规则与道具目录数据。
- `scripts/`、`deploy/`、`docs/`：构建脚本、部署模板和技术资料。

玩家数据库、后台认证文件、日志和生成的安装包不纳入此仓库。构建所需的固定客户端基线和依赖放在 `build-assets/`。请勿提交生产环境密码或账号存档。

## 开发

需要 Go 1.26 或兼容版本。基础构建与测试：

```sh
go test ./...
go build -o qqt-server.exe ./cmd/qqt-server
```

启用 ONNX AI 的构建需要 CGO、C 编译器及对应平台 ONNX Runtime：

```sh
go test -tags onnxruntime ./...
go build -tags onnxruntime -trimpath -o qqt-server.exe ./cmd/qqt-server
```

原版客户端基线、TP-free 输入、Python 字节码工具、道具和宠物 ZIP、Windows/Linux ONNX 运行库、固定高清输入、登录页手写字体和 Inno Setup 6.7.3 现已纳入仓库。打包前运行 `python scripts/verify-build-inputs.py --check-archives` 检查缺失、哈希和 ZIP 完整性；发行脚本自动检查依赖，并默认使用仓库内的高清输入、字体和安装器编译器。文件来源、其他工具链要求及本机配置见 [构建依赖说明](docs/build-dependencies.md)。Go/C++ 编译器和系统 SDK 仍需在构建机配置。

## 协作

当前安装包的配置与独立补丁已补充在 [部署快照](deployment/9yue15/README.md)，历史交接资料在 `docs/history/`。这部分包含源码树之外的修改，恢复时须一并参考。

统一后的基准以“9月15日最新客户端”现用包为准，根目录 configs、data 已同步其配置。详细来源、恢复范围和限制见 [统一基线说明](docs/统一基线说明-20260916.md)。

首次提交为共同基线。后续修改基于 `origin/dev/dev_1.3`，在既有工作树接续或建立任务分支，验证后提交到 `dev/dev_1.3`。提交说明中记录修改原因、影响范围和验证结果；保留其他窗口与远端的新改动。

源码现有许可证及第三方声明保留在 `LICENSE` 与 `THIRD_PARTY_NOTICES.md`。
