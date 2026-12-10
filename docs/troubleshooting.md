# EasyShare 故障排查

## 云盘下载断点与缓存（2026-12-09）

- **继续后从零开始**：检查点缺失、格式/前缀摘要不符或旧任务随机片段没有绑定意图时会重新下载。不要手工修改 `.part.json` 的字节位置；元数据 I/O/权限错误会保留片段并报错。证据：`internal/task/download.go` · `OpenDownloadPartial`。
- **网络失败但进度保留**：同一领取最多三次短重连，连续失败后由用户继续；程序重启也需手动继续。没有强 ETag 或存储忽略 Range 时完整读取并核验旧前缀，因此该兼容路径仍消耗全文件流量。证据：`internal/drive/download.go` · `DownloadToPartial`。
- **云端正文/版本已变化**：原任务不再提供继续，重新选择云盘文件下载；412/416、错区间、错总长或不同 ETag 不可拼接。最终下载权限被撤销时不会落位，取消可释放对应缓存。证据：`internal/task/resume.go` · `taskView`。
- **换号后打开片段被拒绝**：正文和检查点受原任务账号约束，Windows 路径大小写变化也不解除该检查。它约束应用入口，操作系统本身的文件权限仍由同一 Windows 用户管理。证据：`internal/task/download.go` · `DownloadArtifactPaths`。

## 企业内网优先传输（2026-12-09）

- **人在公司但传输仍慢**：检查员工可达的 `RUSTFS_LAN_ENDPOINT`；服务端的 `RUSTFS_INTERNAL_ENDPOINT=http://rustfs:9000` 不能代表员工电脑可达。域名必须在员工网络解析为私有 IP，HTTPS 证书须可信，也可用内网 DNS 让默认存储域名直达内网。证据：`platform-drive/src/main/java/org/dromara/easyshare/drive/DriveStorage.java` · `clientLanEndpoint`。
- **内网失败后使用默认入口**：连接、TLS、响应头或服务端错误触发同对象回退；网络故障会暂避内网 30 秒，单文件 403/404 不封锁其他文件。保留正常证书校验，不支持 HTTPS 降成 HTTP。证据：`internal/cloud/transport/client.go` · `transferTargets`。
- **内网签名失败/403**：确认代理保留原 Host（含端口）、路径及查询串；两条路径必须独立签名，不改既有 URL。可选入口误配保留默认存储并记录日志。证据：`platform-drive/src/main/java/org/dromara/easyshare/drive/DriveStorage.java` · `presignPutUrlsAt`。
- **下载中途断开**：云盘同一任务自动短重连并保留已确认片段，连续三次失败后在传输中心点击「继续下载」；内网正文故障重连切默认入口，Range/If-Match 条件保留。成员收发仍使用原恢复入口。证据：`internal/drive/download.go` · `DownloadToPartial`。
- **预览过期/账号已变化**：重新打开文件。临时本机票据绑定账号和空间，服务端每次取数复核下载权，切换账号不继续输出旧内容。证据：`internal/desktopapp/app_cloud_preview.go` · `cloudPreviewReader`。

## 文件批次和任务日志（2026-12-09）

- **文件任务登记失败，但传输中心已出现任务**：回执可能丢失。登记器不重发同一批 POST；先在传输中心核对并恢复已经登记的项，未登记部分重新选择。证据：`internal/desktopapp/app_task_resume_batch.go` · `flush`。
- **暂停/取消仍显示正在停止**：请求已保存，但执行器尚未确认停止，不允许提前释放占用或启动同一目标的新执行。已经完整提交的文件会确认完成，取消不删除已完成文件。上传使用原分片恢复，云盘下载核验检查点后续传；用户暂停项不会自动启动。证据：`internal/task/control.go` · `RequestControl`。
- **批量移动提示需要升级服务端**：更新控制面的新移动接口；不能退回按旧路径重做。文件被替换或版本变化应刷新并重新选择，原删除已被还原也不能重用旧删除操作再次删。证据：`internal/desktopapp/app_cloud_selected_mutation.go` · `CloudMoveSelected`。
- **历史无法恢复或任务归属无法核验**：先保留检查点和日志两份原件，停止 Core，从同一备份恢复。缺少检查点、重复/无效记录、完整记录摘要错误或未知日志 schema 都会报错；只有没有换行的末尾片段会被修剪。新版本正常恢复/退出后才能回滚旧程序。证据：`internal/task/persist.go` · `PersistenceError`、`internal/task/journal.go` · `replayJournalLocked`。
- **下载有同名副本或文件夹无法准备**：本地名称会避开 Windows 设备名（含多扩展名）及大小写/Unicode 等价冲突；已存在的接收目录不混入本次下载。目录结构或目标发生变化时宁可报错，也不覆盖其它文件。证据：`internal/desktopapp/app_cloud_batch_download.go` · `downloadLayout`。

## 任务状态、失败恢复与增量重放（2026-12-08）

- LAN 接收原先用普通 Update 修改 LocalPath，被不可变字段护栏拒绝，结果文件已落盘但任务还在 running。接收路径与完成改走内部耐久提交：`internal/task/lan.go` · `CompleteLANReceive`；公共 PATCH 不驱动 LAN 状态。
- 状态字段不能代表执行器仍然存在。磁盘不可写时，最后成功状态可能仍是 pending/running，但连接已经结束；依据该状态禁止删除会让任务永久 busy。真实占用在创建事务内登记、连接/执行退出时释放，公开视图投影 interrupted，raw 状态和历史保持最后成功值。存储恢复后无需重启即可删除或清理：`internal/task/lan.go` · `EndLANExecution`、`internal/task/lan.go` · `taskViewLocked`。
- 普通 Create/Update/Delete/Clear 与恢复任务必须共用先刷盘后落内存的提交，失败不报告成功也不发送零值事件；锁顺序固定 persistMutex → mutex。实现：`internal/task/mutate.go` · `commitChangesLocked`。纯内存更新不做历史快照，磁盘全量快照的性能另算。
- 接收字节结束不代表目录已解压/刷盘。慢盘超过网络闲置期限会让双方状态分叉；只有双向协商 receiptProgress 后才发送 processing 心跳，最终回执与心跳由单协程串行写。退出必须等待消息泵结束：`internal/transfer/receipt.go` · `startReceiptPump`。
- 同名接收不能用先 Stat 后 Rename 保证不覆盖。目录在私有临时目录完成后原子发布；Windows MoveFileEx 不带 REPLACE_EXISTING，macOS/Linux 使用 no-replace 语义，失败只清理自有暂存，不能 RemoveAll 最终目录。
- 移动事件重放时旧路径已不存在，不能据此删除新路径。索引合并和小批逐条实现共用该规则，80,787 次随机差分执行验证顺序与隔离；反例：`internal/drive/changes_apply_test.go` · `TestApplyChangesMovedIsIdempotent`。

## Range、SQL 前缀与检索重复工作（2026-12-08）

- Range 的 offset/length 在签发和网络前检查，负值或溢出不得进入切片。206 的 Content-Range 必须与请求坐标一致，合法文件末尾裁剪不是短读；读取器仍要限制边界并拒绝提前 EOF。200 兼容回退只流式跳过前缀，不用 ReadAll 整份大文件：`internal/httprange/range.go` · `Fetch`。
- SQL 的 LIKE 'a_b/%' 会匹配 a_b、axb、a%b 和带反斜杠的同长度目录。不能禁止已有合法文件名；按独立 ! 转义参数，并显式 ESCAPE '!'。真实 PostgreSQL 16 验证新前缀和 owner 条件只命中对应行，旧写法命中四行：`scripts/diag/sql-prefix-probe.sql`。
- 无变更 BM25 热查询不应反复深复制全部 embedding 或计算全文摘要。词法修订在成功提交时发布，倒排与稳定 Top-K 保留评分顺序；返回 records/metadata 必须隔离，防调用方绕过修订：`knowledge/app/kb/store.py` · `snapshot_if_changed`。
- 权限缓存不能换取性能。发布状态按 doc/version 去重，外部精排/裁判和最终响应仍实时复核 ACL。回收站也要按当前文件角色过滤，不能仅凭空间可读返回名称/版本元数据。

## 模型维度探测的偶发 409（2026-12-08）

- 全量回归中两个不同配置用例出现 409，而局部复跑通过。最小反例控制第二次 TLS 根证书加载阻塞，同一候选请求尚未进入 HTTP 传输便耗尽三秒总预算；并发槽并没有耗尽。历史失败日志没有阶段计时，不能据此断言每次历史失败均同因。
- 默认 certifi 信任包的路径、mtime_ns、size 相同时复用准备好的 TLS 上下文；信任包变化失效，自定义 SSL_CERT_FILE/SSL_CERT_DIR 逐次加载，第一次冷加载仍计入总预算。只缓存 TLS 资源，不缓存模型密钥、账号或权限。实现：`knowledge/app/kb/embedder.py` · `_probe_ssl_context`。
- 同样 20 次 MockTransport 探测，默认 TLS 构造 20 → 1 次，中位耗时约 406.327 → 0.677 ms。该结果只衡量本机准备开销，不代表外部模型响应；三秒、两个无排队槽和 4MiB 响应上限继续由实际接口回归。

## Wails 缺 NSIS 仍返回成功退出码（2026-12-08）

- Wails CLI 的 NSIS 阶段找不到 makensis 时只输出警告，仍可返回 0；仅检查退出码和 PE 同版本，会误把旧安装包当成新包。
- 完整 `scripts/build.ps1` 在编译前确认打包器、在编译后核对新安装包生成时间。单独调用 Wails 的终端也要配置同一 NSIS PATH，或直接调用已安装 makensis，并核对本次开始后的时间、实际版本、大小和 SHA256。
- NSIS PATH 只在构建子 PowerShell 内设置时，不会回写父终端；后续增量编译必须再次定位工具。本轮精确命名产物和摘要见本地 build-manifest.json、nsis-final-package.log。

## Windows CI 的原生 Shell 文件身份误判（2026-12-08）

- `SHParseDisplayName` / `CF_HDROP` 会把 8.3 短路径别名还原为长路径。GitHub Windows runner 的临时目录可含 `RUNNER~1`；把返回路径与输入字符串比较会误报，即使实际文件完全相同。用真实短路径临时目录运行两项原生测试，可稳定复现。
- 两项测试先核对 CF_HDROP、文件数与错误，再对来源和返回路径执行 `os.Stat` / `os.SameFile`。不能以大小写折叠或文件名相同代替物理身份；错误对象仍被拒绝。回归：`internal/desktopapp/member_drop_windows_test.go` · `TestMemberOleUsesRealShellFileIdentity`、`internal/desktopapp/member_quicksend_ole_fixture_test.go` · `TestNativeShellSourceProvidesFileDrop`。
- `internal/desktopapp/member_quicksend_ole_fixture_test.go` · `nativeShellSourcePaths` 通过系统 API 取得同一文件的长路径和短别名，两种输入均走真实 Shell；每个来源单独释放 COM 数据和 STGMEDIUM，避免循环中的原生资源悬挂。
- v0.5.7 已推正式标签后发现该 CI 问题，保留标签并将不完整 Release 标为预发布，修复后升 v0.5.8；不重打旧标签或把新提交的安装资产混入旧标签。过程见[发行记录](iterations/2026-12-08-v0.5.8-release.md)。

