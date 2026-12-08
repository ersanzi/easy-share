# 公司协同空间与后台导航整改

## 用户问题

员工与管理员使用现有客户端时，管理后台切换菜单后会延迟刷新并跳页；网盘主要呈现个人空间与一个共享空间，部门与跨部门项目团队无法直接找到自己的文档维护工作区。用户要求先提交推送现有代码，再参考 Filee 和 Cloudreve，从公司协同使用者的角度查漏补缺并实现。

## 目标与验收

1. 同账号资料/权限刷新不擅自改动管理菜单；换号、失效与撤权仍即时阻断旧数据与旧操作。
2. 网盘清晰呈现公司资料、所属部门和已加入的团队，默认进入协同空间；个人文件保留为个人草稿入口。
3. 部门文档由有效同部门成员共同维护；跨部门团队有独立成员授权与对象命名空间。
4. 新建空间、管理成员、文件上传/目录/预览/下载/改名/删除、历史与回收均使用统一的空间身份和实时服务端权限。
5. 员工界面不要求输入端口、存储地址、对象前缀或技术参数。
6. 保存后刷新可读回；跨部门越权、撤权、只读写入、过期异步请求均有回归证据。
7. 在真实 Vue 界面核验常用与窄窗口、键盘、加载、空、失败和成功状态；隔离活栈验证真实授权与文件正文。

## 设计决策

- 用户与任务：公司员工在 Windows 桌面寻找并维护部门/项目资料，主视口 1280×800，兼顾 900×800。
- 主角与主动作：当前协同空间的文件列表；上传资料为主动作，成员管理与文件详情按权限就近展开。
- 基线与偏离：沿用网盘的侧栏、目录面包屑、搜索、排序和文件列表；以公司/部门/团队组织空间，个人草稿排在协同入口之后。
- 方向：首屏就是能开始工作的文件工作区，空间归属和协作者始终清楚。
- 字体与色彩：沿用项目 SF/PingFang/微软雅黑字族、WPS KD 中性层次、品牌蓝、语义文件图标和现有 token；不引入装饰横幅或另一套组件库。
- 动效与状态：保留项目可打断过渡与减少动态效果支持；切空间立即清理旧选择，异步结果按空间/账号世代回填，上传反馈关联实际任务。

## 兼容与迁移

旧 personal/shared 别名与现有个人/公司对象前缀保持兼容；新的部门/团队空间使用稳定空间 ID。任何 DDL、API、Wails 导出变化同步迁移、Go 客户端、服务封装、类型与自动生成绑定。部署与本地验证分别记录，不以替身环境声称公司上线。

## 测试计划

- 后台导航精确回归：菜单选择、同身份刷新、延迟导航、换号与撤权。
- Java 授权与迁移：多空间解析、部门变化、团队成员、路径/版本/回收、上传撤权。
- Go 空间与客户端任务：空间选择不降级到个人、正文与任务身份一致。
- Vue 工作区：切换、搜索/排序、成员管理、保存/刷新读回、失败重试和旧请求丢弃。
- 真实隔离控制面/数据库/RustFS 与界面操作证据；全量相关测试、类型/构建、设计 token 与文档闸门。

## 发布与回滚

基线 `09c5826` 已推送双仓 dev。此次改动先完成本地实现、可运行构建与验收；新 SQL 必须在更新控制面前执行。公司服务与已安装客户端不会被未经核验的开发构建覆盖。回滚不得移除新空间正文或历史数据。

## 完成记录

2026-12-08 代码、本地构建与隔离验收完成。现有投递/RustFS 基线 `09c5826` 已先推送 Gitee 与 GitHub；本轮改造以公司协同为主要入口，开发约定、README、架构、使用说明与排障记录同步更新。

### 实现与根因

- 管理菜单原来在同账号资料/恢复事件中重新初始化，慢「设置空间」查询又在响应时导航。现在按账号/授权变化区分刷新，菜单集中保存，撤权收起受限内容，恢复回到原菜单。组件回归先失败再修复，浏览器同时覆盖草稿保留与根页面撤权恢复。实现：`frontend/src/components/AdminPanel.vue` · `refreshIdentity`、`frontend/src/components/AdminPanel.vue` · `openUserSpaces`。
- 部门/项目具备真实空间、成员与对象分区；同部门自动维护，跨部门项目明确邀请，成员部门可在后台调整。上传/目录/预览/下载/移动/历史/回收/知识来源/内部发送使用同一稳定空间身份。实现：`platform-drive/src/main/java/org/dromara/easyshare/drive/DriveScope.java` · `DriveScope`、`platform-drive/src/main/java/org/dromara/easyshare/drive/service/SpaceService.java` · `collaborationPermission`。
- 活栈暴露版本作者雪花 ID 解码、回收批次 owner 约束和客户端回收能力只接受旧别名三处遗漏；均已修复并补回归。回收权限另拆管理投影，恢复/清理按当前权限裁决，已删除正文继续拒绝下载。证据：`internal/drive/version_test.go` · `TestVersionsPreserveSnowflakeAuthorAcrossTheBridge`、`internal/drive/recycle_operations_test.go` · `TestRestoreCollaborationOperationPreservesSpaceSelector`、`platform-drive/src/main/java/org/dromara/easyshare/drive/service/FileRoleService.java` · `assertRecycleManage`。
- 真浏览器发现首次点击展开详情会改变列表宽度，第二次点击落到别行，导致双击预览失败。详情改为侧面覆盖，保持列表位置；成员部门控件按容器宽度重新布局，窄窗口操作不再挤成竖排按钮。

