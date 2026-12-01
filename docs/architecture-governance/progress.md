# 架构治理进度日志（Progress Log）

> 工作分支：`arch-governance`（隔离 worktree，基线提交 `645700c`）  
> 目标：系统性架构降熵、规范化归一、模块解耦、复杂度治理与可执行防回归约束。

## 基线验证数据（2026-12-01）

| 验证项 | 命令 | 基线结果 |
| --- | --- | --- |
| 文档引用守卫 | `node scripts/diag/check-doc-refs.mjs --self-test` & `docs` | 10/10 自检通过；156 条引用，0 失败 |
| 静态 UI 动效守卫 | `node --test scripts/diag/static-ui-motion.test.mjs` | 18/18 通过 |
| 发布链路回归 | `check-release-version` + `check-release-pipeline` + `node --test` | 89/89 通过 |
| Engine/Skill 同步 | `python scripts/check_skill_sync.py` | 18 文件一致 |
| 前端单测 + Token 守卫 | `npm --prefix frontend test` | 18 文件，150/150 通过 |
| 前端类型检查 + 构建 | `npm --prefix frontend run build` | `vue-tsc` 0 错误，构建成功 |
| Go 全仓单测 | `go test -p 1 ./...` | 全包通过（exit 0） |
| Python 知识服务单测 | `pytest -m "not integration"`（`knowledge/`） | 242 passed, 1 skipped |
| Python Engine 单测 | `PYTHONPATH=engine pytest engine/tests` | 70 passed |
| Java 控制面单测 | `mvn -B -ntp -f platform-drive/pom.xml clean test ...` | 29 类，321 tests，0 failures |

## 轮次与提交台账