## 网盘筛选、菜单焦点与窄屏验收（2026-12-08）

- 最近/收藏是空间级视图，不能复用只列根目录直接文件的结果；要平铺后代文件，同时排除目录占位。视图判据见 `frontend/src/utils/driveFolder.ts` · `buildDriveView`。全选从可见文件提取键，避免对筛选外文件执行批量操作：`frontend/src/components/CloudPanel.vue` · `allFileKeys`。
- 常规/批量工具条的离场动画会让同名布局按钮短暂出现两份，快速操作与焦点会落到错误节点。工具条保持单个节点，浏览方式放在条件内容外，切换操作内容而不替换布局开关。
- 原生 popover 的 toggle 事件异步合并，不能用尚未更新的 Vue 布尔值决定是否关闭。脚本读取 `:popover-open`，触发按钮与菜单内的 Tab 都能离开菜单；实现：`frontend/src/components/DriveMenu.vue` · `isOpen`。
- 菜单打开后可能异步出现本地入口，回退浏览器仍须为新项补菜单角色与 Tab 顺序，并保留当前焦点。组件更新时补齐：`frontend/src/components/DriveMenu.vue` · `syncFallbackItems`；迟到路径回归先复现缺失语义再修复。
- 新浏览器已支持 focusgroup 的原生 menu/menuitem 语义，较旧 Playwright 的角色定位器可能报告菜单不存在。先核对浏览器辅助功能树与实际方向键，不要为了通过定位器为受支持的原生组重复加角色/游走焦点。验收使用 `scripts/diag/check-compact-drive-ui.mjs` · `checkMenuAccessibility`。
- 触摸预览要设置 viewport 元信息并实际启用 coarse pointer；否则浏览器以约 980 像素排版，窄屏与长文件名测试会给出错误结论。生产 HTML 已有 viewport，隔离预览补齐同一项。主要触摸控件的规则须压过既有 compact 样式，并验证实际边界尺寸。

## 管理菜单过一会跳页、文件双击打不开（2026-12-08）

- 同账号资料/权限事件不能重新初始化菜单和清空草稿。先区分账号与授权是否变化；资料更新保留选中状态，真正撤权收起受限内容。页面恢复后重用集中保存的管理菜单；组件回归覆盖这两种情况。实现见 `frontend/src/components/AdminPanel.vue` · `refreshIdentity`。
- 「设置空间」的导航在点击时完成；慢查询不得在响应时改 tab，否则会抢走用户后来选择的菜单。实现：`frontend/src/components/AdminPanel.vue` · `openUserSpaces`。
- 单击打开详情后，缩窄列表会触发工具栏换行，使第二次点击落到别的文件。协同详情从侧面覆盖展开，保持列表几何稳定；真实浏览器双击与键盘 Enter 都要验证。实现：`frontend/src/components/CloudPanel.vue` · `openFile`。
- 控制面把普通员工的雪花账号 ID 序列化为字符串，版本作者不能用 Go int64 直接反序列化。版本列表兼容数字/字符串，在 Wails 边界保持字符串。回归：`internal/drive/version_test.go` · `TestVersionsPreserveSnowflakeAuthorAcrossTheBridge`。
- 回收站恢复不能直接使用只接受 active 状态的下载/文件访问判据。仅在回收管理的授权投影中按活动文件裁决当前成员角色，原记录仍保持 recycled，已删除正文的下载依然拒绝。实现：`platform-drive/src/main/java/org/dromara/easyshare/drive/service/FileRoleService.java` · `assertRecycleManage`。
- 新空间复用 shared 文件生命周期时，检查数据库批次约束和客户端能力探测。回收批次的 owner 分区必须接受已登记的空间 ID，原幂等身份与版本约束保留；能力探测使用统一空间校验。证据：`internal/drive/recycle_operations_test.go` · `TestRestoreCollaborationOperationPreservesSpaceSelector`。
- 受管空间扩展时同时检查知识服务。`spaces/` 必须走可信绑定与实时 ACL，不能被旧个人/公司前缀判断漏掉。判据集中在 `knowledge/app/rag/access.py` · `managed_key`，实际控制面/存储对接回归见 `scripts/diag/company_knowledge_proof.py` · `main`。
- Wails 重生成后，独立 Vite 预览可能保留旧 App.js 模块图；先核对磁盘导出与类型声明，再重启自己的预览服务。不要手工伪造生成绑定来消除报错。

## 已有 RustFS 的复用与备份（2026-12-07）

- 端口被 EasyShare 占用时，先核对 Compose 标签、实际容器和挂载再隔离原端口。目录属于 root 而镜像以 `rustfs` 用户运行会持续 `Permission denied`；按镜像实际 UID/GID 修正指定目录，不用 root 运行或全盘放宽权限。
- 同步两份 env、外部 Compose、预签名代理与容量目录；只改 URL 会遗留 `depends_on`、数据卷和整卷备份依赖。服务归属由 `deploy/server-linux/ops.py` · `owned_services` 统一决定。
- 共享桶备份持久保存原策略，只冻结本产品写入；核验全部正文、头和标签后恢复。`deploy/server-linux/storage_snapshot.py` · `thaw` 在策略被其他管理员修改时拒绝覆盖。版本化桶或未完成分片不能用逻辑快照冒充完整备份。
- CentOS 7 的 Bash 4.2 在 `set -u` 下展开空数组报未绑定变量；可选环境键追加到已有非空参数数组。语法检查无法发现此运行错误，要实际执行 health 和每日入口。

现场详情、备份位置与验收见[复用记录](iterations/2026-12-07-复用既有RustFS.md)。

## NPS 隔离试点、新装与真实任务准备（2026-12-05）

- **首装已有证书就被判为旧安装**：证书、固定运维镜像和空数据目录可以先于配置到达。`deploy/server-linux/ops.py` · `initialize` 只放行合法 `acme`、`tls`、`ops-image` 和完全空的普通 `state`、`releases` 目录。部分旧 env、未知内容、非空数据或链接继续拒绝。保留现场资产后按明确迁移处理，不能为了首装成功清空目录。
- **容器依赖检查报布尔值或端口非法**：Compose/systemd 的 env 单引号不能原样交给 Docker `--env-file`。Docker 会保留引号，使 `AUTH_ENABLED='true'` 和 `PORT='8000'` 变为非法的类型值。`deploy/server-linux/ops.py` · `knowledge_python` 先用 `read_env` 解码，再通过 `--env` 键名继承值。核对解码后的实际字段，不关闭 Settings 校验。真实 Docker 的失败及修复见 `build/diag/ops-env-retry-proof.json`。
- **知识源码失败重试沿用旧目录**：目录存在不等于候选可用。`deploy/server-linux/ops.py` · `knowledge_snapshot` 重试仍校验严格清单、全部 SHA256 和普通文件，拒绝篡改、硬链接及符号链接。`deploy/server-linux/ops.py` · `update_knowledge` 必须显式选择 revision 或带摘要的 source archive；停写更新不能提前重启写入服务。
- **恢复到同机后误用原项目或原脚本**：容器恢复显式使用独立 `--project` 和空目标，先核对 `主机名:绝对目录:项目名`。`deploy/server-linux/ops.py` · `restore` 拒绝既有容器及卷，恢复自己的 `tools/server-linux` 和 launcher，重定位状态路径并固定镜像。成功时保持停机，检查 HTTPS 配置后单独 resume；失败目标保留 `restore-incomplete.json`，不复用半套数据。
- **同机恢复通过后误认为已有灾难恢复**：带样本与干净备份的两次空目标恢复已核验文件 ID、版本、SHA256、冻结原件和知识状态。恢复副本的业务容器已停止，原栈保持就绪。证据仅覆盖同机独立项目、卷和路径，不能替代异机副本或磁盘损坏恢复；见 `build/evidence/nps-2026-12-04/server-acceptance-final/recovery-isolation.json` 和 `build/evidence/nps-2026-12-04/server-acceptance-final/clean-recovery-check.json`。
- **每日备份重复生成或完成标记掩盖损坏**：`deploy/server-linux/daily-backup.sh` · `verify` 始终验证完整组件、摘要和归档路径；同日重复运行还要核对成功标记中的 manifest SHA256，仅复查已有备份。现场 wrapper 实际执行和重复校验已通过，timer 为 enabled/active，下一次 `2026-12-06 03:00:00 Asia/Shanghai`。总耗时包含备份、校验及其他步骤，停写时长没有单独量测，不能拿 wrapper 总耗时承诺停写窗口。
- **Certbot 证书归档被链接安全检查拒绝**：不要放宽所有 tar 链接。`deploy/server-linux/ops.py` · `archive_control_plane` 只接受指向受管 `acme/archive` 普通文件的证书链接，归档保存内容和映射。`deploy/server-linux/ops.py` · `restore_acme_links` 校验路径及内容后重建 lineage。人工 DNS 签发的证书没有自动续期，须另行完成续期流程。
- **新装 admin 登录校验失败或登录审计 NPE**：首装内部凭据的 48 字符长度超过 RuoYi 登录的 30 字符上限。`deploy/server-linux/ops.py` · `initialize` 生成 30 字符 admin 密码，`deploy/server-linux/ops.py` · `migrate` 在写 SQL 前验证 24 至 30 字符。缺失或空白 User-Agent 属于合法 HTTP 请求，`platform-drive/src/main/java/org/dromara/easyshare/drive/LoginUserAgentFilter.java` · `doFilterInternal` 在请求上下文捕获前补齐 Unknown，多值头第一值空白也同样处理，不要求客户端伪造浏览器头。
- **部署使用默认 JWT 密钥或换机后会话签名失效**：`deploy/server-linux/ops.py` · `validate_jwt_signing_key` 校验新装独立随机十六进制密钥，配置持久化并通过 `SATOKEN_JWTSECRETKEY` 绑定。新模板拒绝缺项。旧备份按原模板恢复停机，显式轮换后重新创建 ruoyi 会使旧令牌失效，不能在恢复过程自动生成另一密钥。
- **Java 挂载包含证书、env 或访问日志泄露预签名**：控制面仅只读挂载 JAR、yml 与容量统计目录，不挂整个 control-plane。`deploy/server-linux/tls-proxy-nps.conf.example` · `log_format easyshare` 记录 `$uri`，不记录请求 query，避免把预签名写入访问日志。
- **小配额仍允许先 PUT 大正文**：Complete 的大小检查发生在对象已写入之后。`platform-drive/src/main/java/org/dromara/easyshare/drive/DriveStorage.java` · `presignPutAt` 和 `platform-drive/src/main/java/org/dromara/easyshare/drive/DriveStorage.java` · `presignPartAt` 将准确 Content-Length 纳入签名，应用安装包与插件资产也传登记大小。现场验证必须查看签名的 `SignedHeaders`，以不匹配正文确认 403 且对象不存在；仅看到 Complete 拒绝不能证明传输额度受控。
- **首次模型保存后查询或会议仍用旧模型**：`knowledge/app/services.py` · `reload_ai_components` 在模型、任务和索引锁内构造候选，落盘后统一切换检索、生成及会议组件。首次语义 Embedding 自动探测维度。非空索引或入库中拒绝不兼容空间切换；先完成重建，再切服务商或模型，不能直接复用旧向量。没有模型密钥时解析与关键词检索通过也不算语义验收。
- **插件生成内容上传失败后无法 Retry**：系统临时目录不适合作为可恢复任务的源。`internal/desktopapp/app_plugin_upload.go` · `createPluginUploadSource` 在宿主私有目录写入并 Sync，`internal/desktopapp/app_plugin_upload.go` · `uploadPluginContent` 等待真实上传、封存、校验及完成回执。失败由任务保留正文；`internal/desktopapp/app_plugin_upload.go` · `cleanupPluginUploadSource` 只删除受管随机源文件，拒绝链接，不清理普通文件。
- **千文件开始上传前长时间无进展**：原逐条登记每个文件都序列化全部历史并 Sync。`internal/task/resume.go` · `CreateResumableMany` 全量验证后一次持久化，成功才提交整批；`internal/api/task_retry.go` · `createResumableTaskBatch` 限制 256 条和 1MiB，成功只发一条无正文失效通知。`internal/desktopapp/app_task_resume_folder.go` · `uploadResumableFolder` 保留逐文件 SHA256/MD5 与版本校验，按实际 JSON 字节切块。后块失败只保留真实已提交前缀，不把部分失败显示为全部成功。
- **大批任务汇总栈溢出**：不要对全部时间或优先级参数展开调用 `Math.max` 或 `Math.min`。`frontend/src/utils/tasks.ts` · `summarizeBatchTasks` 一遍汇总，保留空集合和历史时间语义。准备阶段提速不证明渲染、传输或慢帧尾部已解决。
- **Windows race 二进制在测试开始前退出 `0xc0000139`**：本机默认链接 PE 从 kernel32 导入不存在的 WaitOnAddress/WakeByAddress 符号。PATH 调整没有解决。使用已安装 MinGW，在当前进程设置 `CC`，并执行 `go test -race -ldflags=-linkmode=external -p 1 -count=1 -json ./internal/task ./internal/api ./internal/desktop .`，由同步 API 导入库解决加载问题。实际四包顶层 179 PASS、12 SKIP、0 FAIL，没有竞态报告；独立故意竞态程序退出 66 并报告竞态。该结果不是 645 项全仓 race，通过证据见 `build/evidence/nps-2026-12-04/go-race-final-20261205-summary.json` 与 `build/evidence/race-runtime-20261205/diagnosis.md`。

