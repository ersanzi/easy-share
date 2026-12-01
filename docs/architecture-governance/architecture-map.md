# EasyShare 架构治理地图（Architecture Map）

> 基准提交：`645700c`（分支 `arch-governance`，隔离 worktree）  
> 创建日期：2026-12-01  
> 定位：本文件记录全仓（Go 桌面端/Core + Vue 3 前端 + Python 知识服务/Engine + Java 控制面 + CI/部署脚本）的架构地图、依赖图、状态所有权地图、重复实现清单、技术方案清单与规范偏离清单，作为后续多轮渐进重构的唯一基线。

---

## 1. 系统全景与进程边界

```text
┌───────────────────────────┐   Wails Bridge   ┌───────────────────────────────┐
│  Vue 3 + TS Frontend      │ ◀──────────────▶ │  easyshare (Go root `main`)   │
│  frontend/src/*           │   EventsOn/Emit  │  app.go + tray/panel/cfmount  │
└───────────────────────────┘                  └──────┬──────────┬──────────┬──┘
                                                      │          │          │
                      127.0.0.1:19080 (HTTP+WS)       │          │          │ HTTPS/HTTP
                      Authorization + Account Token   ▼          │          │
                                      ┌───────────────────────┐  │          │
                                      │ easyshare-core (Go)   │  │          │
                                      │ cmd/core + internal/* │  │          │
                                      └───┬───────────────┬───┘  │          │
                                          │               │      │          │
                   LAN UDP 9527 / TCP 9528│      HTTP     │      │ HTTP     │ S3 Presigned
                   WebDAV :19080          ▼               ▼      ▼          ▼
                                   [LAN Peers]   ┌──────────────────┐  ┌──────────────────┐
                                                 │ Python Knowledge │  │ Java RuoYi       │
                                                 │ FastAPI :8000    │  │ platform-drive   │
                                                 │ + engine/        │  │ :8090 + PG/Redis │
                                                 └────────┬─────────┘  └────────┬─────────┘
                                                          └──────────┬──────────┘
                                                                     ▼
                                                          RustFS (S3 :9000)
```

---

## 2. 依赖图（四栈现状）

### 2.1 Go 包依赖图（无循环依赖，但根包 `main` 极度膨胀）

- 根包 `easyshare`（约 75 个源码/测试文件直接铺在仓库根目录，仅 `app.go` 达 3,455 行）依赖 **23 个 `internal/*` 包**。
- `easyshare/cmd/core` 依赖：`api`, `config`, `desktop`, `discovery`, `drive`, `knowledge`, `logging`, `task`, `transfer`。
- `easyshare/internal/api` 依赖：`account`, `config`, `discovery`, `knowledge`, `meetingsmcp`, `task`, `transfer`, `version`。
- `easyshare/internal/desktop` 依赖：`api`, `discovery`, `knowledge`, `task`（注意：`desktop` 依赖 `api` 仅用于复用响应/状态结构体）。
- `easyshare/internal/cfmount` 依赖：`cfapi`, `drive`, `httprange`。
- `easyshare/internal/spacedav` 依赖：`drive`, `httprange`。
- `easyshare/internal/plugin` 依赖：`update`。
- `easyshare/internal/meetingsmcp` 依赖：`knowledge`。
- `easyshare/internal/desktoppet` 依赖：`task`, `winui`。
- 其余 20 个包均为无内部依赖的叶包（`account`, `cfapi`, `clipboard`, `cloud`, `config`, `discovery`, `drive`, `driveerr`, `explorerview`, `fsutil`, `httprange`, `knowledge`, `logging`, `namespace`, `shellroot`, `shellstatus`, `shellundo`, `task`, `update`, `version`, `winui`）。

### 2.2 前端模块依赖图

- 正常链路：`components/*.vue` → `composables/*` → `services/core.ts` → `wailsjs/go/main/App`
- **边界泄漏**：`App.vue`、`CloudPanel.vue`、`KnowledgePanel.vue`、`MeetingsPanel.vue`、`RecyclePanel.vue`、`SettingsPanel.vue`、`useEasyShare.ts`、`usePlugins.ts` 共 **8 处**直接 import `wailsjs/runtime/runtime`（`EventsOn`/`EventsOff`/窗口控制），而非统一经由 `services/` 适配层封装。
- 大型单体组件：`MeetingsPanel.vue`（1,960 行）、`AdminPanel.vue`（1,414 行）、`CloudPanel.vue`（1,389 行）、`App.vue`（801 行）、`SettingsPanel.vue`（702 行）、`KnowledgePanel.vue`（593 行）。

