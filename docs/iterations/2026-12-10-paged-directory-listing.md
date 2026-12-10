# EasyShare 第四轮：大目录分页与列表性能

## 用户问题

前三轮已补齐批量文件工作流、企业内网优先与下载断点恢复。大目录仍依赖整空间读取和前端聚合，员工打开含大量文件的公司、部门或项目目录时，首次显示与反复刷新成本随整个空间增长。本轮由用户选择「大目录分页与列表性能」。

## 目标

1. 索引就绪后，当前目录按页读取，首屏展示不再依赖整个空间的正文或元数据列表；历史空间首次接入先按批整理并显示真实状态。
2. 列表渲染与分页结果有明确上限，搜索、排序、目录切换与刷新保持一致。
3. 延续实时账号、空间和文件权限检查；迟到请求不能覆盖新账号或新目录的结果。
4. 现有批量上传、目录下载与下载断点恢复继续使用稳定文件身份，不以当前可见页冒充完整目录。

## 非目标

自动备份、原生协同根、Office 协同与公司部署验收另行迭代。本轮不提交推送、安装客户端或正式发布。

## 设计决策

1. 新增控制面 `GET /easyshare/drive/objects/page` 与显式 `pagedDirectoryListing` 能力。数据库按当前目录、稳定账号/空间和文件权限过滤，再做名称/大小/修改时间的游标分页；同值用稳定 fileId 排序。服务端最多返回 200 项，桌面工作区固定每页 100 项，目录先于文件。前端保留服务端顺序。证据：`platform-drive/src/main/java/org/dromara/easyshare/drive/mapper/DriveDirectoryPageSql.java` · `files`、`platform-drive/src/main/java/org/dromara/easyshare/drive/service/DriveDirectoryPageService.java` · `page`。
2. 游标绑定账号、空间、目录、检索、排序、筛选和读取水位；空间内容变化或格式不完整时作废，客户端最多自动回到第一页一次。账号有效性在读取前后核验，共享文件仍由现有四档角色梯子作最终裁决；隐式目录只公开可见子项已经公开的路径，不携带隐藏目录的身份或时间。证据：`platform-drive/src/main/java/org/dromara/easyshare/drive/service/DriveDirectoryPageService.java` · `readCursor`、`platform-drive/src/main/java/org/dromara/easyshare/drive/service/FileRoleService.java` · `ladder`。
3. 历史对象登记与正常目录页分离。S3 每批只读至多 500 个直接对象/目录前缀，delimiter 跳过 `.content/` 等内部树；扫描位置与租约持久化，存储请求不持数据库事务，登记与检查点一起提交。空间版本变化时丢弃该批并重列，防止把并发删除/移动后的旧清单重新认领。只写 `legacy_listing_verified`，保留旧文件 `content_path=NULL` 的读取与移动语义，不在列举期间读正文或复制封存。证据：`platform-drive/src/main/java/org/dromara/easyshare/drive/service/DriveDirectoryIndexService.java` · `advance`、`platform-drive/src/main/java/org/dromara/easyshare/drive/DriveStorage.java` · `legacyListingPage`。
4. 目录结构守卫只处理身份、空间、路径、类型或生命周期的变化；祖先按精确路径、子树按 C 序前缀范围查询，仍使用原空间事务锁。正文、版本和索引元数据更新不反复检查未变化的目录结构。证据：`deploy/ruoyi-db/easyshare-directory-pagination.sql` · `es_file_directory_guard`。
5. 分页状态集中在 `useEasyShare.ts`，主列表和移动目录选择各用一个有界浏览器。查询切换立即清空旧数据并作废迟到响应，搜索防抖 180ms，文件变更刷新合并 150ms；历史整理按 250ms 推进，不把未整理完的状态显示为空目录。翻页清除原页选择，批量下载仍按原完整目录执行器工作，删除确认不再用当前页伪造子项数量。证据：`frontend/src/composables/useEasyShare.ts` · `useDriveDirectoryPages`、`frontend/src/components/CloudPanel.vue` · `movePager`。
6. 旧控制面明确走 Go 侧兼容分页，WebView 始终只接收当前页。兼容游标绑定账号和完整列表指纹；新分页协议的权限/网络/数据错误不回退旧接口。证据：`internal/drive/directory_page.go` · `DirectoryPage`、`internal/desktopapp/app_cloud_directory.go` · `CloudDirectoryPage`。

前端使用 modern-web-guidance 的 `performance` 指南，落实“DO debounce or throttle rapid event listeners”；保留现有语义表格和键盘滚动区域，未将整个空间的数据塞入虚拟列表。

## 兼容与迁移

保留上一轮未提交改动，正式版本仍为 0.5.9。新增迁移 `easyshare-directory-pagination.sql` 依赖 directory、upload-publication、file-member 与 file-mark，增加派生 parent_path、旧对象已核验标记、查询索引及扫描检查点，并替换目录结构守卫。部署顺序是停写并按现有发布协议排空旧签名 → 执行发布清单中的迁移 → 升级控制面 → 同时替换桌面与 Core；历史空间首次打开会按批整理，期间显示“正在整理历史文件”。

旧客户端保留 `/objects`；旧控制面继续被新客户端兼容读取，但完整列举的网络/Go 内存成本仍存在，性能收益需要控制面升级。账号、配置、端口和任务日志没有新迁移；Wails 方法、生成模型和前端类型/service 同步更新。

