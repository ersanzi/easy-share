# 架构治理优化任务池（Optimization Task Pool）

> 遵循七大工程原则：Single Source of Truth · Canonical Implementation · Deep Modules · High Cohesion / Low Coupling · Locality of Change · Deletion over Accumulation · Enforceable Architecture。  
> 每项任务必须完成闭环：**基线测试 → 全量迁移 → 删除旧实现 → 复审验证 → 防回归约束 → 独立 commit**。

## 状态图例
- `[x]` 已完成并提交
- `[~]` 进行中
- `[ ]` 待执行
- `[?]` 待产品/运维确认（不阻塞其余任务）

---

## 第一梯队：P0 缺陷止血 + 可执行架构约束（Enforceable Architecture）

- [x] **T-01（SQL/配置 SSOT + CI 门禁）**
  - 新增唯一权威迁移清单 `deploy/ruoyi-db/migrations.txt`（补齐漏掉的 `easyshare-recycle-snapshot.sql`），改造 `scripts/ship-control-plane.ps1` 读取该清单而非硬编码数组。
  - 修复 `deploy/ruoyi-db/easyshare-drive.yml` 遗漏 `/easyshare/profile/avatars/*` 的 `security.excludes` 缺陷。
  - 新增可执行防回归守卫 `scripts/diag/check-control-plane-config.mjs`（含 `--self-test`）：强制校验（a）所有 `deploy/ruoyi-db/easyshare-*.sql` 均在 `migrations.txt` 中且文件存在；（b）所有 Java `@SaIgnore` 路由均登记在 `easyshare-drive.yml` 的 `security.excludes` 中。
  - 接入 `.github/workflows/quality-gates.yml`。

- [x] **T-02（全仓架构边界静态守卫 + Go CI 门禁）**
  - 新增 `scripts/diag/check-arch-boundaries.mjs`（含 `--self-test`），用机器可执行的防回归规则守住已收敛的架构不变量（随每批重构逐步收紧棘轮）：
    1. Java：`Service` 不可依赖 `*Controller`；`Controller` 不可直接 import `*.mapper.*`（按批收紧白名单直至清零）；`Controller` 不可抛裸 `IllegalArgumentException`。
    2. Frontend：UI 组件不可直接 import `wailsjs/runtime/runtime`（迁完 T-04 后收紧至 0）；禁止在组件内重复定义 `formatBytes`/`formatSize`/`formatDate`（迁完 T-03 后收紧至 0）。
    3. Go：禁止在 `internal/` 新增重复的 RuoYi `pcClientID` 常量或独立 `ruoyiResp`/`ruoyiEnvelope` 结构体（迁完 T-06 后收紧至 0）。
    4. PowerShell：禁止含中文的 `.ps1` 脚本缺失 UTF-8 BOM。
  - 在 `.github/workflows/quality-gates.yml` 增加架构边界守卫与 Go `go vet -unsafeptr=false` 检查。

---

## 第二梯队：Frontend 规范归一与解耦（UI / 状态 / 工具）

- [x] **T-03（前端通用格式化、错误提取与文件分类 SSOT）**
  - 建立权威模块 `frontend/src/utils/format.ts`（`formatBytes`、`formatQuotaBytes`、`formatOptionalBytes`、`formatSpeed`、`formatIsoMinute`、`formatShortDateTime`、`formatFullDateTime`、`formatClockDuration`、`errorMessage`）和 `frontend/src/utils/fileMeta.ts`（`fileKind`、`fileTypeLabel`）。
  - `frontend/src/utils/tasks.ts` 重导出权威 `formatBytes`，全量迁移 13 个调用方并删除全部重复实现。
  - 新增 6 个单元测试并在 `check-arch-boundaries.mjs` 将字节/日期/文件分类重复项棘轮清零。

