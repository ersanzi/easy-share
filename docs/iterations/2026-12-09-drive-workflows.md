# EasyShare 网盘竞品对标与可靠文件工作流

## 用户问题

对比钉钉云盘、WPS 云盘、百度网盘、夸克网盘和飞牛 NAS，找出 EasyShare 的实际不足并直接升级。用户明确要求本轮跳过测试套件，加速开发。

## 目标

1. 用官方资料和当前代码建立差距矩阵，区分已有能力、使用限制与缺失能力。
2. 多选上传进入已有持久任务模型，准备阶段失败可见，不吞掉已登记的文件。
3. 文件夹和多文件下载保留目录结构，逐文件绑定空间、版本和本地目标；支持空目录与同名隔离。
4. 批量移动、删除展示逐项结果，保留失败原因并只重试失败项；切换账号或空间停止后续操作。
5. 任务变更采用刷盘后的增量日志和定期检查点，避免每秒进度更新重写全量历史。

## 非目标

本轮不替代 NAS 的磁盘阵列、硬件快照与灾备，不实现手机/TV 客户端、Office 多人实时编辑和协同空间原生同步根。企业文件维护是优先工作流，娱乐与硬件能力作为后续路线输入。

## 设计决策

- 所有字节任务复用 Core 的持久意图、账号派生、指纹与领取协议，预签名地址和令牌不进入前端。
- 目录下载以普通目录和逐文件任务交付，不先制作无法逐文件重试的整包 ZIP。
- 批量操作返回真实逐项结果，不通过乐观删除掩盖服务器失败。
- 历史检查点保留旧 JSON 结构，增量记录单独保存；只有持久化成功才发布内存状态。

## 兼容与迁移

现有单文件 API 与个人空间别名保持可调用；新增 Wails 方法同步生成绑定、类型与 service。旧历史作为首次检查点读取，不推断缺失的账号或恢复信息。端口和控制面 schema 保持现状。

## 验证计划

按用户本轮指示，不写新测试、不运行 Go/vitest/pytest/Java 测试套件。运行受影响 Go 构建、前端类型与生产构建、Wails 绑定生成和文档引用检查；逐条代码审查恢复顺序、文件路径边界、账号空间切换与失败传播。未验证的实际崩溃恢复、双机与真机流程在完成记录中明确保留。

## 发布与回滚

本轮交付工作区源码与本地构建，不提交、推送或升级公司服务器。正式版本仍为 0.5.9。新移动接口需先升级 RuoYi 控制面，再一起替换桌面与 Core；没有数据库 schema 迁移。

任务历史备份须停止 Core 后同时保存 `history.json` 与 `history.json.journal`。回滚旧程序前，先用新版恢复成功并正常退出全部服务，确认日志为空，再同时回滚两个程序；坏检查点或完整坏日志保留原件，不能直接删掉日志掩盖恢复错误。详细步骤见 [development.md](../development.md) 与 [troubleshooting.md](../troubleshooting.md)。

## 完成记录

2026-12-09：竞品对标、源码改造和本地构建完成，按本轮用户要求跳过测试套件。用户随后明确要求提交推送，已提交 `3a713f40c81d3b0ab0ca73190264b57f73947dce` 并推送 Gitee/GitHub `dev`，两个远端哈希一致；尚未发布或部署。