## 验证计划

沿用上一轮加速开发方式：不新增或运行本地测试套件，保留 CI；完成相关生产构建、类型与文档检查，并以隔离探针核验分页边界、权限裁剪、重复/漏项与迟到响应。真实公司数据和实机表现不以隔离结果代替。

## 发布与回滚

交付源码、Windows 两个 EXE 与当前控制面模块 JAR；不等于安装、公司部署、tag 或正式发布。回滚时替换控制面、桌面与 Core，保留新增列/索引/扫描记录；旧程序忽略新列并继续完整列举，不删除用户文件或回退既有上传发布协议。

## 完成记录

源码实现、生产构建、静态检查与隔离核验完成，进度文档已归档。本轮没有新增仓库测试用例，只适配现有前端夹具的分页与异步检索；没有运行本地 Go/vitest/pytest/Java 测试套件，CI 保持开启。正式版本仍为 0.5.9，未提交推送、安装或部署。

2026-12-10 的本机证据保存在忽略目录 `build/diag/fourth-round/`，包括 SQL/Mapper/结构守卫/Go 四份 JSON 报告、Java 和 Go 探针源码及构建日志。Java 使用本轮生产源码、实际 MyBatis Mapper、现有角色服务和隔离 PostgreSQL；组织目录、外部存储及部分变更日志接口采用受控替身，不是公司活栈。

| 核验 | 实测结果 |
| --- | --- |
| 生产构建 | 前端 vue-tsc/Vite、Windows Core/Wails 桌面、Linux amd64 Core 和 Java reactor package 均通过；最终 Windows 桌面包含当前前端，实际字符串与数值产品版本均为 0.5.9 |
| 静态检查 | 设计 token/组件字面色、文档符号引用、正式版本一致性及 SQL 发布清单生成通过；生成模型只保留字段变更，移除生成器带入的行尾空白 |
| 十万文件分页 | 100,003 个文件按名称、大小、修改时间的六种升降序完整遍历，均无重复/漏项；每个公开页至多 100 项，最后一页 3 项 |
| SQL 查询与目录 | 六次首屏 SQL 查询中位数 3.4367ms；237 个显式/隐式目录完整列举；目录前缀与查询中的百分号/下划线按字面匹配，Unicode 排序值来自数据库 |
| 文件权限 | 12 种共享角色/部门/空白边界、个人/项目归属、收藏与最近过滤通过；隐式父目录不泄露只有隐藏子项的名称 |
| 实际 Mapper 与游标 | 真实服务的 JSON 游标往返、查询/账号/版本/格式失效、读取期间版本变化、目录优先阶段及有界目录身份查询通过 |
| 历史登记 | 保留稳定身份、软删墓碑、旧正文空指针、已封存正文及空目录；领取丢失回滚登记，S3 列举期间和事务内水位变化都丢弃旧批次后重试 |
| 结构守卫 | 在十万已存文件下，50 次元数据更新旧守卫 2842.8988ms、新守卫 8.0847ms；500 次结构插入 29.7425ms；父文件、隐式子项、非空删除/移动/回收、类型转换和字面前缀邻居约束通过，双连接父/子两种先后次序均保留事务串行保护 |
| Go 协议 | 编码与字符串身份、新接口超量/缺字段/拒权/重置拒绝、历史整理状态、非法路径、旧控制面分页/空目录/快筛及账号/清单指纹通过；新接口失败触发旧接口回退 0 次 |
| 真实浏览器 | 10,000 个文件夹具的列表/网格均只保留 100 项；相邻两页重叠 0，上一页完全还原；检索与排序重置第一页，连续输入只留下最后结果；移动目录逐层选择及无水平溢出通过 |

最终交付产物是 `build/bin/easyshare.exe`、`build/bin/easyshare-core.exe`、`build/diag/fourth-round/easyshare-core-linux` 与 `platform-drive/target/easyshare-drive-6.0.0.jar`，大小/SHA256 保存在 `build/diag/fourth-round/artifacts-report.json`。本轮未重建 NSIS 或可执行 ruoyi-admin；控制面模块 JAR 不能替代完整部署包，部署时必须重新打包包含当前模块的 ruoyi-admin。

临时 PostgreSQL 容器已核对身份后移除，5179 端口的预览服务已停止；预览产物归入 `build/diag/fourth-round/ui-preview/` 留作复查。构建与探针日志保留在同一忽略目录，不把生成预览文件加入源码变更。

上述耗时是同机隔离 SQL/触发器对照，浏览器使用独立 Wails 夹具，不代表公司请求链路、真实 TLS/存储、断电、Mac 或已安装 Windows 客户端的运行验收。历史整理的首次耗时与原生全量读取成本仍需结合公司数据验证；分页完成不会自动修复外部程序直接改写对象存储的内容。新接口部署必须先执行 SQL 并升级控制面。

2026-12-10 用户要求提交推送：第三、第四轮共同提交 `79cd5fa` 已同步双仓 dev。Quality Gates 抓到旧回归夹具在首次异步请求尚未发起时就点击刷新，未形成要验证的并发场景；`8332b2d` 补齐首次请求等待，保持原迟到响应断言并已同步双仓。该修正的 [Quality Gates](https://github.com/ersanzi/easy-share/actions/runs/48496603682) 与 [Backend regression](https://github.com/ersanzi/easy-share/actions/runs/48496603742) 均通过；本轮未安装、部署或发布。