本轮真实 IO 实验对 1000 个缓存 1KiB 文件做每侧 5 次交错测量。App 首 claim 前准备中位等待从 42.663 秒降至 5.530 秒，20 个样本均核验任务、源哈希、queued 持久意图与重载。完整复现及限制见 `build/evidence/task-batch-2026-12-05/report.md`。现场结果、新版 JAR 与完整恢复的独立验收状态见[本轮记录](iterations/2026-12-04-NPS部署与管理员模型配置.md)。

## 插件、Agent 接入与安装包验收（2026-12-04）

1. **控制面整包误找 LiteFlow 6.0.0**：不要给 Maven 全局传 `-Drevision=6.0.0`。它会覆盖第三方已发布 POM 内部的 `${revision}`。本仓父 POM 已固定版本，按开发手册的 reactor 命令打包；CI 同时验证实际 `ruoyi-admin.jar`，只测试 drive 模块不足以发现整包依赖问题。
2. **并行文件操作偶发提示权限正在更新**：授权、发布、删除与移动共用保护行。原 `NOWAIT` 会把短事务冲突直接交给用户；当前保护行在事务内等待最多 2 秒，组织/账号锁仍立即拒绝冲突，失败仍回滚。若持续超时，检查长事务和存储耗时，不要改为无界等待或跳过授权。
3. **隔离活栈不能按小整数猜账号和角色**：真实种子数据使用 19 位 ID。按 API 返回的用户名、角色 key 和部门 ID 装配，测试普通账号必须用最小权限角色。配额回归读取当前账号 ID 与原配额，结束后恢复实际原值。
4. **旧活栈用例只 PUT 字节就读回失败**：新上传协议还要求封存确认和发布，需从 `UploadIfVersion` 走完整链路。目录已经是持久实体，非空目录不能当空目录删除，空目录进入回收站。应更新这些断言，不能放宽生产协议迎合旧测试。
5. **插件 KV 为 `null` 后保存崩溃**：JSON 可解析不等于键值表有效。`loadKV` 拒绝空表引用并保留原文件；恢复已有备份后重试，不能静默覆盖草稿。

- **停用插件后仍可调用能力**：不能只检查 manifest 权限。安装/停用状态必须在 `InvokeFor` 入口裁决，无需额外权限的能力同样受控。
- **同时保存丢数据或临时文件被占用**：单个插件 KV 的读取、修改、写回是同一事务；只让最后的 Rename 原子不能防止前面的读改写覆盖。损坏数据必须保留原件并返回错误，不能自动当作空表保存。
- **升级失败后插件不见了**：换入 staging 失败时要恢复旧目录；不能在失败分支仍删掉旧版本。回滚失败保留备份目录及完整错误。
- **打开插件一直等待或短暂离线跳回首页**：保留最近可用列表，仅接受最新刷新；连接与页面加载超时给重试，旧页面 RPC 响应不能发给重新登记的页面。
- **企业 MCP 查询返回 401**：桌面配对通道复用当前知识登录态；独立 stdio 桥通过进程环境 `KNOWLEDGE_AUTH_TOKEN` 携带有效用户会话。不要关闭企业鉴权来绕过错误，不把令牌写进工具参数或日志。
- **Wails 返回成功但安装包没更新**：找不到 NSIS 时 Wails 可返回 0。完整构建必须先检查 makensis，并核对安装包属于本次生成，不能只检查旧文件存在。直接调用 Wails 后也要查看实际打包结果。
- **高刷新率下验收误报退出未完成**：固定 20 帧不等于 200ms，等待实际隐藏状态。性能报告同时保留 p95、最大慢帧和测试负载，不能只挑较好结果。

复现、修复和剩余正式部署条件见[本轮记录](iterations/2026-12-04-正式使用与Agent平台冲刺.md)。

## 企业试点升级与恢复（2026-11-26）

- **上传签名成功但未显示完成**：签发和传字节不等于发布成功。新协议必须取得 Complete 回执，核对返回的 fileId/版本；响应丢失时重试同一会话，不能另造成功状态。旧版客户端会被 commitProtocol=2 门禁拒绝，须同批升级控制面、Core 与桌面。
- **升级后旧上传覆盖新文件**：新正文使用独立封存键，升级前仍须排空旧版对逻辑键的签名。先核实旧配置的最大 TTL，再执行 quiesce 并等待该上界；最低十五分钟不代表旧配置一定只有十五分钟。迁移失败不得启动新写入，也不能直接降级到忽略 content_path 的旧服务。
- **恢复任务提示源文件/目标已变化**：这是保留新内容的保护。上传只有源内容、版本和账号一致才复用分片；云盘下载续传前和最终落位前核验目标，文件身份/版本变化需重新发起。旧任务缺少恢复意图时不提供“继续”。重试受理后仍要等真实运行事件，拒绝和错误显示在对应行。
- **回收站清理后容量仍未下降**：文件历史可能仍引用不可变正文；永久删除与物理回收不是同一步。不要手工删除 .content/.versions/.recycle 前缀；检查引用与清理日志，再按保留策略处置。全盘孤儿和历史保留策略仍未闭环。
- **知识更新失败或个人旧数据不可见**：可读取的上次成功版本会保留。新企业身份使用 issuer + subject_id，不能用重命名或复用用户名抢认旧归属；缺少可证明身份的数据需要专门迁移。监听目录不可达应修复挂载，不能当作批量删除信号。
- **health 正常但发布被拒绝**：知识 /health 只做存活检查，/ready 才验证依赖。检查其 jobs/index/storage/runner 状态与服务日志，不能改脚本跳过 503 或把旧健康响应当就绪。
- **备份恢复被拒绝**：先执行 verify-backup，校验全部文件、摘要和归档路径，再确认 target 返回的完整目标。恢复只接受空目标；已有数据不做覆盖式恢复。脚本本地替身测试不等于实际恢复演练，须在隔离服务器恢复并抽样回读文件与知识。

本轮变更、命令入口、测试及现场边界见 [迭代记录](iterations/2026-11-25-企业试点可靠性与可用性.md) 和 [部署说明](../deploy/server-linux/README.md)。

## 1. 先收集日志

日志目录：

```text
Windows: %LOCALAPPDATA%\EasyShare\logs
macOS:   ~/Library/Caches/EasyShare/logs
```

Windows 可按 `Win + R` 粘贴对应路径；macOS 可在 Finder 使用“前往文件夹”。复现一次后按时间查看：

| 文件 | 主要内容 |
| --- | --- |
| `desktop.log` | Wails 启动、Core 连接、API 操作、Vue/浏览器异常 |
| `core.log` | Core 生命周期、发现、接收、WebDAV、命名空间注册 |
| `core-process.log` | 子进程 stdout/stderr、正常日志初始化前的 panic |
| `desktop.log.1` / `core.log.1` | 5 MiB 轮转备份 |

日志可用于排障，但不要发送 `config.json`，因为它包含 API Token。

## 2. 「此电脑」入口打不开或内容为空

### Windows 个人CFAPI实验入口

这条路径不依赖 WebDAV UNC。先确认配套双程序、账号/配额和服务端目录迁移，再看 `desktop.log` 的能力探测及CFAPI连接结果。具体协议与测试见 [windows-cloud-primary.md](windows-cloud-primary.md)。

- 缺 `/capabilities`、数据库 `directory` 列或协议不匹配时必须停止发布入口，不能手工造本地目录或退回UNC冒充服务器接入。
- 点击悬浮窗“打开”应进入同一 `namespace.PersonalCLSID()` 注册入口；落到文档目录不算成功。
- 重启主窗仍在登录页但后台已登录，检查 `auth:restored` 与初查时序；入口刚出现又消失，检查旧入口清理是否发生在会话恢复之后。
- 悬浮拖入需开启 WebView2 Controller 外部drop；状态回写必须由窗口线程执行，不能在上传工作线程直接调用 COM/Eval。
- 对未水合/冲突/未上传文件的保护告警不能用删除pending、注销同步根、盲目重建目录消除。保存原文件、状态和日志后再诊断。
- 真实验收必须从“此电脑”点击进入，在根目录新建/粘贴/拖入，独立从服务器回读；仅namespace注册或API测试成功不足以验收。