### 2.3 Python 知识服务与 Engine 依赖图

- `knowledge/app/main.py` 组装全局 `ServiceContainer`（`knowledge/app/services.py`）并注册路由：`api/routes.py`、`auth/routes.py`、`admin/routes.py`、`debug/routes.py`、`lab/routes.py`、`meetings/routes.py`、`wps_addon/routes.py`。
- `knowledge/app/meetings/*` 薄壳转发至 `engine/minutecraft/*`；`skills/minutes-from-transcript/scripts` 是 `engine/minutecraft` 的同步副本（由 `scripts/check_skill_sync.py` 校验）。
- 边界问题：`api/routes.py`、`meetings/routes.py`、`kb/rebuild.py`、`pipeline/service.py` 四处各自实现切块→向量化→入库构建；`auth/sso.py` 与 `rag/access.py` 各自手写 `urllib.request` 调控制面。

### 2.4 Java 控制面依赖图（`platform-drive/`）

- 12 个 Controller 全部平铺在根包 `org.dromara.easyshare.drive`，与 `DriveStorage`、`DriveKeys`、`DriveProperties`、Filter/Interceptor 混放。
- **跨层越权依赖**：
  - Controller 直接注入 Mapper：`DriveController`（`SysUserDeptMapper`）、`SpaceController`（`SysUserDeptMapper`, `SysDeptRowMapper`）、`AiConfigController`（`SysConfigRowMapper`）、`ServiceConfigController`（`SysConfigRowMapper`）、`UserProfileController`（`EsUserProfileMapper`）。
  - Controller/Filter 直接调用 `DriveStorage`：`DriveController`、`DriveUploadCommitController`、`ShareDownloadFilter`。
  - Service 反向依赖 Controller 内部类型：`KnowledgeAclService` 依赖 `KnowledgeAclController.BindBo`。
  - Controller 持有 `@Transactional` 事务边界：`DriveController.presignPut`、`DriveUploadCommitController.commit`、`UserPermissionController.save`。
  - `FileRoleService` 静态调用 `DriveFileService.deptListContains`，而 `DriveFileService` 注入 `FileRoleService`（双向概念耦合）。

---

## 3. 状态所有权地图（State Ownership Map）

| 状态领域 | 权威所有者 | 持久化位置 | 读取/写入方 | 已知熵 / 风险 |
| --- | --- | --- | --- | --- |
| 设备配置与端口 | `internal/config` | `%LOCALAPPDATA%/EasyShare/config.json` | 桌面壳写入 + Core 热加载 | 原子写，无明显问题 |
| 传输任务与历史 | `internal/task`（Core 内存+终态 JSON） | `history.json` | Core API + WS 推桌面 + 前端 `useEasyShare` | 任务状态/文案在 Go 和前端各有一套映射 |
| 账号会话 | 桌面壳 `App` (`app.go`) | `account-session.json` | `app.go` 读写；token 透传给 Core/Drive/Knowledge | `app.go` 内部 `authMu` / `knowledgeSyncMu` / `mu` 多锁交织，职责与云盘/管理/窗口混在一个文件 |
| 知识服务会话 | Core `internal/knowledge` | `knowledge.json` | Core API `/api/knowledge/*` | 前端 `KnowledgePanel.vue` 与 `MeetingsPanel.vue` 各自独立维护 `status`/`statusLoading` + 事件订阅 |
| 插件注册表与 KV | 桌面壳 `internal/plugin` | `plugins.json` + `plugins-data/*.json` | `appplugin.go` + 前端 `usePlugins.ts` | 较清晰 |
| CFAPI 同步根与写回队列 | `internal/cfapi` + `internal/cfmount` | `cfapi-state/` + `pending.json` | 根包 14 个 `cfmount_*.go` 编排文件 | 根包编排代码高度分散 |
| 云盘文件元数据/目录/版本/回收站 | Java `platform-drive` (PostgreSQL) + RustFS | `es_file`, `es_file_version`, `es_recycle_batch`, `es_upload_session` | `DriveFileService`, `DriveRecycleService`, `DriveUploadService` | 缺少 `easyshare-recycle-snapshot.sql` 在发布清单里；单传与分片去重/版本快照逻辑不一致 |
| 权限角色/功能开关/文档成员 | Java `platform-drive` (PostgreSQL) | `es_user_permission`, `es_permission_role`, `es_user_role`, `es_file_member` | `FeaturePermissionService`, `PermissionRoleService`, `FileRoleService`, `PermissionWriteService` | `FileRoleService` 和 `PermissionRoleService` 绕过 `PermissionSubjectService` 自查用户/部门状态 |
| 系统服务配置与 AI 配置 | Java `sys_config` + Python `runtime_config.json` | PostgreSQL `sys_config` + 知识服务本地 JSON | `AiConfigController`, `ServiceConfigController`, `knowledge/app/ai_config.py` | 两个 Java Controller 各自直接查 `SysConfigRowMapper`；AI 配置手工正则拼接 JSON |
| 知识库索引与任务 | Python `knowledge` | SQLite (`jobs.db`, `auth.db`, `query_log.db`) + JSON/Milvus + RustFS | `jobs/store.py`, `auth/store.py`, `kb/query_log.py`, `kb/store.py`, `kb/milvus_store.py` | 3 份 SQLite 连接初始化各自为政；4 处重复向量入库构建 |