推送后的 Quality Gates 通过，[自动后端回归](https://github.com/ersanzi/easy-share/actions/runs/48202784688) 发现三处旧断言仍假定每次更新重写全量 JSON/恢复失败仍返回任务数组，以及共享移动在等待行锁前检查权限的真实竞态。修复把恢复断言改为由新 Store 重放检查点和日志、损坏历史明确返回错误；移动在取得当前文件及目标行锁后复核空间授权，同路径操作也执行权限检查。延续用户要求，不在本地运行测试套件，由推送后的 CI 验证修复。

修复提交 `916ff5e3435fddaa7e9205bd66ea9784743af8ef` 已双仓推送；[Quality Gates](https://github.com/ersanzi/easy-share/actions/runs/48207791885) 与[自动后端回归](https://github.com/ersanzi/easy-share/actions/runs/48207791988) 均通过。

### 已完成

1. **多选上传与完整目录上传**：原生文件框支持多选，有效文件共用远端快照、分块持久登记后执行；单项准备失败显示具体原因，保留已登记任务。同批同名分配冲突副本，目录上传保留空目录并拒绝子级符号链接。证据：`internal/desktopapp/app_cloud_transfer.go` · `CloudUploadInSpace`、`internal/desktopapp/app_task_resume_batch.go` · `uploadResumableSelection`。
2. **目录树和批量下载**：预留独立下载目录，保留层级与空目录；处理 Windows 保留名、大小写和 Unicode 等价冲突，每个文件绑定空间、版本和本地目标，复用持久任务执行器。证据：`internal/desktopapp/app_cloud_batch_download.go` · `CloudDownloadBatchInSpace`。
3. **真实暂停和取消**：控制请求先持久化，再由执行器确认停止并释放领取权；自动批次只领取排队项，已暂停任务由用户恢复。已经完整提交并核验的完成回执优先，取消不会回撤完成文件。证据：`internal/task/control.go` · `RequestControl`、`internal/task/resume.go` · `UpdateAttempt`。
4. **按选择快照维护文件**：单条、目录和批量删除绑定稳定文件 ID、已读版本、账号和原操作编号；回执不明查询原操作，已还原的旧删除不能再次执行。新移动接口事务内验证身份和版本，同一文件已在目标位置时确认幂等成功。批次显示逐项结果和失败原因、支持停止后续及重试未完成项，账号/空间/权限变化停止并清理当前会话结果。证据：`internal/desktopapp/app_cloud_selected_mutation.go` · `CloudSelectedMutation`、`platform-drive/src/main/java/org/dromara/easyshare/drive/service/DriveMoveService.java` · `moveSelected`、`frontend/src/composables/useEasyShare.ts` · `driveBatchOperation`。
5. **增量任务日志**：旧数组检查点兼容读取，变更追加连续序号与 SHA256 的事务记录，刷盘成功后才发布内存；每 512 条或 4 MiB 生成检查点。追加失败回滚尾部，回滚失败封锁后续写入；完整坏记录、坏检查点或未知 schema 保留并报错，列表及任务路径归属检查不降级。Windows 写穿替换、Unix 同步目录项后再清日志。证据：`internal/task/journal.go` · `appendJournalLocked`、`internal/task/persist.go` · `Checkpoint`。

### 已执行的构建与检查

| 命令或检查 | 结果 |
| --- | --- |
| `wails generate module` | 成功；绑定、DTO、service 同步，清理生成器尾随空白 |
| `go build -o build/bin/easyshare-core.exe ./cmd/core` | 成功，Core 已重编 |
| `npm.cmd --prefix frontend run build` | 类型检查与 Vite 生产构建成功；保留大 chunk 提示 |
| `wails build -s -skipbindings -m -nosyncgomod -nocolour` | Windows 桌面构建成功，使用已构建前端 |
| `mvn.cmd -B -ntp -f platform/pom.xml -pl ../platform-drive -am package '-Dmaven.test.skip=true' '-DskipTests=true'` | reactor package 成功；本模块 130 份主源码编译，跳过测试 |
| 直接调用设计 token 静态检查器 | 裸色值、中性色与对比度违规数组均为空；未使用测试运行器 |
| `node scripts/diag/check-doc-refs.mjs docs` | 最终文档引用检查通过 |
| `git -c core.safecrlf=false diff --check` | 最终空白检查通过 |

本地产物：`build/bin/easyshare.exe`、`build/bin/easyshare-core.exe`、`platform-drive/target/easyshare-drive-6.0.0.jar`。JAR 是网盘模块产物，尚未组装或部署完整 RuoYi admin 服务；本机已安装客户端未替换。

### 剩余限制

没有新增或运行 Go、vitest、pytest、Java 测试套件，也未执行活栈、双机、实机、跨平台、崩溃故障演练或性能基准。构建和静态检查证明编译与引用一致，不能作为这些场景已通过的证据。

下载暂停后的恢复仍从头下载；批量维护结果保存在当前会话，传输意图才进入持久任务模型。原生协同根、自动备份、大目录分页、Office 协作与多端入口继续按 [progress.md](../progress.md) 排期，具体差距和官方来源见 [竞品报告](../drive-competitors-2026-12.md)。