### 桌面宠物与状态列

- 先确认实际运行的是包含 `internal/desktopapp/desktop_pet_windows.go` 的配套双程序，不能只编出候选不切换就宣称用户桌面可见；宠物位置记忆可按当前显示器工作区恢复。
- 状态图标列应为 `System.StorageProviderUIStatus`，不是“可用性状态”文字列；需要WinRT提供方展示与权威CFAPI状态，不能强写其BLOB合成值。
- Windows Search禁用可令volatile Commit报 `0x80070422`；只能在批准范围受控启动并核对实际索引规则，不自动开启全盘/业务索引。
- Explorer导航过程中成功HRESULT仍可能尚无当前view；应等待下一次采样，不能传空vtable，不用recover掩盖。
- 同步箭头/进度必须来自真实未确认传输或修改；未知普通项、失败/pending不得刷绿，失败详情继续从真实任务和日志查。

### 旧WebDAV入口、局域网或非Windows通路

以下排查只适用于原有WebDAV路径，不适用于上述Windows个人CFAPI。EasyShare不映射固定盘符：局域网服务默认 `\\127.0.0.1@19080\DavWWWRoot`；非Windows云空间保留个人19082、共享19083服务。双击打不开或显示为空时，按顺序检查：

1. 确认正在运行的是最新的 `easyshare.exe` 和配套的 `easyshare-core.exe`，且 `core.log` 出现 WebDAV ready；空间盘还需要已登录（`desktop.log` 有 `space mount: N 个空间已挂载`）。
2. 确认端口在监听（共享盘 19080 恒应监听；19082/19083 仅登录后）：

   ```powershell
   Get-NetTCPConnection -LocalPort 19080,19082,19083 -State Listen
   ```

3. 确认 Windows WebClient 服务正在运行（解析 WebDAV UNC 必需）：

   ```powershell
   Get-Service WebClient | Format-List Name,Status,StartType
   ```

4. 确认 UNC 可直接访问（无需输入凭据即应列出目录）：

   ```powershell
   Get-ChildItem '\\127.0.0.1@19080\DavWWWRoot'
   ```

5. 仍不行时，用 `SHParseDisplayName` 确认 Shell 能解析该 UNC，详见迭代记录 [`iterations/2026-07-20-thispc-namespace-no-drive-letter.md`](iterations/2026-07-20-thispc-namespace-no-drive-letter.md)。

当前实现仅监听 127.0.0.1 且无认证，不会弹出凭据框。Windows WebClient 会自动剥离 `DavWWWRoot` 前缀（访问 `...\DavWWWRoot\test.txt` 实际请求 `/test.txt`），因此 WebDAV 服务用 `Prefix: "/"` 即可；手工测试时不要自己再加 `/DavWWWRoot`，否则会因路径多套一层返回 409。

## 3. `19079 bind` / 端口被占用

旧日志可能出现：

```text
listen tcp 127.0.0.1:19079: bind: Only one usage of each socket address...
```

新版 Core 会识别同一配置的现有实例并退出重复进程。仍出现时：

```powershell
Get-NetTCPConnection -LocalPort 19079 -ErrorAction SilentlyContinue |
  Select-Object LocalAddress,LocalPort,State,OwningProcess

Get-Process -Id <OwningProcess> |
  Select-Object Id,ProcessName,Path,StartTime
```

- 如果是 EasyShare Core：只启动 `easyshare.exe`，不要手动再运行 Core。
- 如果是其他程序：修改配置中的 API Port，或结束冲突程序后重试。
- 不要连接身份校验失败的未知本地服务；健康检查必须同时匹配 Device ID 和 HMAC proof。

## 4. UI 显示 `core unavailable` 或连接被拒绝

1. 查看 `core.log` 是否有配置错误、监听错误或 panic。
2. 查看 `core-process.log` 是否有启动阶段错误。
3. 确认两个 EXE 位于同一目录：

   ```text
   build/bin/easyshare.exe
   build/bin/easyshare-core.exe
   ```

4. 如果刚点击“退出全部服务”，这是预期的 Core 终止；前端应停在安全退出页且不继续轮询。如果持续出现新错误，检查 `useEasyShare.ts` 的退出状态机。

## 5. 「此电脑」入口显示描述句或错误名称

症状：入口磁贴显示「双击进入 EasyShare 网盘」「双击进入局域网共享」这类描述句，而不是干净的名称「EasyShare 网盘」「EasyShare 共享」。

根因：CLSID 下残留的 `LocalizedString`（或 `System.Category`）会覆盖默认值成为资源管理器显示名。这些是早期实验留下的值，当前代码并不设置，但旧机器上可能残留。

检查：

```powershell
$k = Get-Item 'HKCU:\Software\Classes\CLSID\{E5A1F2B3-C4D5-6E7F-8A9B-0C1D2E3F4A5B}'
$k.GetValue('LocalizedString')   # 非空即为元凶
$k.GetValue('System.Category')
$k.GetValue('')                  # 期望显示的干净名称
```

修复：重启 EasyShare 即可——注册命名空间时 `clearStaleDisplayOverrides` 会删除 `LocalizedString`、`System.Category`、`TileInfo`、`System.ItemTypeText` 这些会劫持显示名的旧值。也可手工删除后重启 Explorer：

```powershell
$base = 'HKCU:\Software\Classes\CLSID\{E5A1F2B3-C4D5-6E7F-8A9B-0C1D2E3F4A5B}'
Remove-ItemProperty -Path $base -Name LocalizedString,System.Category -ErrorAction SilentlyContinue
Stop-Process -Name explorer -Force; Start-Sleep 2; Start-Process explorer
```

注意：Explorer 对命名空间元数据缓存很顽固，改注册表后必须重启 `explorer` 才刷新，仅 `SHChangeNotify` 往往不够。`InfoTip` 只作鼠标悬停提示，不影响显示名，可保留描述句。

## 6. 设备无法互相发现

- 两台设备应位于同一可信局域网。
- Windows 防火墙专用网络需要允许 UDP `9527` 和 TCP `9528`。v0.2.0 起安装器会询问「放行防火墙」（提权一次，按程序放行 `easyshare-core.exe`，规则名 `EasyShare Core`）；装的时候点了「否」的机器在这里手动补。
- 检查企业网络是否禁用广播或客户端互访。
- `core.log` 中确认 discovery 和 receiver 没有立即退出。
- 默认发现窗口按七秒内出现对端验收。

## 7. 文件传输失败

排查顺序：

1. 接收目录是否存在并可写。
2. TCP `9528` 是否被防火墙拦截。
3. 发送文件是否在发起后被移动、删除或锁定。
4. 磁盘空间是否足够。
5. `core.log`、任务状态和对端日志是否记录同一时间的错误。

当前传输面向可信 LAN，不要在不可信网络中发送敏感文件。

### 7.1 任务中心打开了错误的接收目录

1. 在设置页重新选择接收目录并点击“保存设置”，不能只在目录选择器中选中后直接离开。
2. Windows 可只读取配置中的目录字段进行核对（不要发送完整 `config.json`，其中包含 API Token）：

   ```powershell
   (Get-Content "$env:LOCALAPPDATA\EasyShare\config.json" -Raw | ConvertFrom-Json).receiveDir
   ```

3. 最新版本会在每次点击“打开接收文件夹”时重新加载持久化配置，无需重启客户端；如果仍打开旧目录，先确认正在运行的是最新构建。
4. 配置损坏或目录无法打开时，查看 `desktop.log` 中的 `open receive folder` 错误；重新选择一个存在且可访问的目录后保存。

## 8. 构建失败或 EXE 无法覆盖

Windows 会锁定正在运行的可执行文件。先在 UI 点击“退出全部服务”，再关闭窗口，然后检查：

```powershell
Get-Process | Where-Object ProcessName -Like 'easyshare*'
```

确认无进程后重新运行：

```powershell
powershell -ExecutionPolicy Bypass -File scripts/build.ps1
```

本机此前 `go test -race` 因 PE 导入符号报 `0xc0000139`。2026-12-05 已通过显式 external linker 解决，并实际跑过 task/API/desktop/App 四包。命令、检测器负对照和作用域见本文「NPS 隔离试点、新装与真实任务准备」。该结果不替代全仓 race 或真实 Windows 集成验收。

## 9. macOS 构建报重复 `AppDelegate`

典型错误：

```text
duplicate symbol '_OBJC_METACLASS_$_AppDelegate'
duplicate symbol '_OBJC_CLASS_$_AppDelegate'
ld: 2 duplicate symbols
clang: error: linker command failed with exit code 1
```

根因不是 Xcode Command Line Tools 未安装，也不是 Go 1.26 本身。Wails v2.13.0 的 macOS 后端和 `getlantern/systray` v1.2.2 的 Darwin 实现都定义全局 Objective-C 类 `AppDelegate`；后者还会设置 `NSApp.delegate` 并启动自己的事件循环。二者进入同一桌面二进制后必然冲突。

当前实现中 systray 只允许进入 Windows 构建，macOS 使用 `internal/desktopapp/tray_native_darwin.m` 创建 `NSStatusItem`。在 Mac 仓库根目录检查：

```bash
go list -deps . | grep getlantern/systray
# 预期无输出

bash scripts/build-mac.sh
lipo -info build/bin/easyshare-core
# universal 构建应同时包含 x86_64 与 arm64
```

若第一条命令仍输出 systray，先确认已拉取 2026-07-23 的平台托盘拆分，并检查是否有新的无构建标签 Go 文件再次导入该库。不要使用 `-Wl,-multiply_defined,suppress`、覆盖 `NSApp.delegate` 或让托盘 bridge 调用 `[NSApp run]`：这些绕过方式即使链接成功，也会破坏 Wails 窗口与退出生命周期。

Wails 生成绑定时出现以下消息通常不是失败：

```text
Not found: time.Time
```

它在成功的 Windows 构建中也会出现。应继续向下查看最终的 `Done` 或真正的 Go/Vite/clang `ERROR`；本次构建中止点是后面的 `duplicate symbol`。

完整 macOS 构建、Finder 挂载与菜单栏排障见 [`macos-port.md`](macos-port.md)。

## 10. 网盘在线预览失败

先区分“列表能力提示”和“实际预览元数据”：S3 `ListObjects` 不一定返回可靠的 `Content-Type`，列表只用于低成本显示入口；打开预览时 Core 会通过 `HeadObject` 校正。如果列表显示“预览”但打开失败，检查 `core.log` 中的 `cloud preview`/`preview head` 错误，并核对对象实际 `Content-Type` 与大小。