- [x] **T-04（前端 Wails 事件适配层 + 统一知识会话 Composable）**
  - 新增 `frontend/src/services/runtime.ts` 收口 Wails `EventsOn` / `EventsOff` / `OnFileDrop` / 窗口控制与全部 14 种类型化事件名，消除 8 个组件/composable 对 `wailsjs/runtime/runtime` 的散落直接依赖。
  - 新增 `frontend/src/composables/useKnowledgeSession.ts` 作为知识服务登录态与宿主事件订阅的唯一真相源，迁移 `KnowledgePanel.vue` 与 `MeetingsPanel.vue` 删除双份状态机，新增单元测试并在 `check-arch-boundaries.mjs` 将 `frontendDirectWailsRuntime` 清零。

- [x] **T-05（前端超大组件高内聚拆解）**
  - 从最大组件 `MeetingsPanel.vue`（1,942 行 → 1,580 行，减少 362 行）抽离 3 个高内聚深模块（不制造浅层壳组件）：
    - `frontend/src/utils/meetingModel.ts`：纯领域逻辑（逐字稿分块、发言人统计与色相轮转、区块状态、播放进度定位、会议搜索过滤、Markdown 备忘录拼装，0 Vue/DOM 依赖）
    - `frontend/src/composables/useMeetingExport.ts`：Markdown/Word 导出与图文海报 PNG/PDF/剪贴板导出（统一 `downloadBlob`）
    - `frontend/src/composables/useMeetingTodosAndLexicon.ts`：个性化热词、声纹库与待办事项管理
  - 新增 `frontend/src/__tests__/meetingModel.test.ts`（4 用例），Vitest 21 文件 162/162 通过、`vue-tsc && vite build` 0 错。

---

## 第三梯队：Go 核心层降熵与模块深化（HTTP 基础设施 / 代理样板 / `app.go` 拆解）

- [x] **T-06（Go RuoYi 控制面 HTTP 协议层 Canonical Implementation）**
  - 新增权威内部包 `internal/ruoyi`（唯一 `PCClientID`、`Envelope`、`SetAuthHeaders`、`DecodeEnvelope`、`HasData`、`UnmarshalData` 及单元测试）。
  - 全量迁移 `internal/account/client.go`、`internal/drive/client.go`、`internal/plugin/market.go`、`internal/update/update.go`，彻底删除 4 套平行信封与重复 `pcClientID`/鉴权头代码。
  - 收口 `internal/desktop/client.go` 中 7 处重复请求头设置与 6 处错误响应解码至 `applyAuthHeaders` / `decodeCoreError`。
  - 在 `check-arch-boundaries.mjs` 将 `goDuplicateRuoyiEnvelope` 与 `goDuplicatePCClientID` 棘轮归零。

- [x] **T-07（Go 知识网关与 Core 代理层降熵）**
  - 在 `internal/knowledge/client.go` 抽取统一 `doAuthRequest` / `doAuthJSON` 消除 7 处重复鉴权/状态码/错误读取样板，并按领域拆出 `internal/knowledge/meetings.go`（-136 行重复代码）。
  - 在 `internal/api/knowledge.go` 抽取 `requireKnowledgeSession` / `clearDeadlines` / `proxyKnowledge` / `proxyKnowledgeWithSession`，按领域拆出 `internal/api/knowledge_meetings.go`（1,174 行缩为 521 + 355 行，净减 298 行样板），全部 HTTP 路由与 `docs/` 引用符号保持 100% 兼容。

- [x] **T-08（Go 根包 `app.go` 3,455 行高内聚按领域拆解）**
  - 通过 Go AST 精确切分，在不改变任何 Wails 导出方法签名与 `docs/` 符号引用的前提下，将 3,455 行 `app.go` 拆为 7 个高内聚领域文件：
    - `app.go`（611 行）：结构体定义、构造、生命周期、托盘、事件流、watchdog 与文档引用锚点
    - `app_transfers.go`（231 行）：局域网传输、本地浏览、系统打开、目录选择与设置
    - `app_account.go`（657 行）：账号会话、个人资料、头像、服务配置与知识 SSO 同步
    - `app_admin.go`（574 行）：用户、权限角色、空间配额、AI 配置、知识统计与文档成员授权
    - `app_cloud.go`（701 行）：云盘列举、预览、目录、删除、改名、移动、星标、回收站、分享与版本
    - `app_cloud_transfer.go`（578 行）：云盘上传与下载流式传输
    - `app_knowledge.go`（145 行）：知识问答与文档阅读/下载
  - `go vet ./...` 与全量 `go test -count=1 ./...` 全部通过，文档引用 157/0。