| 轮次 | 任务 | 改动摘要 | 验证结果 | Commit |
| --- | --- | --- | --- | --- |
| Round 1–2 | 基线测绘与治理建账 | 建立隔离 worktree、跑通四栈基线测试、完成四栈架构审计并落地治理文档 | 四栈全绿（见上表） | `2a7360b` |
| Round 2 | T-01 + T-02（SQL/配置 SSOT + 架构守卫 + Go CI） | 新增 `deploy/ruoyi-db/migrations.txt` 补齐 `easyshare-recycle-snapshot.sql`；修复 `easyshare-drive.yml` 遗漏 `/easyshare/profile/avatars/*`；新增控制面配置守卫、跨栈架构边界棘轮守卫（8 条规则）与 `quality-gates.yml` Go 静态检查 | 控制面守卫 6/6 自检+21 SQL/6 路由通过；架构守卫 3/3 自检+8 规则通过；PS1 BOM/语法 0 错；`go vet` 0 错；文档引用 157/0 | `d6c9614` |
| Round 2 | T-03（前端格式化/错误/文件元信息 SSOT） | 新增 `frontend/src/utils/format.ts` 与 `fileMeta.ts`，全量迁移 13 个前端文件并删除 7 套字节格式化、7 套日期格式化、4 套错误提取与双份文件分类正则；棘轮债务 27→21（3 条前端重复规则归零） | vitest 19 文件 156/156 通过；`vue-tsc` + `vite build` 通过；架构守卫 10 规则 0 违规；文档引用 157/0 | `823c2b0` |
| Round 2 | T-04（前端 Wails 运行时接缝 + 统一知识会话） | 新增 `frontend/src/services/runtime.ts`（14 类强类型宿主事件 + 窗口/拖放适配）与 `useKnowledgeSession.ts`，全量迁移 8 处 `wailsjs/runtime` 直连并消除知识/听记双份登录态状态机；棘轮债务 21→13（前端 5 条边界规则全部归零） | vitest 20 文件 158/158 通过；`vue-tsc` + `vite build` 通过；架构守卫 10 规则 0 违规；文档引用 157/0 | `be152ad` |
| Round 2 | T-06（Go RuoYi 协议层与 Desktop 客户端收口） | 新增 `internal/ruoyi` 协议包，全量迁移 `account`/`drive`/`plugin`/`update` 删去 4 套平行信封与重复 `pcClientID`；收口 `internal/desktop/client.go` 7 处鉴权头与 6 处错误解码；棘轮债务 13→9（Go 2 条重复协议规则归零） | Go 7 包+根包全绿；`go vet` 0 错；架构守卫 11 规则 0 违规；文档引用 157/0 | `7faddcb` |
| Round 2 | T-09（Java `SysConfigService` + `AiConfigController` + `KnowledgeAclService` 解耦） | 新增 `SysConfigService` 统一 `sys_config` CRUD 与 HTTP URL 校验；替换 `AiConfigController` 60 行正则 JSON 为 Jackson `JsonMapper` 并复用单例 `HttpClient`、修复 `GET /ai-config` 脱敏回显 bug；消除 `KnowledgeAclService -> KnowledgeAclController` 反向依赖；棘轮债务 9→4 | Maven 30 类 324/324 通过；架构守卫 11 规则 0 违规；控制面守卫 0 错；文档引用 157/0 | `5c35d35` |
| Round 2 | T-10（Java 发布/插件服务公共机制合并 + O(1) 核验 + 批量查询） | 提取 `ReleaseArtifactSupport` 统一两套发布校验、O(1) `metadataAt` 发布核验与预签名下载；修复 `AppReleaseService.latest` N+1 查询与 `PluginService.marketList` O(P×A) 扫描 | Maven 31 类 326/326 通过；架构守卫 11 规则 0 违规；文档引用 157/0 | `3f54102` |
| Round 2 | T-14（Python 向量入库/RuoYi HTTP/OpenAI/SQLite 归一 + 清零 422 警告） | 新增 `app/kb/indexing.py`、`app/auth/ruoyi_http.py`、`app/openai_client.py`、`app/db.py`，全量迁移 13 个 Python 模块；修复 `auth/store` 与 `query_log` 缺 WAL 及短连接关闭；清除全部 11 处 Starlette 422 弃用；架构守卫扩至 15 条规则 | pytest 246 passed, 1 skipped, 0 warnings；架构守卫 15 规则 0 违规；文档引用 157/0 | `c2e3237` |
| Round 2 | T-11（Java 展示名/头像服务下沉 + `DriveIds` 解耦 + 死代码与 N+1 清理） | 新增 `UserDisplayService`、`UserProfileService`、`DriveIds`；消除最后 3 个控制器直连 Mapper 与 `SpaceController.sharedMembers()` N+1；打破 `FileRoleService -> DriveFileService` 静态循环依赖；删除 `DriveFileService.bumpVersion` 与 `SpaceService.sysUserDeptMapper`；全仓棘轮债务降至 1 | Maven 32 类 329/329 通过；架构守卫 15 规则（14 条归零）0 违规；控制面守卫 0 错；文档引用 157/0 | `206ab92` |
| Round 2 | T-07（Go 知识网关 HTTP 鉴权与代理样板收口 + 领域拆分） | `internal/knowledge` 抽离 `doAuthRequest`/`doAuthJSON` 并拆出 `meetings.go`（-136 行）；`internal/api` 抽离 `proxyKnowledge`/`requireKnowledgeSession`/`clearDeadlines` 并拆出 `knowledge_meetings.go`（-298 行） | `go vet` + `go test -count=1 ./internal/knowledge/... ./internal/api/...` 全过；文档引用 157/0 | `915f866` |
| Round 2 | T-12（Java 控制面权限边界缺口闭合 + 超管实时状态门控） | `FileRoleService` 补齐 `assertReadable`；闭合 `DriveController` 历史版本/回滚/分享/星标/最近访问及 `DriveRecycleService` 历史回收站授权缺口；4 个超管控制器补齐 `requireActiveSuperAdmin()`；新增 6 项权限回归测试 | Maven 33 类 335/335 通过；架构守卫 15 规则 0 违规；控制面守卫 0 错；文档引用 157/0 | `5e4b13a` |
| Round 2 | T-08（Go 根包 `app.go` 3,455 行按领域拆解为 7 个高内聚文件） | 经 Go AST 无损拆分，`app.go` 从 3,455 行降至 611 行，拆出 `app_transfers.go`、`app_account.go`、`app_admin.go`、`app_cloud.go`、`app_cloud_transfer.go`、`app_knowledge.go`；Wails 导出方法签名与文档引用 100% 保持不变 | `go vet ./...` + 全仓 `go test -count=1 ./...` 全绿；文档引用 157/0 | `d3d2c05` |
| Round 2 | T-13（拆解 `DriveController` 1,132 行巨型控制器为 4 个高内聚控制器） | `DriveController` 降至 661 行并减少 3 项构造依赖；拆出 `DriveUploadController`、`DriveRecycleController`、`DriveCollabController` 与包内 `DriveSpaceSupport`；保持全部 `/easyshare/drive/*` 路由、JSON 契约与 `changes` 文档引用不变 | Maven 33 类 335/335 通过；架构守卫 15 规则 0 违规；控制面守卫 0 错；文档引用 157/0 | `7d3bdab` |
| Round 2 | T-15（Python 会议路由样板收口 + 全仓棘轮彻底清零） | `knowledge/app/meetings/routes.py` 推广统一 `_meeting_or_404` 消除 15 处重复样板；修复 `skills/minutes-from-transcript/scripts/install.ps1` UTF-8 BOM 并归零最后 1 项存量棘轮（15/15 规则全部 0 债务） | `knowledge` 246/246（0 警告）；`engine` 70/70；`check_skill_sync` 18 文件一致；架构守卫 15 规则 **0 存量 / 0 违规** | `348ca12` |
| Round 2 | T-05（前端超大组件 `MeetingsPanel.vue` 高内聚深模块抽离） | 抽离 `utils/meetingModel.ts`（纯领域模型 + 4 项单测）、`composables/useMeetingExport.ts`（导出与海报）、`composables/useMeetingTodosAndLexicon.ts`（热词/声纹/待办），`MeetingsPanel.vue` 缩减 362 行 | `vue-tsc && vite build` 通过；Vitest 21 文件 162/162 通过（含设计 token 10 项）；架构守卫 0 债务/0 违规 | `995f3e6` |
| Round 2 | T-16（ADR 与治理文档对账 + 全量四栈终验收敛） | 同步更新 `docs/adr/README.md` 与 `docs/architecture-governance/{adr-log,task-pool,progress}.md`（补齐 AGDR-004~006）；16/16 治理任务全部收敛，仅 3 项需产品/运维决策项记录待确认 | Go 全包 `go vet`+`go test` 全绿；Frontend `vue-tsc`+`vite build`+Vitest 21/21（162 用例）；Python `knowledge` 246/246（0 警告）+ `engine` 70/70 + `check_skill_sync` 18/18；Java Maven 33/33（335 用例）；架构守卫 15 规则 **0 存量 / 0 违规**；控制面守卫 0 错；文档引用 157/0 | 本轮提交 |
