# EasyShare 第五轮：部门/项目原生工作区与同步

## 用户问题

前四轮已补齐文件批量操作、内网优先、下载恢复与目录分页。公司资料、部门文档和项目团队仍主要依赖应用内入口，Windows 个人原生同步根不能代表这些协同空间。用户在提交推送第三、第四轮后，选择本轮推进部门/项目原生工作区与同步。

## 目标

1. 每个可访问的协同空间拥有绑定服务器、账号和稳定空间身份的独立 Windows 原生根，名称与应用内空间一致。
2. 原生列表、按需读取、条件写回和文件维护始终使用原空间；只读权限不产生云端写操作，文件权限变化由控制面重新裁决。
3. 撤权、停用、退出或切换账号取消旧请求、撤去入口，保留已水合内容与未提交本地修改并给出明确状态。
4. 应用可打开当前空间的原生目录，查询连接状态及对已确认缓存执行保留/释放；复用现有版本冲突和持久化写回保护。

## 非目标

本轮不安装客户端、修改本机现用空间、部署公司服务器或发布正式版本。macOS FileProvider、客户端备份计划和服务器恢复演练另行推进；不承诺撤回已经下载的字节。

## 设计决策

1. 公司资料、部门和项目分别拥有稳定原生根。根、上传会话与写回状态按服务器、账号和空间隔离；同名空间不会共用身份，重命名只更新 Shell 展示。个人根保留原流程。证据：`internal/desktopapp/native_workspace_windows.go` · `nativeWorkspacePlans`、`internal/namespace/native_spaces_windows.go` · `NativeSpaceCLSID`。
2. 挂载前核对控制面账号身份、协同功能、空间状态和配额，以及持久目录能力；可写根另外要求上传提交核验和安全回收协议。权限账号 ID 同时兼容 JSON 数字与字符串，不丢失雪花 ID 精度。证据：`internal/desktopapp/native_workspace_windows.go` · `buildNativeWorkspace`、`internal/account/permission.go` · `UnmarshalJSON`。
3. 原生入口只投影允许下载的文件，纯预览文件仍在应用内使用。只读根的上传、目录创建、移动、删除与还原由统一执行适配器提前拒绝；文件 edit/manage 决定可写属性。只读目录属性不保证阻止所有本地新增，本地新增或修改保留且不上传。证据：`internal/desktopapp/native_workspace_client_windows.go` · `guard`、`internal/cfmount/cfmount_windows.go` · `entries`。
4. 同步复用现有条件上传、持久快照、原生回收协调器与保护树。改名把已观察的 fileId/版本交给 move-selected；没有原生确认记录的扫描删除不退回路径删除，停机时的本地删除可能在重连后重新投影。冲突保留原地字节与快照，不冒充已同步。证据：`internal/cfmount/writeback.go` · `propagateRenames`、`internal/desktopapp/native_workspace_client_windows.go` · `MoveTracked`。
5. 每个根拥有独立取消上下文与扫描互斥，最多同时构建两个根；每 30 秒重读账号/空间权限，接到账号刷新也主动重读。撤权、停用或换号后先取消 I/O，再等待扫描与关闭句柄，撤去入口但不注销 CFAPI 根或删除本机数据。旧空会话、旧账号和旧生命周期不能拆掉新根。证据：`internal/desktopapp/native_workspace_windows.go` · `stopNativeWorkspaces`、`internal/desktopapp/cfmount_app_windows.go` · `boundSessionToken`。
6. 新 Wails 方法按明确空间查询状态、打开原生根及操作已确认缓存。前端状态按账号/空间失效，事件合并 100ms，只在连接中且窗口可见时补查；跨空间副本提醒仍可打开本人原目录。当前空间已显示完整提示时，不重复展示全局提醒。证据：`internal/desktopapp/app_native_workspace.go` · `CloudNativeWorkspace`、`frontend/src/composables/useEasyShare.ts` · `useNativeWorkspace`。

我按 modern-web-guidance 的 performance 指南落实“DO debounce or throttle rapid event listeners”，将原生事件合并，并避免在隐藏窗口持续补查连接状态。

## 兼容与迁移

保留个人 CFAPI、已有任务与第四轮分页接口；正式版本仍为 0.5.9。新增桌面方法、Wails 绑定、前端 service 与类型已同步。没有第五轮专用 SQL；需先按第三、第四轮升级控制面，确认账号/文件权限、持久目录、上传发布与安全回收能力，缺能力显示未连接而不回退个人盘或 WebDAV。

根和状态目录继续在数据目录的 cloud-drive、cfapi-state 下按稳定身份分区。启动只清理带本产品身份标记、可复算且位于本数据目录的 Shell 条目；旧本机内容仍可按本人原空间恢复查看。原生同步继续做完整元数据核对，第四轮分页用于应用内列表，不宣称本轮解决原生十万文件投影成本。