---

## 第四梯队：Java 控制面治理（`platform-drive/`）

- [x] **T-09（提取 `SysConfigService` + 消灭 `AiConfigController` 手工 JSON 与临时 `HttpClient`）**
  - 新增 `service/SysConfigService.java` 统一封装 `sys_config` 读写与 URL 校验（抛 `ServiceException` 而非裸 `IllegalArgumentException`）。
  - 迁移 `AiConfigController` 与 `ServiceConfigController` 经由 `SysConfigService`，消除两处直接 Mapper 依赖。
  - 用已引入的 Jackson `JsonMapper` 替换 `AiConfigController` 60 行手写正则 JSON；复用单例 `HttpClient`；顺带修复 `GET /ai-config` 回显 `apiKeySet`/`apiKeyMasked` 的空串覆盖 bug。
  - 修复 `KnowledgeAclService` 反向依赖 `KnowledgeAclController.BindBo` 的倒置问题。
  - 新增 `SysConfigAndAiConfigTest`（3 用例），棘轮债务降至 4。

- [x] **T-10（统一发布资产存储助手：消除 `AppReleaseService` 与 `PluginService` 70% 重复）**
  - 提取 `service/ReleaseArtifactSupport.java`（统一正则校验、时间格式化、对象前缀、O(1) `metadataAt` 发布校验、预签名下载）。
  - 迁移 `AppReleaseService` 与 `PluginService` 删除重复代码，同时修复 `PluginService.marketList()` 的 O(P×A) 全表扫描与 `AppReleaseService.latest()` 的 N+1 查询，新增 `ReleaseArtifactServicesTest`。

- [x] **T-11（Java 领域基础工具、头像/展示名下沉与死代码清理 + N+1 治理）**
  - 新增 `service/DriveIds.java`（雪花 ID 解析 + 部门 CSV 解析）消除 `FileRoleService -> DriveFileService` 静态循环依赖与 3 处重复 ID 解析。
  - 新增 `service/UserDisplayService.java`（批量 `selectByIds` 账号/部门展示名解析）和 `service/UserProfileService.java`（头像持久化与魔数嗅探下沉），彻底消除 `SpaceController`、`DriveController`、`UserProfileController` 全部直连 Mapper 与 `SpaceController.sharedMembers()` N+1 查询。
  - 删除未使用的 `SpaceService.sysUserDeptMapper` 字段和死方法 `DriveFileService.bumpVersion`。
  - 新增 `UserDisplayAndProfileServiceTest`（3 用例），Maven 329/329 通过，`javaControllerImportsMapper` 棘轮归零（全仓 15 条边界规则仅余 1 条 `.ps1` BOM 存量项）。

- [x] **T-12（Java 权限边界缺口闭合与超管实时门控一致性）**
  - 在 `FileRoleService` 补齐 4 档断言 `assertReadable`，并在 `DriveController` 闭合 `versions`（缺空间/文件读权）、`restoreVersion`（误走只读校验，改为空间写+文档 `edit` 档）、`share`（补空间读+文档 `edit` 档）、`stars`/`star`/`touch`/`recents`（补空间读权）全部授权缺口。
  - 闭合 `DriveRecycleService` 历史非批次 `restore`/`purge` 在共享空间绕过 `roles.assertManage` 的缺口。
  - 为 `ServiceConfigController`、`AiConfigController`、`AppReleaseController`、`PluginController` 全部 `@SaCheckRole("superadmin")` 端点统一补齐 `subjects.requireActiveSuperAdmin()`。
  - 新增 `DriveAuthorizationParityTest`（6 用例），Maven 33 类 335/335 通过。