---

## 4. 重复实现清单（Duplicated Implementations Inventory）

### 4.1 Go 侧
1. **RuoYi 控制面 HTTP 封装与 `R<T>` 信封解码（4 处平行实现）**：
   - `internal/account/client.go`（`ruoyiResp` + `pcClientID` + `setAuth` + `getJSON`/`postJSON`/`deleteJSON`）
   - `internal/drive/client.go`（`ruoyiResp` + 重复常量 `pcClientID` + 重复 `Authorization`/`clientid` 头设置与信封解码）
   - `internal/plugin/market.go`（`ruoyiEnvelope` + `getJSON`）
   - `internal/update/update.go`（`ruoyiEnvelope` + `getJSON`）
2. **Core 客户端请求头设置（7 处重复）**：`internal/desktop/client.go` 中 7 处手工重复设置 `Authorization` + `X-EasyShare-Account-Token`（可收口到单一 `applyHeaders`）。
3. **知识服务 HTTP 请求鉴权与错误解码**：`internal/knowledge/client.go` 中 7 处重复构造带 Bearer Token 的请求和错误响应解析；`internal/api/knowledge.go`（1,174 行）中 30+ 个 handler 重复 `knowledgeSession` → 校验 → 转发 → `writeKnowledgeJSON`/`writeKnowledgeError` 模板。
4. **`app.go` 巨型文件（3,455 行）**：混合窗口生命周期、账号登录/会话、个人资料、管理员 CRUD、空间/配额、网盘上传/下载/列表/回收站/版本/分享、知识问答代理、文件系统对话框、托盘与事件流共 10+ 个职责域。

### 4.2 Frontend 侧
1. **字节格式化 `formatBytes` / `formatSize`（7 处平行实现）**：
   - 已有权威实现：`frontend/src/utils/tasks.ts` · `formatBytes`
   - 重复副本：`AdminPanel.vue`、`CloudPanel.vue`、`KnowledgeReader.vue`、`PluginMarket.vue`、`RecyclePanel.vue`、`SettingsPanel.vue`
2. **日期/时间格式化 `formatDate` / `formatDateTime`（7 处平行实现）**：
   - `CloudPanel.vue`（2 处）、`KnowledgeDocumentList.vue`、`KnowledgePanel.vue`、`KnowledgeReader.vue`、`MeetingPoster.vue`、`MeetingsPanel.vue`、`RecyclePanel.vue`
3. **异常文案提取 `e instanceof Error ? e.message : String(e)`（4 个局部函数 + 35+ 处内联）**：
   - `useEasyShare.ts`、`SettingsPanel.vue`、`meetingSession.ts`、`FileMemberEditor.vue` 及各面板内联分支
