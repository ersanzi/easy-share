# 架构治理决策记录（AGDR）

> 记录本次系统性架构降熵过程中的关键权衡与备选方案比较，确保每项规范与抽象都通过 Deletion Test。

---

## AGDR-001：根包 `package main` 采用“按领域拆文件 + 业务下沉 `internal/*`”而非迁移 `App` 出根包
- **背景**：仓库根目录有 ~75 个 `.go` 文件，其中 `app.go` 达 3,455 行。
- **方案对比**：
  - 方案 A：将 `App` 移入 `internal/desktopapp` 并由 `main.go` 转发。**未通过 Deletion Test**——Wails v2 代码生成器绑定的是 `main.App` 导出方法，强行搬包只会增加一层 100+ 方法的浅转发层，且破坏全部 Wails TS 绑定路径。
  - 方案 B（采纳）：保留 `main.App` 作为薄 Wails 桥接门面，将 `app.go` 按业务域拆分为高内聚文件（`app_account.go`、`app_admin.go`、`app_cloud.go`、`app_knowledge.go`、`app_transfers.go`），同时把通用协议逻辑下沉到深度 `internal/*` 包。
- **结果**：零 Wails 契约破坏，显著提升可读性与多 Agent 并行修改的局部性（Locality of Change）。

## AGDR-002：SQL 迁移顺序采用单一声明清单 `deploy/ruoyi-db/migrations.txt`
- **背景**：`scripts/ship-control-plane.ps1` 与 `deploy/ruoyi-db/README.md` 各自手抄 SQL 文件列表，导致新增的 `easyshare-recycle-snapshot.sql` 漏登，留下隐蔽的部署崩溃缺陷。
- **决策**：建立 `deploy/ruoyi-db/migrations.txt` 作为迁移顺序的唯一真相源（Single Source of Truth），部署脚本动态读取该清单，并通过 `scripts/diag/check-control-plane-config.mjs` 在 CI 中强制校验目录内全部 `easyshare-*.sql` 均已登记。

## AGDR-003：可执行架构守卫统一采用零依赖 Node 脚本接入 `quality-gates.yml`
- **背景**：仓库横跨 Go / TypeScript / Python / Java 四栈，而 `.github/workflows/quality-gates.yml` 已固定运行 Node 22 与前端依赖，且已有 `check-doc-refs.mjs`、`check-release-pipeline.mjs`、`static-ui-motion.test.mjs` 等成熟模式。
- **决策**：延续同构技术栈，采用零额外依赖的 Node ESM 脚本（带 `--self-test` 自证不会空跑）实现跨栈架构边界与配置一致性守卫，并直接纳入 `quality-gates.yml`，避免引入重型第三方分析器增加维护成本。
