# 1.411配套ED9服务端源码

本分支将原`5a0976445e0e2de554967aac1b06407b5bcd7719`上的ED9覆盖层直接物化为普通源码，包含8个产品源文件与2个测试源文件，避免只保存干净S而遗漏实际编译时的Go overlay。

对应程序SHA-256为`ed9fefcb8afa6b2195da792c7ac92e5ab792f20f3e03581e708a1e0fd426d5a2`。逐文件身份及构建参数见[配对清单](release/1.411-server-ed9/source-profile.json)。源码上传未执行服务、部署、数据库操作或游戏联调。

本机测试母版另为ed85/c345，不能用本分支替代；全部组件关系见[1.411源码索引](https://github.com/qqtang-dev-team/qqtang-dev/blob/release/local-1.411-20261127/release/README-1.411.md)。