4. **文件扩展名/类型/图标分类（重复）**：`CloudPanel.vue` 与 `RecyclePanel.vue` 各自解析扩展名和文件类型标签。
5. **知识服务登录态与事件监听（双份状态机）**：`KnowledgePanel.vue` 与 `MeetingsPanel.vue` 各自维护 `status`、`statusLoading`、刷新竞态序号，并各自 `EventsOn('knowledge:target-changed')` / `EventsOn('knowledge:session-changed')`。
6. **Wails runtime 直接引用（8 处散落）**：各组件直接 import `wailsjs/runtime/runtime` 的 `EventsOn`。

### 4.3 Python 侧
1. **切块→向量化→入库记录构建（4 处平行实现）**：
   - `knowledge/app/pipeline/service.py`、`knowledge/app/kb/rebuild.py`、`knowledge/app/api/routes.py`、`knowledge/app/meetings/routes.py`
2. **控制面 HTTP 调用与信封解析（2 处平行实现）**：
   - `knowledge/app/auth/sso.py` 与 `knowledge/app/rag/access.py` 各自用 `urllib.request` 手工拼接 `Authorization` / `clientid`、超时、错误处理和 JSON 解析。
3. **OpenAI 客户端创建（6 处分散）**：
   - `knowledge/app/kb/contextual.py`、`embedder.py`、`reranker.py`、`rag/generator.py`、`rag/multi_hop.py` 与 `engine/minutecraft/summarizer.py`（其中仅 `summarizer.py` 显式设置了 `httpx.Client(trust_env=False)`）。
4. **SQLite 连接与表初始化（3 处分散）**：`auth/store.py`、`jobs/store.py`、`kb/query_log.py`。
5. **FastAPI 废弃状态码**：多处仍使用 `status.HTTP_422_UNPROCESSABLE_ENTITY`（Starlette 已发 deprecation warning）。

### 4.4 Java 控制面侧
1. **发布资产双阶段预签名生命周期（~70% 逐行拷贝）**：
   - `AppReleaseService.java`（305 行）与 `PluginService.java`（342 行）重复 `VERSION_PATTERN`、`FILENAME_PATTERN`、`SHA256_PATTERN`、`requireMatch`、`TIME_FORMAT`、`formatTime`、`objectPrefix`、`publishAsset`（且两处都用 O(N) `listAt` 而非 O(1) `metadataAt`）、`resolveDownloadUrl`、`deleteRelease`。
2. **`sys_config` 读写与 URL 校验（100% 重复）**：`AiConfigController` 与 `ServiceConfigController` 各自直接查 `SysConfigRowMapper`；`AiConfigController` 还手写 60 行正则 JSON 序列化/解析，并每次请求新建 `HttpClient`。
3. **空间归一 / `ownerIdOf` / `prefixOf`（7+ 处重复）**：散落在 `DriveController`、`DriveUploadCommitController`、`DriveRecycleService`、`DriveUploadService`、`ShareService`、`KnowledgeAclService`。
4. **有效账号/部门校验与展示名回退（多处绕过 `PermissionSubjectService`）**：`FileRoleService`、`PermissionRoleService`、`SpaceController`、`DriveController` 各自直查 `sysUserDeptMapper` / `sysDeptRowMapper`，并产生多处 N+1 查询。
5. **Snowflake 字符串 ID 解析（3 种实现）**与 **部门 CSV 编解码（3 处实现）**与 **`LocalDateTime → Instant` 转换（4 处实现）**。
6. **超管活态校验不对称**：部分管理端点仅靠 `@SaCheckRole("superadmin")`，未调用 `PermissionSubjectService.requireActiveSuperAdmin()`。

---

## 5. 规范偏离与关键缺陷清单（Norm Deviations & Bugs）