## 验证计划

沿用用户加速方式，不新增仓库测试用例或运行全量本地测试套件；完成相关生产构建、类型、设计 token 与文档引用检查，通过隔离探针检查空间身份、权限、请求失效、条件写回和本地内容保留。第三、第四轮推送触发的远端 CI 保持开启并处理真实失败。

## 发布与回滚

源码与本地构建交付；客户端与 Core 同时更新。回滚只撤去协同 Shell 入口并断开回调，保留持久注册、已水合内容、普通本地文件及写回状态，不调用破坏性 UnregisterSyncRoot。旧客户端不再同步协同根，恢复文件可从原目录取回。

## 完成记录

源码与本地核验完成。Windows 桌面/Core、Linux amd64 Core、Wails 模型和前端类型/生产构建通过；设计 token、474 条文档引用与空白检查通过。三个构建产物的大小与 SHA256 已记录，Windows 桌面 PE 的字符串版本为 0.5.9、固定数值版本为 0.5.9.0；正式版本仍为 0.5.9。第五轮源码已同步双仓 dev 并通过 CI，未安装、部署或发布。

本机证据在忽略目录 `build/diag/fifth-round/`。Go 临时入口已移除，保留探针存档、报告、前端/桌面构建日志与独立预览产物。

| 核验 | 实测结果 |
| --- | --- |
| Go 隔离探针 | 63 项断言通过；同名空间、服务器/账号/空间身份、只读与维护策略、非法/重复空间、JSON 数字/雪花字符串身份均通过 |
| 权限与稳定动作 | 只读上传/目录/移动/删除/还原产生控制面写请求 0 次；实际 HTTP 客户端保留空目录及可下载文件角色，改名携带原空间/fileId/版本，失败不回退路径接口 |
| 生命周期与缓存 | 协同功能关闭取消旧根，普通本地字节保留；切账号与迟到结果不能复用旧根，旧空会话/生命周期不取消新登录，重启离线只恢复本人保留目录；菜单收尾不持回调扫描锁 |
| 实际写回引擎 | 两个空间的同名文件分别上传成功；NTFS 改名选择稳定身份/版本方法 1 次、路径移动 0 次；另一设备改动触发条件冲突，远端字节、本地内容和持久快照全部保留 |
| 真实浏览器 | 部门与项目打开请求、缓存目标使用各自空间；只读/连接/撤权保留、迟到状态和跨空间提醒恢复通过；万文件目录每页 100 项，相邻页重叠 0，无水平溢出 |
| 产物与版本 | Windows 桌面 18,449,408 字节、Windows Core 13,618,176 字节、Linux Core 13,292,922 字节；大小、SHA256 与桌面 PE 版本核验存于 `build/diag/fifth-round/artifacts-report.json`，没有重建 NSIS 或控制面安装包 |

`go vet ./internal/account ./internal/cfmount ./internal/desktopapp ./internal/namespace` 未通过：诊断仅来自本轮未改动的 Windows 成员投递实现及既有测试（`member_drop_windows.go`、`member_quicksend_windows.go`、`member_file_windows_test.go`、`member_quicksend_ole_fixture_test.go`）的 `unsafe.Pointer` 警告，其余选定包没有诊断。本轮没有改动无关代码或关闭 vet，不将该项记为通过。

上述浏览器使用独立 Wails 夹具，Go 使用本机临时文件、HTTP 替身和真实写回引擎；探针没有注册真实同步根或启动现用客户端。它们不代表公司活栈、已安装 Windows 客户端、真实 Explorer/Office 操作、断电或 macOS 运行验收。权限轮询存在 30 秒检测窗口；已经下载的字节不能远程撤回，未连接时只能打开已保留的本机内容。

第三、第四轮提交 `79cd5fa` 与初始异步回归夹具修正 `8332b2d` 已同步双仓 dev；后者的 [Quality Gates](https://github.com/ersanzi/easy-share/actions/runs/48496603682) 与 [Backend regression](https://github.com/ersanzi/easy-share/actions/runs/48496603742) 均通过。第五轮沿用加速方式，没有新增仓库测试用例或运行全量本地测试套件，既有前端夹具同步新状态接口，CI 保持开启。

2026-12-10 按用户要求提交推送：第五轮实现 `c227d547b11dd9f285f956e28371f09a25b6658d` 已推送 Gitee 与 GitHub 的 dev；实际查询两边远端分支均指向该提交。该提交的 [Quality Gates](https://github.com/ersanzi/easy-share/actions/runs/48528168999) 与 [Backend regression](https://github.com/ersanzi/easy-share/actions/runs/48528169086) 均为 success。本次只同步源码分支，正式版本仍为 0.5.9。