图片/PDF 内容 URL 返回 `401 preview_ticket_invalid` 时，表示五分钟票据已过期、参数被篡改或 Core API Token 已轮换。关闭预览后重新打开以获取新票据，不要缓存旧 URL，也**不能把长期 API Token 拼入 URL**。WebView 的 `<img>`/`<iframe>` 请求无法像 Wails API 调用一样附加 Bearer Header，这正是使用短期 HMAC 票据的原因。

常见格式行为：

- SVG 被拒绝是安全设计。SVG 可包含脚本、外链和其他主动内容，应下载后由系统应用打开。
- 文本只预览前 1 MiB 且必须为 UTF-8；其他编码降级为“不支持”，不会猜测编码或通过 HTML 渲染。
- Windows 的 `mime.TypeByExtension` 可能受注册表和第三方软件影响，代码必须保留内置扩展名回退，并以 `HeadObject` 结果作为实际预览校正。

PDF 空白时按以下顺序排查：

1. 从预览描述中复制临时内容 URL，立即请求并确认不是 401/415。
2. 检查响应是否为 `Content-Type: application/pdf`、`Content-Disposition: inline`，且 `Content-Length` 与对象大小一致。
3. 确认 URL 指向 `127.0.0.1` 的 Core 端口，而不是 Wails 页面相对地址或 RustFS 管理地址。
4. 检查当前 WebView2/PDF 查看器是否可用；先用小型标准 PDF 排除文件损坏。
5. 不要通过关闭认证、延长长期 Token 或把对象存储凭据暴露给前端来绕过问题。

Go 导出方法或结构体字段变化后若前端报 `TS2305`/`TS2339`，执行：

```powershell
wails generate module
npm --prefix frontend run build
```

并确认 `frontend/src/types/core.ts`、`frontend/src/services/core.ts` 与 `frontend/wailsjs/go/` 同步更新。

## 11. Cloudreve 对标研究与上游源码核验

研究上游项目时，`git clone --depth 1` 可能因网络代理、TLS 连接或 GitHub 链路重置而反复失败。不要因此改用来源不明的转载文章，也不要只记录会变化的 `master`。

推荐流程：

1. 通过 GitHub API 确认默认分支和当前 commit SHA。
2. 使用 `/git/trees/{sha}?recursive=1` 获取该固定提交的源码树。
3. 通过 raw 内容地址按固定 SHA 下载关键源码文件。
4. 在迭代文档中记录 commit SHA、提交标题和研究日期。
5. 用官方产品文档确认用户行为，再用源码确认内部边界。

对标记录必须区分四种状态：

- 上游已经实现；
- EasyShare 已经实现；
- EasyShare 建议做独立原型；
- EasyShare 后续路线。

例如 Cloudreve 桌面客户端支持 Windows Cloud Files API，并不代表 EasyShare 当前已具备占位文件和按需下载。EasyShare 当前入口仍是 Shell NameSpace + WebDAV；CfAPI 只作为经过验收后才可能迁移的独立原型。

若官方概念文档与源码命名不同，以固定 commit 源码确认数据关系，以文档解释用户语义。涉及 File/Entity、Upload Session、事件续传和任务状态时，不能只凭 README 功能列表推断架构。

## 12. Python 文档处理任务异常

### 12.1 任务一直停在 `queued`

1. 必须在 `knowledge/` 目录以单个 Uvicorn worker 启动：`uvicorn app.main:app --workers 1`。
2. 检查 FastAPI lifespan 是否执行、`JOB_WORKERS` 是否大于 0。
3. 查看 `GET /health` 的 `jobs` 计数和 `GET /jobs/{jobId}` 的 `stage/error_message`。
4. 当前 SQLite + 线程池只支持单进程；不要启动多个 Uvicorn worker 共享 `jobs.db` 和 JSON 向量库。

### 12.2 Office 文件失败或 PDF 提示 OCR

- 确认文件扩展名与真实格式一致，并安装 `python-docx`、`openpyxl`、`python-pptx`、`pypdf`。
- `.docx/.xlsx/.pptx` 是 ZIP/OOXML 容器，不是旧版 `.doc/.xls/.ppt`。文件头为 `D0 CF 11 E0 A1 B1 1A E1` 时，内容属于旧版 OLE Office 二进制格式；请用 Word/WPS 打开后“另存为”现代格式，不能只改扩展名。
- OOXML 核心成员分别为 DOCX 的 `word/document.xml`、XLSX 的 `xl/workbook.xml`、PPTX 的 `ppt/presentation.xml`。若任务提示实际类型与扩展名不一致，按实际类型修正文件名，或重新另存为目标格式。
- 损坏 Office 文件会显式失败，不会把 ZIP/XML 二进制内容当文本，也不再直接暴露 `File is not a zip file` 等第三方库错误。
- 当前 PDF 只支持文本层；扫描 PDF/图片需等待 PaddleOCR 阶段，出现 OCR 提示属于预期保护。
### 12.3 任务失败但查询命中了新版本

`manifest.json` 是完成标志。当前实现会在 manifest 写入失败时恢复该 `file_id` 的旧索引，并对同一文件加进程内锁，避免并发版本互相覆盖。若仍出现不一致：

1. 查询任务是否确实为 `completed`；
2. 检查 `derived/{fileId}/{versionId}/manifest.json` 是否存在；
3. 检查 `VECTOR_STORE_PATH` 是否被多个进程共享；
4. 对失败任务使用 `/jobs/{jobId}/retry`，不要直接修改 SQLite。

### 12.4 测试时出现 `__pycache__` 或 SQLite 文件冲突

并发测试时设置 `PYTHONDONTWRITEBYTECODE=1`，并为每个进程使用独立的 `JOB_STORE_PATH`、`VECTOR_STORE_PATH`。语法检查使用 `compile(source, filename, "exec")`，不要并发运行 `compileall` 写同一个 `__pycache__`。
### 12.5 黄金语料测试失败

先单独运行：

```powershell
$env:PYTHONDONTWRITEBYTECODE = '1'
knowledge/.venv/Scripts/python.exe -m pytest knowledge/tests/golden -q
```

- 结构、来源位置或 Markdown 断言变化时，先判断是解析回归还是有意变更，不要直接放宽断言。
- PPTX 标题不能用 `shape is slide.shapes.title` 判断；`python-pptx` 可能返回不同代理对象，应比较 `shape_id`。
- 需要人工查看时运行 `knowledge/scripts/build_golden_corpus.py`，生成文件位于已忽略的 `knowledge/tests/golden/generated/`，不得提交这些二进制文件。
- 修改生成器后必须同步审查 `cases.json`，并保留“两次生成后结构语义一致”的测试。

### 12.6 真实 RustFS 测试无法启动

真实测试必须显式设置 `EASYSHARE_RUSTFS_INTEGRATION=1` 以及 endpoint、access key、secret key、bucket。测试不会创建 bucket；`HeadBucket` 失败时先检查 bucket 是否存在和凭据是否与 `deploy/rustfs/.env` 一致，排障输出中不要打印 secret key。

Docker Desktop 进程存在但出现以下错误时：

```text
request returned Internal Server Error ... /v1.24/info
```

检查 `wsl.exe -l -v`。若 `docker-desktop` 是 `Stopped`，执行：

```powershell
wsl.exe -d docker-desktop -e sh -lc 'echo ready'
docker version
```

只有 `docker version` 同时显示 Client 和 Server，且 `docker compose ... ps` 显示 RustFS healthy，才运行：

```powershell
knowledge/.venv/Scripts/python.exe -m pytest knowledge/tests/integration -q -m integration
```

集成测试使用 UUID 隔离源对象，并只精确清理该源对象及三个派生产物；不要改成删除整个 `integration/` 或 `derived/` 前缀。

### 12.7 Local Lab 无法上传或无法访问

`/lab` 是 Python 文档管线的本地开发测试工具，不是 EasyShare 客户端功能，也没有生产认证、多租户隔离或 RBAC。

1. 必须从 `knowledge/` 目录启动，并只监听回环地址：

   ```powershell
   .\.venv\Scripts\python.exe -m uvicorn app.main:app --host 127.0.0.1 --port 8000 --workers 1
   ```

2. FastAPI 使用 `UploadFile` 需要 `python-multipart`。若启动时报 multipart 依赖错误，重新安装 `knowledge/requirements.txt`。
3. `LOCAL_LAB_ENABLED=false` 时 `/lab` 和 `/lab/api/*` 返回 `404`；非回环来源返回 `403`。禁止为了测试改成监听 `0.0.0.0`。
4. 当前 `JobRunner` 是进程内执行器，只支持单个 Uvicorn worker。多个 worker 会各自启动执行线程并共享 SQLite/JSON 存储，可能导致重复执行或状态冲突。
5. 上传出现 `SignatureDoesNotMatch` 时，核对 `knowledge/.env` 与 `deploy/rustfs/.env`、当前 RustFS 实例使用的 access key/secret key 是否一致；修改后重启 Python 服务，让 Settings 重新加载。
6. 实验台必须复用正式 `DocumentPipeline`，不要在 `lab` 包里复制解析、清洗或索引逻辑。

### 12.8 入库 502 / 问答 500 的现场处置（2026-09-01 实战收录）

1. **上传/入库报 502，日志见 `InvalidAccessKeyId`**：`knowledge/.env` 的 RustFS 凭据与**实际在跑的容器**漂移（容器重建/换镜像后 .env 不会跟着变，`deploy/rustfs/.env` 也不一定指向本机在用的实例）。以容器真值为准对齐后重启 Python 服务：

   ```powershell
   docker inspect easyshare-rustfs --format '{{range .Config.Env}}{{println .}}{{end}}' | findstr /i "access secret"
   # 把输出的 RUSTFS_ACCESS_KEY / RUSTFS_SECRET_KEY 对齐进 knowledge/.env，再重启 uvicorn
   ```

   注意本机开发栈可能存在多个 RustFS 容器（如 `easyshare-rustfs` 与旧的 `mineru-web-rustfs-1`），认准 9000 端口在监听的那个。