| 编号 | 类别 | 具体问题 | 严重度 | 处理策略 |
| --- | --- | --- | --- | --- |
| D-01 | 部署/SQL SSOT | `deploy/ruoyi-db/easyshare-recycle-snapshot.sql` 缺失于 `scripts/ship-control-plane.ps1` 与 `deploy/ruoyi-db/README.md`，全新部署或升级将直接缺表/缺列 | **P0 阻断** | 立即修复 + 建立 `migrations.txt` 唯一清单与 CI 守卫 |
| D-02 | 认证配置漂移 | `deploy/ruoyi-db/easyshare-drive.yml` 的 `security.excludes` 遗漏 `/easyshare/profile/avatars/*`（`@SaIgnore` 无法绕过 RuoYi `SaRouter`） | **P0 缺陷** | 立即修复 + 增加 `@SaIgnore` ↔ `security.excludes` CI 守卫 |
| D-03 | CI 盲区 | `quality-gates.yml` 仅跑前端与脚本门禁，不跑 `go vet` / `go test`，也不检查跨层架构边界 | **P0 治理缺口** | 增加 Go 门禁 + 架构边界静态守卫脚本 |
| D-04 | 权限边界漏洞 | `DriveController.versions` / `restoreVersion` / `share` / `recycle` 存在未收口到 `readablePrefix` / `checkSharedWritable` / `FileRoleService` 的旁路 | **P1 安全** | 补齐测试基线后统一收口（保留契约兼容性，需谨慎核对现有测试与产品语义） |
| D-05 | Java 控制器膨胀 | `DriveController.java`（1,126 行，13 依赖，含 `@Transactional` 业务编排）与 `DriveUploadCommitController` 分裂 | **P1 架构熵** | 提取应用服务 + 拆分高内聚控制器，保 URL/JSON 契约与文档符号 |
| D-06 | Go 根包膨胀 | `app.go`（3,455 行）承载 10+ 领域；4 套平行 RuoYi HTTP 客户端；`internal/api/knowledge.go`（1,174 行）大量样板 | **P1 架构熵** | 按职责拆分 `app_*.go` + 统一 RuoYi 客户端基础层 + 收口代理样板 |
| D-07 | 前端重复工具与状态 | 7 套字节格式化、7 套日期格式化、4 套错误提取、双份知识登录态、8 处直连 `wailsjs/runtime` | **P1 架构熵** | 建立权威 `utils/format.ts`、`utils/fileType.ts`、`services/events.ts`、`composables/useKnowledgeSession.ts`，全量迁移并删除旧副本 + 加防回归测试 |
| D-08 | Python 重复入库与控制面调用 | 4 处重复向量入库构建、2 处手写控制面 HTTP、6 处分散 OpenAI 客户端、3 处 SQLite 连接 | **P1 架构熵** | 抽离权威入库/控制面/SQLite/OpenAI 公共层并迁移全部调用方 |
| D-09 | 单传 vs 分片语义不一致 | `DriveUploadService.complete` 去重未做 `metadataAt` 核验且未做 `versionService.snapshot` | **P1 可靠性** | 对齐 `presignPut` 与 `complete` 的版本快照与去重核验 |
| D-10 | 文档/ADR 陈旧 | `docs/adr/README.md`、`0007`、`docs/benchmark-absorption.md` 与当前实现存在漂移 | **P2 文档** | 逐批治理后同步刷新，保持 `check-doc-refs.mjs` 0 失败 |

---

## 6. 待用户确认事项（产品决策 / 破坏性变更）

> 原则：遇到需要产品决策、重大架构变更或破坏性迁移的事项，登记在此并继续执行其他可安全落地的治理任务。

1. **生产 `deploy/server-linux/compose.yaml` 是否强制开启 `captcha.enable` 与 `api-decrypt.enabled`**（与 ADR-0007 不变量 5 冲突）：涉及现网客户端登录兼容与运维密钥配置，需产品/运维拍板。
2. **`deploy/rustfs/compose.yaml` vs `deploy/server-linux/compose.yaml` RustFS 镜像版本统一**：涉及生产对象存储升级窗口，需运维确认。
3. **Go 根包文件整体迁入 `internal/appdesktop/`**：Wails v2 绑定要求导出方法留在 `package main` 的 `App` 结构体上，因此**不可**盲目将 `App` 移出根包；本治理采用“根包按领域拆分高内聚文件 + 复杂业务逻辑下沉至 `internal/*` 深度模块”的零破坏方案。
4. **`platform-drive` 独立 CI Maven 构建**：由于上游 RuoYi 父 POM（`platform/pom.xml`）被 gitignore 且不在公网 Maven Central，若要在 GitHub Actions 跑 Java 单测，需决定是在 CI 缓存/克隆上游 RuoYi POM 还是提供轻量测试 POM。