- [x] **T-13（拆解 `DriveController` 1,132 行巨型控制器）**
  - 保持全部 `/easyshare/drive/*` HTTP 路由、JSON 契约与 `DriveController · changes` 文档引用不变，将 `DriveController`（1,132 行 → 661 行，依赖项由 13 降至 10）拆分为 4 个高内聚控制器 + 1 个包内空间辅助：
    - `DriveController.java`（661 行）：对象列举、增量同步、单传/下载签发、删除、移动、目录与可见性
    - `DriveUploadController.java`（104 行）：分片断点续传会话 4 接口
    - `DriveRecycleController.java`（88 行）：回收站列表/查询/还原/彻底删除 4 接口
    - `DriveCollabController.java`（194 行）：星标/最近/分享/历史版本 9 接口
    - `DriveSpaceSupport.java`（43 行）：公共空间归一、归属键与前缀解析
  - Maven 33 类 335/335 通过，架构/控制面/文档引用三守卫全绿。

---

## 第五梯队：Python 知识服务与 Engine 治理（`knowledge/` + `engine/`）

- [x] **T-14（Python 向量入库管线、控制面客户端与 OpenAI 工厂归一）**
  - 新增 `knowledge/app/kb/indexing.py`（`build_document_items` / `build_text_items`），迁移 `pipeline/service.py`、`kb/rebuild.py`、`api/routes.py`、`meetings/routes.py` 四处重复的切块→嵌入→Record 构造逻辑。
  - 新增 `knowledge/app/auth/ruoyi_http.py` 统一 RuoYi HTTP 客户端，迁移 `auth/sso.py` 与 `rag/access.py`。
  - 新增 `knowledge/app/openai_client.py` 与 `knowledge/app/db.py`（统一 WAL + `busy_timeout` + 事务关闭），迁移 5 处 OpenAI 构造与 3 个 SQLite Store，全量清除 11 处 Starlette `HTTP_422_UNPROCESSABLE_ENTITY` 弃用警告；新增 4 个回归测试并在 `check-arch-boundaries.mjs` 锁定 4 条 Python 零违规守卫。

- [x] **T-15（Python `meetings` 路由瘦身 + 全仓架构边界棘轮彻底清零）**
  - 在 `knowledge/app/meetings/routes.py` 推广统一 `_meeting_or_404(service, meeting_id, user, *, manage=True)`，消除 15 处重复 `store.get + KeyError→404 + 权限检查` 样板。
  - 修复全仓最后一条存量棘轮债务：`skills/minutes-from-transcript/scripts/install.ps1` 补齐 UTF-8 BOM，并将 `check-arch-boundaries.mjs` 中 `ps1MissingUtf8Bom` 棘轮归零（15 条跨栈边界规则全部达到 **0 存量债务 / 0 违规**）。
  - 验证 `scripts/check_skill_sync.py`（18 文件完全一致）、`engine/tests`（70/70）、`knowledge/` pytest（246/246，0 warnings）。

---

## 第六梯队：文档与 ADR 对账收官

- [x] **T-16（更新治理决策与 ADR 索引 + 全量四栈终验）**
  - 刷新 `docs/adr/README.md` 与 `docs/architecture-governance/{adr-log,task-pool,progress}.md`。
  - 完整执行四栈终验：Go 全包 `go vet` + `go test`、Frontend `vue-tsc` + `vite build` + Vitest 21/21（162 用例）、Python `knowledge/`（246/246，0 警告）+ `engine/tests`（70/70）+ `check_skill_sync.py`、Java Maven 33 类 335/335、全部 3 条架构/配置/文档守卫（0 债务 / 0 违规 / 0 失败）。

---

## 待确认项（不阻断执行）
- [?] **Q-01**：生产 `deploy/server-linux/compose.yaml` 中 `captcha.enable` / `api-decrypt.enabled` 与 ADR-0007 冲突，需运维/产品确认。
- [?] **Q-02**：生产 `RUSTFS_CAPACITY_PATH` 容器挂载与 RustFS 镜像 digest 锁定，需运维确认。
- [?] **Q-03**：GitHub Actions 是否需要接入 `platform-drive` Java 单测（需决定 RuoYi 父 POM 获取策略）。
