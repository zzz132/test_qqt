后续六账号私测候选（单列，不替换ED9基线）
来源：已保留候选源码指纹、构建/部署回执；本次仅读取源码，未重新编译或远程核对运行态。
配对程序记录 SHA256：7dd6be38e709fb4c756a75ea6010f097403374562fa9da0eec94ad2163ce2da3。
基础：server-ED9（5554d663）；overlay内仅19项修改/新增Go源文件与合成测试。
comparison/ED9-to-private6-7dd6-source.diff与该覆盖层对应。
只在独立源码副本理解和审查此差异，不把它直接当公开服修复。
构建记录：Go1.26.9/windows-amd64/CGO1；tags追加qqt_private_test，另含onnxruntime、qqt_release_no_halloween、qqt_release_activity14。
普通构建和私测构建准入不同。私测外部准入名单不随包；未提供名单时应按原实现fail closed，勿造正式账号或放松原鉴权。
观测格式v3，A—F匿名发送者/目标矩阵，1秒采样、120秒、每监听4MiB；写成功不等于玩家收到或引擎应用。
已有其他窗口回执记载该候选曾实际部署并等待真人采集，本次不以该历史回执断言当前进程或修复验收。