### 验收结果

| 层级 | 实际结果 |
| --- | --- |
| Go | 全仓通过，30 个有测试包；新增账号、版本、回收客户端回归通过 |
| 前端 | 247 项全量通过；最后变更涉及的管理/集中状态/token 74 项再验证通过；vue-tsc 与生产构建通过 |
| Java | clean test 535 项，0 failures/errors/skips；随后 Maven 打包，核对包内 FileRoleService 字节码与本次编译一致 |
| Python | 347 passed，1 skipped，1 deselected；新协同前缀纳入受管来源，可信冻结、读取与撤权回归通过 |
| 部署 | 103 项契约测试通过；真实 PostgreSQL 迁移重放两次保留空间/文件/历史/回收记录，非法 owner 分区与负版本继续拒绝 |
| 真实活栈 | 新建独立 RuoYi/PostgreSQL/Redis/RustFS；同名正文隔离、部门调离/未分配、项目 read/write/manage、配额越权、版本恢复、稳定移动、回收恢复、知识 SHA256、接收人来源 ACL、旧会话撤权、上传途中撤权与功能停用均通过；真实 Python API 对接控制面/存储的入库、原件、检索与项目暂停后的阅读/产物/检索/清单撤权通过 |
| 界面 | 真实 Vue + 独立 Wails 替身，7 组主要流程、11 张状态截图；1280×800/900×800，保存刷新读回、失败保留草稿、键盘菜单、双击预览和迟到请求；Oil 截图检查无页面错误、溢出、坏图与可读性提示 |

活栈回归入口：`internal/drive/collaboration_live_test.go` · `TestLiveCompanyCollaboration`。编排与真实 DDL 检查：`scripts/diag/company_collaboration_live.py` · `verify_migration`。界面脚本为 `scripts/diag/check-company-collaboration-ui.mjs`；运行原文与截图留在 `build/diag/company-collaboration-*`，凭据只存在任务私有临时目录，不进入仓库。

跨服务收尾检查发现 Python 仅把 personal/shared 视为受管来源，新 `spaces/{spaceId}/` 会被拒绝可信入库，历史入口还可能按普通来源处理。先复现 5 个失败回归，再统一空间前缀判据，补齐可信来源与匿名入口限制。实际端到端证据入口：`scripts/diag/company_knowledge_proof.py` · `main`。主改造 `9d4c90a` 已推送双仓；此补齐同步知识服务升级要求。

开发构建位于 `build/bin/company-collaboration/easyshare.exe` 与同目录 `easyshare-core.exe`，桌面产品版本仍为 0.5.6；原安装应用未被替换。本轮没有生成/安装新的 NSIS 包、发布 tag 或修改在线更新源。

### 参考与实际边界

以下截图运行真实 Vue 源码，使用独立 Wails 替身与样例数据，供审阅界面；真实服务授权和正文证据见上面的活栈验收。

![公司协同文件工作区](../design/company-collaboration/workspace.png)

[项目成员与权限](../design/company-collaboration/members.png) · [员工部门管理](../design/company-collaboration/admin-members.png)

参考 [Filee](https://github.com/KnifeLemon/Filee) 的指针附近快速操作与取消反馈（提交 `d3ec27b67077d934a495d42cec3592ebdfb0843f`，既有投递基线已实现），参考 [Cloudreve](https://github.com/cloudreve/cloudreve) 的文件工作区、列表与操作层次（提交 `f64017ed1479c536216834a569960d1e879abbd5`）。沿用本项目的 WPS KD token 和 Vue/Go/Java 实现；参考取证见[记录](2026-12-07-member-delivery-references.md)。

公司服务器与已安装客户端未部署更新，须先应用新增 SQL，再更新全部控制面、Core 和桌面端。部门/项目目前为应用内工作区，独立 CFAPI/资源管理器根与公开外链尚未提供。已下载内容和旧短期签名不能追溯撤回；目录自动知识入库、Office 同时编辑和生产规模压测也未在本轮宣称完成。

界面已由主代理检查截图和实际流程，未独立评审：宿主子代理派发因继承模型 `gpt-6-astra-cc-format` 不可用被拒绝，按 Oil 技能的能力回退由主代理完成验收。
