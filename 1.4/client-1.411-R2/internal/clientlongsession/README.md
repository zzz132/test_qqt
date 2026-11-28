# QQ堂可选长局观察器

构建：`CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o qqt-client-monitor.exe ./cmd/qqt-client-monitor`（Windows amd64）。不依赖 Python、不启动游戏或服务端。将 EXE 放在安装根的“诊断工具”下，禁止放进 `runtime/client-patched`，以免被当作清单外游戏模块。

最小运行：`qqt-client-monitor.exe --root "客户端安装根" --output "不存在的新会话目录"`。只查询该根解析 junction 后的确切 `runtime/client-patched/Client.exe`，每五秒自动等待/发现用户手动启动的同根客户端。身份为 PID 和原生 creation FILETIME；最多保留 16 个生命周期。既有输出目录一律拒绝覆盖。默认等待和采样合计四小时，`--duration` 最大十二小时，`--interval` 范围五秒至一分钟。

`--native-counter` 默认关闭。打开时复用 `scripts/diagnose-client-sync.py` 的 PPP SHA256、双接口/双嵌入 peer vtable、八个 peer 的 pending-send 偏移和双读稳定性检查。所有客户端共享每三十秒十毫秒的扫描 deadline，至多扫描 256KiB、至多 4096 个区域；轮换起点避免某个客户端一直优先。每次 Windows API 自身不可抢占，实际耗时与 deadline overrun 都记入日志，不声称操作系统硬实时保证。模块不匹配、未加载、对象不稳定、读不到或预算用完均明确 unavailable/deferred，不能猜计数。原生计数只代表瞬时待发送记录，不代表收包堆积、丢包、RTT 或对端应用交付。

输出 `session.json`、`trace-0.jsonl` 至 `trace-3.jsonl`、结束时的 `summary.json`。每段最多 6MiB，完整 JSON 行轮转，旧段会被替换；metadata 各最多 512KiB 加一个换行，内部 UI 源文件合计最多 4MiB，留有余量使当前 session 在 32MiB 内。统计累计写入/淘汰量，不能拿保留的尾段当作完整四小时历史。工具只移除本次独占会话中自己的确切编号 trace，不清理别的目录、既有会话或系统缓存。

每个样本保留 PrivateBytes、working set、handle/thread、累计 CPU（100% 表示一个核心）、page fault、GDI/USER、累计 IO，以及本次观察耗时。失败字段是 JSON null，不补零、不跨 PID birth 计算 delta。IO 含文件/设备/网络，不能称网卡流量；page fault 含软缺页，不能称磁盘换页或 GC。顶层窗口只按 PID 归属检查 `IsHungAppWindow`、visible/minimized/foreground，不读取标题、不调用阻塞 SendMessage。系统窗口“无响应”也不是所有游戏卡顿的充分必要条件。

标记：向 `会话目录/mark.flag` 写入单个固定标签 `lag`、`disconnect` 或 `recovered`（可带换行，最多 64 字节）。只在文件修改后记录一次，不接受自由文本。停止：创建 `会话目录/stop.flag`，或 Ctrl-C；下一个采样周期内收尾。可用 `--mark-file`、`--stop-file` 指定现有控制路径，观察器不清除旧 flag。

启动验证失败时直接非零退出；停止旗读取出错时结束而非继续等待。Run 的所有返回路径都会关闭其进程查询句柄。启用内部 UI 时，到时、取消或出错收尾也会在自建会话目录独占创建 stop.flag，已有旗不覆盖；summary 的 ui_stop_signal 记录 created/already_exists/unavailable。摘要写失败会使 CLI 非零退出，不产生独立子进程或遗留监测服务。单个 Windows API 不可抢占，不能将周期预算说成所有系统调用故障下的硬实时退出保证。

可选内部样本：`--internal-dir "会话目录/ui" --session-token <32位小写hex>`。新 session 和 ui 目录由 Go 创建，启动器不要提前创建 session 本身。UI 通过继承的 `QQT_LONG_SESSION_DIR`、`QQT_LONG_SESSION_TOKEN` 启用，GC 枚举默认关闭。仅接收冻结的 40 列整数 TSV；数值 -1 按原样保留为 UI 缺测。header、token、PID、UI Unix 启动时间、文件 mtime 必须与已查询到的进程 birth 相容；缓存绑定真实 `(PID,creation)`，旧 PID/旧 token 不拼接。这是受控会话关联，并非 UI 能直接证明原生进程 birth。UI callback_count/间隔是被选中的 Python 回调观测，不是 GPU Present 或真实 FPS；缺失 UI 文件不能推导零 FPS。

摘要只对同一生命周期的有界保留样本给出中位窗口变化提示；时间不足、缺测、孤立尖峰和已回落变化不判持续增长。即使观察到增长，也不能证明内存泄漏或 GC 因果。工具不抓按键、聊天、账号、包体、转储，不注入、不写进程、不强制 GC，也不将独立合成测试当作真人长局验收。