2. **`POST /query` 整体 500，日志见 `429 ... tpm exhausted`**：LLM 供应商分钟级令牌限流，生成阶段异常上抛（检索阶段已成功）。这是 [KI-6](known-issues.md#ki-6llm-供应商限流时-query-整体-500不降级纯检索)（生成失败无降级路径）。现场处置：等 1-2 分钟 TPM 窗口恢复后重试，或换配额更高的 key；根治等 KI-6 修复。

## 13. 在线升级相关

1. **Git Bash 里跑安装包 `/S` 变成了 `S:/`**：MSYS 会把以 `/` 开头的参数当路径转换（`CommandLine` 里可见 `installer.exe S:/`），安装器进入交互模式挂在向导页。用 `MSYS_NO_PATHCONV=1` 前缀或 PowerShell `Start-Process -ArgumentList '/S'` 跑。
2. **发布脚本发出的中文更新说明变问号**：Windows PowerShell 5.1 的 `Invoke-RestMethod` 对字符串 Body 默认按 ISO-8859-1 编码。发送前显式转 UTF-8 字节：`-Body ([System.Text.Encoding]::UTF8.GetBytes($json))` 并带 `charset=utf-8`（`publish-release.ps1` 已修）。
3. **静默升级后开机自启被悄悄打开**：NSIS 静默模式下 `MessageBox MB_YESNO` 返回默认按钮 IDYES。凡是静默安装路径会经过的询问弹窗，必须包 `${IfNot} ${Silent}`。
4. **检查更新一直转圈/报错**：控制面（`config.json` 的 platformBaseUrl）不可达，或 `security.excludes` 白名单没放行 `/easyshare/app/latest`（RuoYi 路由级 checkLogin 不认 `@SaIgnore`，只认白名单；且列表是整体替换，漏带基线条目会连登录都挂）。
5. **下载完成但「重启并更新」不出现**：绿色版/非安装目录运行（注册表 `HKCU\Software\EasyShare\EasyShare\InstallDir` 与 exe 目录不一致）或 macOS——按设计只引导手动安装。
6. **tag 已有 GitHub Release，但客户端仍拿不到新版**：2026-11-23 起必须检查对应平台的 `publish-update` 任务，不只看构建/GitHub Release。缺 `EASYSHARE_RELEASE_USERNAME/PASSWORD`、账号无 superadmin、runner 不能访问控制面或预签名 RustFS 都会在发布阶段报红。修配置后重跑失败任务；详见 [发布首次配置](development.md#在线更新发布首次配置)。本轮只交付代码配置，未设置真实 secrets 或验证生产发布。
7. **正式版本重跑报「已发布资产不一致」或旧 tag 拒绝**：正式正文不可同版本覆盖；相同摘要只回验，不重传。包内版本和 tag 不一致先修三处版本，再打**新**正式 tag；不要删除重打旧 tag。服务端发布接口保持兼容，保护由统一发布器落实。
8. **发布上传成功但匿名回验失败**：发布器检查平台/kind/assetId/大小/摘要，并实际下载核对 SHA256；不能仅以 latest.version 相等判成功。检查匿名白名单、RustFS endpoint 是否为 runner 和员工都可达的地址、对象是否被同名覆盖。排障不要粘贴令牌或完整预签名 URL。

## 14. 插件系统相关（2026-08-31 起）

1. **插件静态资源 404**：`/plugins/{id}/...` 走 Wails AssetServer 的 fallback `Handler`（v2.13 语义：embed FS 返回 `os.ErrNotExist` 的 GET 才转发）。排查顺序：插件是否安装/被禁用（禁用一律 404，不给探测面）→ `plugins.json` 是否有登记 → 目录里文件名大小写（Windows 不敏感但打包自 macOS/Linux 的 zip 可能带不同大小写）。
2. **改了 `easyshare-drive.yml` 的 excludes 后连登录都挂**：Spring 列表属性是整体替换语义，本文件重写了全部基线条目；漏带任何一条基线（如 `/auth/login` 所在的默认链）都会破坏原有放行。升级 platform/ 后按 jar 内 application.yml 重新对照（在线升级一节同坑）。
3. **插件 iframe 里不能用 fetch/XHR 调宿主**：iframe 是 `sandbox="allow-scripts"`（无 `allow-same-origin`，opaque origin），与宿主唯一通道是 postMessage RPC（SDK `assets/sdk/eshare.js`）。`<img src="/clipboard-files/x.png">` 这类同源 subresource 可以正常加载。若未来需要插件直接 fetch，须重新评估安全边界，不要随手加 `allow-same-origin`。
4. **宿主收到插件消息但能力被拒**：能力鉴权在 Go 侧按 manifest `permissions` 快照（`internal/plugin`），前端桥只做转发。新插件忘了在 manifest 声明对应权限、或装的是旧版本包，都会被拒——看返回的 error 文案（会写明需要哪个权限）。
5. **剪切板记录了自己回写的内容**：防回环靠 `selfWrite` 标记（1 秒内同 hash 的更新事件忽略）。若复现，检查是否绕过 `Service.Write` 直接调 Win32 `SetClipboardData`——必须走 `Write`（它会打标记）。
6. **剪切板监听失效（复制无记录）**：`AddClipboardFormatListener` 需要窗口存活；若桌面端被 taskkill 强杀后残留窗口句柄失效（重启即恢复）。另外确认「暂停记录」开关没开（设置在剪切板插件页顶部，暂停时不记录但监听仍在）。
7. **Windows 剪贴板的 32bpp 图片显示成透明黑块**：很多截图 32bpp 但 alpha 通道全 0，`dibToPNG` 已做「全零 alpha 视为不透明」兜底；新增解析路径时别丢这个兜底。
8. **插件包装不上（zip 解压报错）**：安装器有三重上限（解压总量 120MB/文件数 2000/单文件 64MB）与 zip-slip 防护（拒绝绝对路径、`..`、盘符）。用 `scripts/diag/plugin-smoke`（一次性冒烟工具）可本地复现安装链路。
9. **`wails dev` 下插件页白屏/插件中心正常但插件全打不开（生产版正常）**：`wails dev` 的前端由 Vite 提供，Vite 对未知路径回 200（SPA fallback），`/plugins/...` 永远轮不到 AssetServer 的 fallback `Handler`，插件 iframe 加载到的是前端应用本身。修复：`/plugins/`、`/clipboard-files/` 走 AssetServer `Middleware` 前置接管（`internal/desktopapp/run.go` + `internal/desktopapp/app_plugin.go pluginAssetMiddleware`），dev 与生产行为统一。新增宿主静态前缀时记得同样加进 Middleware。
10. **插件页首开历史/待办为空，但触发一次复制事件后数据又出来了**：iframe 桥接竞态——`PluginHost.vue` 原来在 iframe `@load` 才登记 contentWindow，而 `@load` 在插件脚本执行完之后才触发，插件 app.js 初始化即发起的能力调用被 usePlugins 的来源校验静默丢弃（Promise 永不落地）。修复：登记提前到 iframe 元素插入时（contentWindow 是稳定 WindowProxy，导航后身份不变）。SDK（eshare.js）无握手协议，勿在插件里依赖「首帧调用必达」以外的时序假设前先确认宿主登记时机。
11. **安装版启动后侧边栏没有插件入口、插件中心「已安装（0）」而商城正常**：启动竞态——前端在 Go `initPluginSystem` 完成前就调用 `PluginList`，Go 侧 manager 为 nil 时返回**空数组成功**（不是报错），前端「失败重试」不触发，且 pluginsLoaded 锁死后整个会话不再刷新。修复双管齐下：Go 侧 `PluginList` 等 `pluginReady` 闸（3 秒超时兜底，`internal/desktopapp/app_plugin.go`）；前端 `refreshPlugins` 失败退避重试（`usePlugins.ts`）。教训：绑定方法「返回空集合成功」与「报错」在前端语义完全不同，未就绪时应报错或等待，别静默回空。
12. **快捷面板热键"失效"（2026-09-02）**：先看 `desktop.log` 的 `panel: 全局热键 …` 行——Win+V 被占（Windows 剪贴板历史开着必然如此）时旧版静默回退到 Ctrl+Shift+V，用户不知情还按 Win+V。现行回退链：Win+V→Win+Alt+V→Ctrl+Alt+V→Alt+Shift+V，回退会打告警日志，且实际生效热键显示在面板底部脚注（URL `&hk=` 参数下发）。**回退链选键红线**：Ctrl+Shift+V（粘贴为纯文本）/Win+Shift+V（实测被占）/Alt+V（老式 View 菜单加速键）不许进链——全局 RegisterHotKey 是排他的，会把该组合从所有应用手里抢走。
13. **剪切板记录的微信图片全是斜条纹+彩虹色+倾斜（2026-09-02）**：微信以 24bpp DIB 放剪贴板，DIB 每行按 4 字节对齐（行尾 1–3 字节填充），解析若按 `w*3` 紧凑取行则逐行漂移（宽度 825 时每行差 1 字节、累计 14° 斜纹）。修复在 `dibToPNG` 24bpp 分支（`stride := (w*3+3)&^3`），单测 `dib_windows_test.go` 防回退。32bpp 行天然 4 对齐无此坑——当时"截图正常、微信图坏"的分野即此。

## 15. 知识检索评测相关（2026-09-05 起）

1. **HashEmbedder 评测指标莫名 ±0.01 波动**：4096 维字符 trigram 哈希存在碰撞（单对概率约 1/4096，前缀×查询十几对合计约 4%）。任何切块文本增量（如 contextual 摘要前缀）都是碰撞掷骰——实测「前缀与查询共享 trigram 为空，点积却 +0.0714」。对策：该口径只做回归守门（misses 集合比单点小数更可靠），语义结论以 `scripts/eval_retrieval.py --real` 为准；追求哈希口径精确不回退是与随机数搏斗。证据与分析见 `docs/iterations/2026-09-05-contextual-chunking.md` §4。
2. **42 条评测集对真实 embedding 已饱和（全指标 1.000）**：检索质量「有增益」类改动在这把尺子上不可测量，只能证「不回退」。要测增益需先扩充「上下文敏感性」难例（正文不含文档身份即失义的块），方案见 `docs/tasks.md` 收件箱——注意防过拟合，勿为证明某个功能反向造用例。
3. **切块加前缀后评测排名大乱**：前缀若占用正文装箱预算（`effective_size = chunk_size - prefix_len`），切块边界整体漂移，排名变化与内容无关。正确姿势是**先装箱后加前缀**（`app/kb/chunker.py` `_chunk_section`），正文与无前缀时逐字节一致。

## 16. Linux 服务器部署（2026-10-13 于 192.168.1.239 CentOS 7 首次实战收录）

1. **EOL CentOS 7 三连坑**：yum 源（阿里云镜像）还活着，`git` 能装但是 1.8（不支持 `git -C`，deploy.sh/update.sh 直接炸）——用 conda-forge 的 git（Miniforge 装 py311 时顺带）软链 `/usr/local/bin/git` 覆盖；系统无 python3 且 gcc 4.8 编不了新 CPython——Miniforge（清华镜像）单目录装 `/opt/miniforge3`，软链 `python3` 进 PATH，不碰系统。
2. **旧 glibc（<2.28）pip 装包必炸**：新版 numpy/Pillow/lxml/pydantic-core 的 wheel 只发 `manylinux_2_28`，glibc 2.17 的 pip 拿到 sdist 落源码构建，gcc 4.8（`NumPy requires GCC >= 9.3`、Pillow C99 报错）编不动。解法：先钉仍发 `manylinux_2_17` 轮子的版本（numpy 1.26.4 / pydantic 2.9.2 / pydantic-settings 2.6.1 / uvloop 0.19.0 / httptools 0.6.1 / watchfiles 0.21.0 / Pillow 10.4.0 / lxml 5.3.0），再 `-r requirements.txt`——pip 对已满足的依赖不会动它们。**坑中坑**：Pillow/lxml 不在 requirements 里（python-pptx/python-docx 的传递依赖），首轮没报错不代表安全。deploy.sh 已内置 glibc 检测自动钉版。
3. **服务器不通 Docker Hub**（gitee/清华都通，就 registry-1.docker.io 超时）：compose 四镜像在开发机 `docker save | ssh docker load` 局域网直传，1-2GB 走内网很快。
4. **8090 被他人业务占用**（本机裸跑着 `blade-api.jar`，/home/sub-delivery-pack）：控制面宿主端口改 8091，**三处必须同步**——compose 映射 `"8091:8090"`（容器内仍 8090）、知识服务 `.env` 的 `CONTROL_PLANE_URL=http://127.0.0.1:8091`（SSO 回调）、ship-control-plane.ps1 加 `-ControlPort 8091`；安装包烧录地址随之 `http://<IP>:8091`；deploy.sh 生成的「同事使用指引.txt」里的 8090 记得一并 sed。
5. **Git Bash 调 PowerShell 脚本**：`-File scripts\build.ps1` 的反斜杠会被 MSYS 吃掉变成 `scriptsbuild.ps1`，结果是 PowerShell 交互式启动、exit 0 假成功——一律用正斜杠 `-File scripts/build.ps1`。
6. **CentOS 7 systemd 是 219**：单元文件只能用基础指令（本仓的 easyshare-knowledge.service 兼容）；firewalld 未运行时 deploy.sh 防火墙段自动跳过，端口天然放行，验收以「同事网段 curl 200」为准。

## 17. 本地活栈（开发机，2026-10-18 跑全量回归时收录）

1. **本地 PG 卷会落后于 `deploy/ruoyi-db/*.sql`**：症状是 `POST /easyshare/drive/presign-put` 返回「发生未知异常，请联系管理员」，日志里是 `BadSqlGrammarException: relation "es_file_version" does not exist`（`FileVersionService.snapshot` 在覆盖上传时才被调到，所以**新建文件正常、覆盖才炸**——最容易误判成代码回归）。服务器侧不会遇到：`scripts/ship-control-plane.ps1` 每次投递都重放全部 DDL。本地修复：按序把 `deploy/ruoyi-db/easyshare-*.sql` 逐个 `docker exec -i easyshare-ruoyi-pg psql -U ruoyi -d ryvue < 文件` 灌一遍（全部幂等）。
2. **改了 Java 必须重打 fat jar，活栈才吃得到**：`run-ruoyi-admin.ps1` 跑的是 `platform/ruoyi-admin/target/ruoyi-admin.jar`，只 `mvn -pl easyshare-drive install` 不会更新它。要 `cd platform && ./mvnw -o clean package -DskipTests -pl ruoyi-admin -am`（本机实测约 4 分钟），否则测的是旧字节码。
3. **`mvn` 默认用系统 `JAVA_HOME`（本机指 JDK 17）**：编译报「不支持发行版本 21」。行内指定即可：`JAVA_HOME="D:\Develop\java21" mvn -o clean test`。
4. **活栈用例靠环境变量放行**：`EASYSHARE_LIVE_DRIVE=1 EASYSHARE_LIVE_USER_A=… EASYSHARE_LIVE_PASS_A=…`（可选 `EASYSHARE_LIVE_BASE`，默认 `http://127.0.0.1:8090`）。没设就 `t.Skip`——**绿灯不等于跑过**，看 `-v` 里有没有 `--- PASS`。
5. **自清理脚本要覆盖「还原过的行」**：`scripts/diag/recursive-delete-check.mjs` 第一版漏删已还原成 active 的文件，导致「测试数据已清干净」这条断言真红过一次（断言没错，是清理逻辑错）。残留数据会干扰后续活栈用例，写探针脚本时要把清理当断言来测。
## 18. 会议听记实时上屏（2026-10-20 用户实机反馈后收录）

1. **「切到别的页面录音还在，但字幕不再出」→ 推流被 fetch 的文档上下文打死了**：录音会话早就提到了 `meetingSession` 单例（切页不中止采集），但推流当时还走 `fetch('/kapi/meetings/...')`——组件卸载时浏览器会中止属于该文档的请求，于是「录音继续、字幕停在中途」。现在推流只走 Wails 绑定 `MeetingStreamChunk`（不受组件生命周期影响），`/kapi` 只剩整段上传/回放/导出。**排查口诀：录音计时在走、字幕行数不动 = 先看推流通道走的是 fetch 还是绑定。**
2. **「第一句话等半天才出字」有两层原因，别只怪模型**：① 流式模型冷加载本机实测 14~88 秒（取决于磁盘与是否首次下载权重），所以听记页一打开就 `stream/warm`，开录时还会等 `recording=true` 再开始；② 旧断行规则要等句号或 40 字，一句短话在界面上可能几十秒没变化。现在逗号级就落行，并且界面显示「已 N 秒没有新内容」——**这个数字在走但字不出，才是真卡住**。
3. **「推流一断就整场不出字」是旧实现的刻意收摊**：旧代码任何一次推流异常都置 `unavailable` 并清空队列。现在单片 12s 超时失败后先拉 `GET /meetings/{id}/stream/live` 续快照，连续 3 次才降级成 3 秒轮询；降级后**不再尝试推流**（半通不通来回闪状态比稳定兜底更差），录音与离线重跑始终不受影响。
4. **重新转写后发言人名字对不上人**：引擎每次转写都会重新聚类，序号 `0/1/2` 的含义不保证和上次一样；旧实现无脑沿用旧序号上的人工标注，会把「张三」安到别人头上。现在 `apply_voiceprints` 遇到「声纹指向另一人」时以声纹为准（日志里有 `声纹覆盖人工标注（序号已重排）`），没有冲突证据才保留人工标注。同一人被拆成两簇时用发言人卡片的「合并」。
5. **会中快检返回「AI 不可用」先看上游配额**：本机实测上游网关返回 `429 Too Many Requests` / `503 no healthy tenant is available`，重试三次后降级为 `verdict=unavailable`——这是**预期行为**（不抛 500、不影响录音），不是本仓逻辑缺陷。要看真结果，先确认 `knowledge/data/runtime_config.json` 里的 LLM 地址可用。
6. **会中快检在 LLM 挂掉时表现为「连接被关闭」**：上游 503 时 summarizer 按 0.5/1/2/4/8/16s 退避重试，一次快检能拖到 120s+，正好撞上 Core 的 `knowledgeQueryTimeout`（120s），前端拿到的是连接被重置而不是降级结果。修复是三层收口：快检只给 1 次尝试、知识服务侧 25s 硬上限、Core 侧等待收到 20s。**改这几个数值时必须保证「知识服务上限 < Core 等待 < 用户能接受的秒级」**，否则降级结果走不回来。
7. **实时字幕的时间戳看起来「每句话都说了七八秒」**：`_flush` 一度用 `elapsed_seconds()`（此刻总共喂了多少音频）当行时间，于是时间戳落在**断句那一刻**而不是这句话开始处。现在行时间取「这句话第一个字落进来时的采样位置」。排查时对照离线逐字稿的首句起点即可。
8. **`wails build -clean` 会把 `build/bin` 整个清掉**：连刚 `go build` 出来的 `easyshare-core.exe` 一起删，桌面端启动后新 API 全部 404（本次点验实际遇到）。要么不加 `-clean`，要么构建顺序改成「先 wails build、再编 core」。
9. **重启知识服务后实时字幕不再出字、但录音还在**：流式会话只活在知识服务内存里（闲置 30min 回收、进程重启即丢）。前端拿到 `recording=false` 会停止推流、等录音结束后走离线重跑；这不是故障，是设计边界。**点验时每次重启服务都要重新开会话**，否则看到的是上一轮已失效的会话。
10. **Core 的 API 端口会变**：本次点验时 Core 实际监听 `19079`（19080 被占用后顺延）。只按文档默认的 19080 去探活会得到 404 而误判「接口没注册」——用 `Get-NetTCPConnection -State Listen | Where-Object { $_.OwningProcess -eq <core pid> }` 确认实际端口。

## 19. 文件与知识权限闭环（2026-11-23）

1. **网盘授权了但知识旧文档仍不可见**：先确认知识来源是否已可信关联。watcher/lab 文档 ID 与 Java 文件 ID 不是同一域，不能按同名文件或相同用户名认领。网盘文件应显式「加入知识库」；旧受管文档需验证来源、版本与摘要才能迁移，摘要不一致须重新入库，不要手改 owner/visible_depts 伪装放行。
2. **更新知识服务后受管文件访问报 503/权限服务不可用**：先检查控制面是否已部署 `/easyshare/knowledge/acl/access` 与 `/bind`，以及知识配置的控制面地址/存储 bucket 是否一致。新知识服务在 ACL 不可用时拒绝受管内容；不应把故障修成按旧 owner 快照共享。升级顺序是控制面→知识服务→桌面端；仅更新桌面端不会补齐服务端鉴权。
3. **仅查看账号看得到但不能下载原件**：这是四档角色的预期行为。阅读页依 `can_download` 展示下载按钮，后台每次仍验 download 门槛；仅查看内容尚未入库时共享页会说明暂无阅读入口。截图/复制可读内容与此前已下载文件不在本次保护承诺内。
4. **成员搜索找不到账号/部门**：候选不是全公司目录，须是同共享空间的有效账号/部门。空间外或停用主体不能新授权，也不能靠手工 PUT ID 绕过；旧失效行可以原样保留或移除。自己的用户行只读，整组保存不发送自己，服务端保留现有行；移除其他所有行后空数组仍可保存。
5. **入库报版本冲突**：列表里的预期版本在入库前已变化，刷新网盘后重试。源正文在入队前冻结，处理与原件读取不会因后续改名/覆盖偷偷换成另一个版本；不要省略版本来掩盖冲突。
6. **组件复用后旧测试仍找 `.role-form select` 报 undefined**：成员卡已从全员下拉改为文件级候选搜索，回归应经公开搜索/添加/保存控件验证行为，不应恢复不受控全员枚举来迎合旧选择器。

## 20. 权限撤销与状态变化（2026-11-25）

1. **升级后权限读取正常，保存却报错**：先确认新控制面上线前执行了 `deploy/ruoyi-db/easyshare-permission-hardening.sql`。授权互斥行与审计表缺失时写入按失败处理；不要删除审计调用来掩盖迁移遗漏。锁冲突提示刷新重试时，检查是否有组织/权限长事务，不要把 NOWAIT 改为无界等待。
2. **网络故障后所有企业入口暂时关闭**：权限查询失败不再等于全开。恢复控制面连接后刷新账号状态；不能把缺字段、空布尔值或异常按 true 兼容。企业模式也不再把同名本地管理员档案或旧本地令牌当备用身份。
3. **共享增量收到 DRIVE_SYNC_RESET_REQUIRED**：丢弃共享缓存与旧游标，重新全量列举。文件 ACL 变化并不总产生文件内容日志，只合并增量无法正确撤权。个人增量发生日志缺口/非法游标同样要求重建，不保存失败响应中的水位。
4. **退出弹层仍能点到按钮或 Tab 进入旧内容**：v-if 删除不会再更新旧 VNode 的绑定属性，应在离场钩子立即设置 inert。可频繁反向的确认框/抽屉复用同一节点，业务关闭不能等待动画结束。
5. **千行任务在更新时掉帧**：只把 width 改为 transform 不够，需检查未变化的行是否仍整体重绘/渲染。本轮复用任务对象与 VNode、保留首屏并延迟屏外渲染后，长列表实测 p95 从约 50ms 降至约 10ms；仍有 120ms 的单帧尖峰，详见迭代证据。不要用全局 will-change、永久图层提升或砍掉键盘访问换结果。
6. **Go race 测试退出 0xc0000139**：2026-11-25 记录的是测试开始前的加载失败。2026-12-05 已定位 PE 导入符号并通过 external linker 跑过四个真实项目包，原始错误与故意竞态负对照保留在 `build/evidence/race-runtime-20261205/diagnosis.md`。普通测试与四包 race 的统计分别保留，不能称为全仓 race 通过。

7. **升级后旧云任务历史不见了，但 LAN 还在**：旧记录没有可验证账号归属，不能按当前登录人认领。新云任务由 Core 根据控制面稳定账号生成 ownerId；清历史对云下载只是隐藏，仍保留应用打开路径的保护记录。该机制不替代 Windows 文件系统权限。
8. **WPS 企业登录仍报验证码/加密挑战**：新入口代理控制面密码认证，不再接受本地密码备用登录；当前未实现额外验证码或加密挑战，不能关闭控制面安全策略来掩盖兼容问题。部署前验证真实认证配置。企业 lab/debug 诊断路由已关闭，404 是边界，不是服务进程未启动。
9. **Wails 构建下载依赖超时**：本轮默认 Go 代理连接超时导致完整构建中断；在当前构建进程临时使用可访问代理补齐既定版本的模块，未改产品依赖版本或机器全局配置。不要据此把普通 Go 测试成功当作桌面/NSIS 已构建成功。
## Hosted CI 原生能力与 Linux 构建

Windows hosted runner 可能缺少 Cloud Files 查询能力，或返回 Shell 属性服务禁用 `0x80070422`。`internal/cfapi/availability_windows.go` · `CheckAvailable` 只读探测并缓存实际支持性，测试只跳过明确不支持；`internal/cfmount/testhelpers_windows_test.go` · `requireCFAPI` 将同一探测用于跨包挂载、同步和缓存回收集成测试。`internal/shellstatus/property_windows.go` · `IsUnavailable` 只接受包内 typed 服务禁用错误。权限、未知错误及伪错误文字必须失败，不应整包跳过。Linux Core 需要 `internal/desktop/process_linux.go` · `configureProcess`，不能只验证 Windows 构建。实际失败及 0.5.4/0.5.5 修复见[发布记录](iterations/2026-12-05-v0.5.3发布.md)。

发布登录返回 HTTP 200 仍可能是业务失败，必须同时检查业务 code。管理员口令文件是留存记录，账号实际密码以控制面数据库为准；先离线 bcrypt 校验候选来源，避免反复请求触发锁定。来源不匹配时取得当前口令或重设授权，验证登录成功后同步 CI Secret。不能为了通过发版恢复初始默认密码或关闭认证。

桌面 EXE 有版本资源，但 Windows `FileVersionInfo.ProductVersion` 仍为空时，检查 `build/windows/info.json` 是否包含 `FileVersion` 字符串。仅有 `ProductVersion` 字符串与固定文件版本不足以通过实际读回；改语言编号也不能修复。本轮补齐 `FileVersion` 后实际通过，并补齐原先为 0.0.0.0 的固定产品版本。桌面程序与 NSIS 两份产物都必须通过 [实际版本校验](../scripts/check-windows-product-version.ps1)，不能只检查 wails.json 或安装包。

## 大目录分页与历史整理（2026-12-10）

1. **只在前端分页仍然慢**：旧 `/objects` 会遍历对象存储并补账整个空间；新目录页直接查询数据库，历史补账按批推进且与正常读取分离。先核对控制面分页能力与 SQL 迁移，不要把旧接口的完整数组切片说成服务端分页。证据：`platform-drive/src/main/java/org/dromara/easyshare/drive/mapper/DriveDirectoryPageSql.java` · `files`。
2. **旧文件整理后无法移动**：核验旧对象存在不代表正文已封存，不能把旧逻辑路径填进 content_path；安全移动会拒绝非 `.content/` 的已发布引用。核验写入独立标记，保留旧正文处理路径。证据：`platform-drive/src/main/java/org/dromara/easyshare/drive/service/DriveDirectoryIndexService.java` · `importObjects`、`platform-drive/src/main/java/org/dromara/easyshare/drive/service/DriveMoveService.java` · `move`。
3. **目录补账或大样本装载耗时异常**：结构守卫不应反复检查只更新正文/版本/索引信息的行；路径范围与索引必须使用一致的排序规则。隔离数据库首次装载应先构造已有数据，再执行迁移及 ANALYZE，另跑结构失败和并发矩阵；把空表上的十万行单事务触发器成本混入首屏测试，会误判列表性能。证据：`deploy/ruoyi-db/easyshare-directory-pagination.sql` · `es_file_directory_update_guard`。
4. **排序同值时翻页重复或漏项**：名称、大小和时间均须用稳定 fileId 做二级游标；Unicode 小写排序值由数据库返回，不能在另一个语言环境重算。查询、账号或空间版本不同直接重置，不继续拼接旧结果。证据：`platform-drive/src/main/java/org/dromara/easyshare/drive/service/DriveDirectoryPageService.java` · `readCursor`。
5. **暂停在“正在整理历史文件”或整理后出现旧路径**：未完成与失败状态不能当空目录；领取失败不推进检查点，空间版本变化回滚本批并重列。旧控制面兼容标记会显示“兼容模式”，其完整列举成本仍存在。证据：`platform-drive/src/main/java/org/dromara/easyshare/drive/service/DriveDirectoryIndexService.java` · `advance`。

## 协同原生工作区（2026-12-10）

1. **部门/项目入口落进个人盘**：原生状态、打开和缓存操作必须传稳定空间 ID；未知/重复身份拒绝，不套用个人别名。空间显示名只重标，不能决定本地根。证据：`internal/desktopapp/native_workspace_windows.go` · `nativeWorkspacePlans`。
2. **只读根可新增本地文件**：目录只读属性不拦截所有本地新增，执行适配器必须拒绝上传、创建目录、移动、删除和还原；保留本地字节并明确不会上传。证据：`internal/desktopapp/native_workspace_client_windows.go` · `guard`。
3. **管理员等短账号 ID 无法挂载**：控制面 Long 在 JS 安全范围内是数字、雪花 ID 是字符串；账号身份解析须兼容两种格式并保留精度，不能跳过身份核对。证据：`internal/account/permission.go` · `UnmarshalJSON`。
4. **登出/撤权或菜单收尾卡住**：先取消挂载上下文，再等扫描；关闭菜单和内核句柄时不持扫描互斥。旧空会话与旧生命周期不能取消后来登录，撤入口不等于注销持久根。证据：`internal/desktopapp/native_workspace_windows.go` · `stopNativeWorkspaces`、`close`。
5. **改名后覆盖另一台电脑的新对象**：移动须携带已观察的 fileId/版本，失败不退回路径接口；没有原生确认记录的扫描删除不能按路径重删。证据：`internal/desktopapp/native_workspace_client_windows.go` · `MoveTracked`、`Delete`。
6. **切到其它空间后找不到撤权副本**：保留提醒独立于当前选择，动作按原空间打开本人已有目录，切账号清除旧提醒；已下载字节不会被远程撤回。证据：`internal/desktopapp/native_workspace_windows.go` · `notifyNativeWorkspaceRetained`、`openNativeWorkspace`。

## 成员投递与统一登录（2026-12-08）

1. **知识票据有效却连到旧服务器**：仅核对登录和用户名不足以发现服务迁移；状态读取和对账必须共用控制面已登记地址规则。未登记地址的兼容不能覆盖已登记地址。证据：`internal/desktopapp/app_knowledge_session.go` · `knowledgeTargetChanged`。
2. **成员下载完成却打不开所在位置**：成员下载由桌面成员服务保存，不属于普通 Core 任务路径授权。前端传投递 ID，使用 `internal/desktopapp/app_delivery.go` · `MemberOpenLocal` 核验当前账号、本机记录与已保存路径。
3. **收件通知不能弹出或 COM 激活失败**：Wails Startup 在普通 goroutine 运行，直接调用 InitializeNotifications 没有线程归属保证。Windows 初始化、激活器注册与推送必须归属同一常驻 MTA 线程；go-toast 2.0.3 的 S_FALSE 只能在正文发送前继续一次，不能同时启用 PowerShell 回退造成重复声音。证据：`internal/desktopapp/member_notifications_windows.go` · `startMemberToastThread`。
4. **头像能识别拖入，快速松手却没有投递**：浏览器外部拖放依赖异步 dragover 确认。Windows 成员入口使用同步 IDropTarget/CF_HDROP，界面渲染确认后才启用对应命中区，不等待 JS 决定系统效果。原生对象按 COM 引用计数管理，回调地址只查表，不还原 Go 堆指针。证据：`internal/desktopapp/member_drop_windows.go` · `memberOleDrop`、`releaseMemberOleTarget`。
5. **透明子窗口 CreateWindowExW 报参数不正确**：缺少现代 Windows 兼容清单时会禁用分层子窗口；Windows 10/11 程序和原生测试均须嵌入相同兼容声明。不要靠修改系统兼容设置或改父窗口补救。独立外部链接的测试 EXE 在本机还需 `-w`；已链接 PE 不能用资源改写掩盖链接问题。
6. **原生收件夹具一直等不到第二个文件**：私有活栈保留旧记录，重复文件名可能匹配前次收件人的投递。每次使用唯一名称，并核验当前投递 ID、接收成员及正文摘要。
7. **管理空间页重复请求或成员目录报缺 tenant 列**：Vue 的原生 search 标签须在实际和预览 Vite 中识别为原生元素，提交函数命名避免与标签冲突。系统目录查询须匹配本项目实际单组织部署 schema，不能猜测上游表字段；仍由控制面验证超级管理员权限。
8. **运行中的 JAR 阻止重新打包**：只核验并停止本任务私有 JVM 后重打包，不能按进程名终止用户的其它 Java 服务；重启后核验实际嵌入 Mapper 字节并重跑真实目录查询。
