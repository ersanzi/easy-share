# EasyShare 统一登录、管理体验与成员文件投递

## 用户问题

客户端已登录，知识服务仍要求再次登录。管理界面缺少明确的操作顺序，用户难以找到成员、权限、服务与文件设置。文件分发还需要在发送、通知和接收之间来回操作。

## 目标

- 客户端会话有效时，知识服务自动衔接账号；服务地址变化和会话刷新不会要求用户重输知识密码。
- 管理入口按用户任务组织，首页说明当前情况和下一步，常用操作可直接到达。
- 登录成员可以定向发送文件，服务端校验发送人与接收人的身份和权限。
- 首次收到某成员的文件时选择自动下载或检查后下载，后续按已保存的选择执行。
- 收到文件有声音和通知，下载完成可以打开所在目录，保存位置与接收方式可以修改。
- 客户端提供独立收发历史，显示谁发送、谁接收、文件和结果。
- 桌宠与快捷拖拽共用成员投递流程；快捷键可调整，原生入口按实际平台验证。

## 工作顺序与验收

1. 调查与基线。读取现有会话、管理、传输和桌宠实现，保存界面基线与外部参考。
2. 统一登录。先建立可复现的失败用例，再修复会话所有权与恢复路径。
3. 成员投递。先确定身份、文件授权、投递状态与接收偏好的数据结构，再打通服务端和客户端。
4. 管理与客户端界面。整理导航与说明，接通成员选择、接收确认、提醒、设置和历史。
5. 原生快捷入口。比较桌宠投递和文件快捷投递，复用同一发送能力。
6. 整体验收。运行相关回归、四层检查和生产构建，检查实际界面与原生入口，记录环境限制。

每段必须先通过对应检查再进入依赖它的下一段。自动化结果、截图与原生行为分别记录。

## 设计决策

1. 用户与任务：Windows/macOS 团队成员在桌面完成定向收发；管理员在 1360×920 主视口管理成员、文件权限与公司知识能力。
2. 主角与主动作：管理首页先展示待处理事项与服务状态，主操作是完善团队设置；收发页主操作是选择文件并投递给成员，首次接收按发送人选择方式。
3. 基线与偏离：沿用网盘产品的明确分区、列表与详情；将服务和模型从账号页移到独立「知识与 AI」页，避免管理员在长页内找设置。
4. 方向：紧凑工作区、清楚的任务名称、状态旁直接操作。概览、成员、空间、权限、知识与 AI、治理各自承担明确任务。
5. 字体、色彩与主视觉：沿用系统字体和 WPS KD token，正文常规字重、标题中等字重；品牌蓝仅表示主操作与选中，头像环和文件列表用代码绘制。
6. 动效与状态：沿用现有可打断动效与减少动态效果；覆盖加载、空目录、无接收成员、首次接收、发送中、失败重试与完成后打开位置。

投递正文采用发送时的不可变版本引用；创建投递与权限修改共享事务保护，源文件清理核对投递活引用。个人文件仅为指定接收人授予该投递下载能力；共享文件继续逐请求校验现有文件下载权限。历史只展示文件和双方身份，不暴露对象键或签名 URL。接收偏好在控制面按接收人/发送人保存；本机目录、声音和快捷键独立持久化。

Filee 的公开 README 明确支持 Ctrl（macOS Option）拖拽触发指针处圆环；它是 MIT 文件转换器。Cloudreve 为 GPL-3.0，仅参考功能和信息组织，采用 EasyShare 自己的实现与 token。研究证据保存到本轮参考记录。

## 兼容与迁移

现有账号、云盘文件授权和局域网传输继续由各自领域管理。新增设置提供旧配置默认值；新增 API 同步 Go、Wails、TypeScript 与架构文档。正式部署、数据删除、提交推送和发版另需对应授权。

## 证据与决策记录

基线提交为 `848b4d13b8d5fe998ddc14087cbca7585c5040b0`。开工时已有未跟踪目录 `build/.go-cache-conflictprobe/`，不改动该目录。

[决策记录](2026-12-06-member-delivery-decisions.tsv) 按实际工作追加，完成记录将在验证后补全。

## 完成记录

Windows 功能实现、隔离验收与完整本地构建已完成。以下历史检查点保留当时失败与恢复过程，最终结论和部署顺序见本记录末尾。

## 2026-12-07 接续执行

用户在 RustFS 切换完成后要求继续本任务。继承已有知识统一连接改动和成员投递 SQL/Java 数据骨架；RustFS 外部存储与其它工作区改动保留，后续验证复用已有对象存储。

完成条件是实际客户端单次登录即可进入知识，普通成员可完成文件投递、首次接收选择、提醒与保存，设置/历史可读回，原生快捷入口共用同一投递能力。权限拒绝、重复请求、断线恢复和接收目录冲突必须通过对应检查。

1. 先核验已继承的知识会话恢复，补齐失败路径与实际界面检查。
2. 比较投递正文的独立复制与不可变引用方案，确定唯一状态所有者、授权与保留规则，再实现共享契约。
3. 将后端、客户端状态和界面分配给独立文件所有者，服务/类型契约先完成，共享样式由一个所有者维护。
4. 原生快捷入口先验证文件来源与快捷键冲突，再接入投递；窗口隐藏、退出与再次启动分别验证。
5. 执行相关回归、完整构建与实际客户端验收，检查截图与收发流程，最后审阅本轮证据。

本机 pstack 配置使用 gpt-6.1-sol/max，跨厂商复核池没有其它厂商模型；跳过跨厂商判断，不把同厂商代理审阅描述为跨厂商复审。没有 todo 工具，工作顺序继续由本迭代文档和现有决策记录维护。

## 2026-12-07 验收检查点

工作仍在进行中，未声明整项目标完成。桌面工具报告用户按下物理 Escape 停止 Computer Use；已停止电脑输入并关闭本任务原生验收进程。后续先继续不依赖桌面输入的工作，不能自动重新启动电脑操作。

- 真实成员活栈通过：本任务独立控制面、PostgreSQL、Redis、RustFS 之间的定向上传下载、首次选择、双方历史、摘要核验、同名保护、越权拒绝、撤回及暂停接收。证据为 `internal/delivery/live_test.go` · `TestLiveMemberDelivery`，结果保存在 `build/diag/member-delivery-live/proof.json`。
- 真实知识 SSO 通过：有效客户端票据直接接入开启鉴权的 FastAPI；真实 Core 进程重启、知识票据清空后可恢复受保护的文档读取，没有再次输入口令。证据为 `internal/desktopapp/app_knowledge_live_test.go` · `TestLiveKnowledgeSSOSurvivesCoreRestart`，结果保存在 `build/diag/member-delivery-live/knowledge-proof.json`。
- Vue 操作验收通过：管理分区、收发方向及关键词查询、成员投递反馈、网盘文件直投、首次选择与下载提醒、设置保存/刷新读回/失败重试、900×800 窗口。证据为 `scripts/diag/check-member-delivery-ui.mjs` · `capture`，截图与报告在 `build/diag/member-delivery-ui/acceptance/`。该环境使用隔离 Wails 替身，不能替代安装版。
- 已补下载读流停滞取消、自动断线重试、Windows 独占移动落盘、终态合并、首次默认偏好只补缺失项、自动下载再次校验接收方式、云端文件持久发送队列，以及原生拖动的身份与成员快照。
- Java 控制面已完成新契约的 clean test 与打包；Go 针对性回归及前端类型/构建通过。最终四层汇总、文档同步、完整生产流水线仍待执行。
- 原生圆环可显示。桌面工具不允许跨窗口拖动；已增加仅在测试中使用的 Shell IDataObject 来源窗口，但用户在操作前停止 Computer Use，真实 OS 文件拖放尚未通过，不能把显示成功或手势单测当作完整原生验收。macOS 编译与真机仍未验证。
- Filee/Cloudreve 参考证据已有本地留档，参考总结和最终完成记录待补。没有实现微信、飞书或企业微信的进程注入与聊天监听。
- 独立视觉评审派发被宿主模型配置拒绝（`Unknown model gpt-6-astra-cc-format`）；本轮截图由主代理自查，未完成独立评审。

测试凭据仅在任务私有临时目录中。企业部署、原有 RustFS 改动与其它未提交工作保留；本轮没有提交、推送、发版或安装。

## 2026-12-07 验收接续补充

用户明确允许恢复电脑操作，范围仅限隔离测试窗口。随后桌面工具再次报告物理 Escape 停止操作，已停止电脑输入并关闭本任务原生验收进程；该目标继续保留为进行中。

- 成员目录已增加姓名/账号联合查询、状态筛选和分页。真实部署基线没有 `sys_user.tenant_id`，查询改为匹配本项目单组织部署的系统表；认证和超级管理员校验仍由控制面执行。`internal/account/admin_directory_live_test.go` · `TestLiveAdminUserDirectory` 已通过真实 PostgreSQL 查询、分页、字符串身份与非管理员拒绝，证据在 `build/diag/member-delivery-live/admin-directory-proof.json`。
- 管理区的 `<search>` 被 Vue 错误解析为同名函数组件，导致空间页重复发请求。已将处理函数命名为 `submitSearch`，并在两个 Vite 配置中将该原生标签列为自定义元素。前端全量 238 个用例通过；最新浏览器操作检查无页面错误，证据在 `build/diag/member-delivery-ui/final/`。该浏览器环境仍是隔离 Wails 替身。
- Java clean test 与最新可运行 JAR 打包通过。打包前必须先核验并停止本任务 JVM，运行中的 JAR 会阻止 Spring Boot 重打包重命名。已核验实际嵌入的成员目录 Mapper 与最新编译字节一致；控制面重启后真实目录验收通过。
- Windows 保留端口区间使旧隔离端口不能绑定，本任务控制面改用 36091、知识服务改用 36102；没有修改系统保留区间或企业生产端口。
- 原生测试夹具保持产品的顶层 WebView2，使用普通应用窗口标记供桌面工具独立选择。来源控件由同一 WebView 绘制，启动真实 Shell IDataObject 和 OLE 拖放。已观察到真实鼠标事件和 OLE 启动；本轮拖放返回效果 0，未产生投递记录，因此不声称原生投递通过。测试夹具不证明 Ctrl 手势、首次收件弹窗、声音或系统通知。
- 最新知识 SSO 活栈重跑报告“无法连接知识服务器”，尽管独立知识端口仍在监听。原有成功证据仍保留，但新的失败需要定位后重跑，不能沿用旧结果宣称最新验证通过。

本轮尚未完成原生投递、真实 Wails 收件提醒、macOS 真机、聊天文件监听和最终生产构建；目标未完成，未提交或推送。

## 2026-12-08 Windows 验收与范围调整

用户再次明确恢复电脑操作，仅限本任务隔离测试窗口。本轮只操作私有测试程序，没有操作用户安装版。用户同时明确微信文件接入太难可先不做：本轮暂缓聊天注入/监听，后续接入必须允许用户自选微信存储目录。

- 知识地址遗留已修复。状态读取与对账共同核对控制面已登记地址，旧地址即使还持有效 SSO 票据也会迁移；真实服务验证旧地址迁移、Core 重启和知识票据清空后恢复受保护文档读取。证据：`internal/desktopapp/app_knowledge_session_test.go` · `TestKnowledgeStatusMigratesValidSessionToRegisteredServer`、`internal/desktopapp/app_knowledge_live_test.go` · `TestLiveKnowledgeSSOSurvivesCoreRestart`；结果在 `build/diag/member-delivery-live/knowledge-proof.json`。
- 成员文件打开改为按投递 ID 定位当前账号的已保存文件，真实上传/下载/摘要校验和换号、任意路径拒绝均通过。证据：`internal/desktopapp/app_delivery_live_test.go` · `TestLiveMemberLocalFileIdentity`；结果在 `build/diag/member-delivery-live/local-file-proof.json`。
- 真实 Wails 窗口展示首次接收选择；保存自动下载偏好后，第二个文件无需再次选择即保存，两份正文核验通过。历史页与右下角完成提醒实际可见。证据：`internal/desktopapp/member_receive_native_test.go` · `TestNativeMemberReceiveWindow`；结果在 `build/diag/member-delivery-live/native-receive-proof.json`。
- Windows 通知中心实际保留两份收件与两份完成通知，收件使用 IM 声音，完成静音；没有修改系统通知设置，也没有声称实际听到了声音。结果在 `build/diag/member-delivery-live/native-notification-proof.json`。Wails Startup 是普通 goroutine，通知初始化与推送已固定在同一常驻 MTA 线程；退出后不接受新推送。
- 快速松手时浏览器外部拖放未形成 drop，现改为同步 OLE 接收。头像渲染确认后启用对应命中区，取消、分页、换号、续期和撤权均会拒绝旧目标。Windows 兼容清单启用子窗口透明能力；COM 原生头与 Go 状态分开保存，避免回调把整数地址还原为 Go 堆指针。实际 OLE 效果为 copy，真实指定成员投递、下载和 SHA256 一致。带 race/checkptr 的原生窗口同样通过。证据：`internal/desktopapp/member_quicksend_native_test.go` · `TestNativeMemberRingFileDrop`、`internal/desktopapp/member_drop_windows_test.go` · `TestMemberNativeTargetRejectsStaleIdentity`；结果在 `build/diag/member-delivery-live/native-proof.json`，检测版本日志在 `build/diag/member-delivery-native-ring-race-safe.log`。
- 原生测试程序需要与产品相同的 Windows 清单。外部链接的独立测试 EXE 还需 `-w`，否则本机旧 MinGW 的调试节使程序不能启动；不能把这条推广为普通 go test 的要求。测试清单资源由 `scripts/diag/prepare-member-native-manifest.py` · `main` 生成，临时资源在编译完成后按摘要核验移除，不改写已经链接的 PE。
- 最新 Vue 操作检查生成 10 张截图，无页面错误；补齐刷新/关闭图标按钮与辅助文字样式，保留表格标题和提示的可访问性。截图在 `build/diag/member-delivery-ui/complete/`，此环境使用独立 Wails 替身；原生收件与投递另有真实窗口证据。

本轮 Windows 实现与上述验收已完成；最终全仓回归、安装包与文档闸门执行后追加汇总。macOS 编译/真机、完整物理 Ctrl 手势及企业安装部署未执行。未提交、推送或发布，原有 RustFS 与其它工作区改动保留。

## 最终汇总（2026-12-08）

| 层级 | 实测 | 结果与边界 |
| --- | --- | --- |
| Go 全仓 | 30 个有测试包 | scripts/build.ps1 中实际执行，通过 |
| Go race | 五包 191 通过、18 跳过 | 无竞态报告；Windows 显式 external linker |
| 原生投递 | 1 个真实窗口端到端用例 | 检测版本包含 race/checkptr；实际 OLE copy、指定成员、下载及 SHA256 一致 |
| 原生收件 | 1 个真实 Wails 用例、2 份文件 | 首次保存选择，第二份自动接收，两份内容核验通过 |
| Windows 通知 | 4 条 | 2 条收件声音配置、2 条完成静音；实际听感未观察 |
| 前端 | 31 文件、239 用例 | 类型、构建、设计 token 守卫通过 |
| Java | clean test 520 用例 | 0 failures/errors/skipped；可运行 JAR 已构建并经真实控制面验证 |
| Python | 343 通过、1 跳过、1 排除 | 知识服务代码未再修改，沿用本轮实际运行结果 |
| 界面操作 | 10 张截图 | 0 页面错误；真实 Vue + 隔离 Wails 替身，原生证据另列 |
| 文档 | 286 条证据引用 | 自检与全目录检查通过 |
| 完整构建 | Core、桌面 EXE、NSIS | scripts/build.ps1 退出 0；桌面/安装包实际产品版本 0.5.6；真实 PE 清单核验通过 |

构建及验收汇总：`build/diag/member-delivery-verification-summary.json`。完整构建日志：`build/diag/member-delivery-production-complete.log`。安装包：`build/bin/EasyShare-amd64-installer.exe`。桌面与安装包的 SHA256 分别为 `92d00da2d0a8465484e3150ee232e2263d7c86593f23ceda7f386813747d902c`、`70ff4265ae33f85c3b630df531fde0f5d0b315627c01117bf5a4b6ac293bb279`。这次沿用工作区版本 0.5.6，未替换已有正式发行物。

隔离控制面、知识服务、Vite 与三只独立容器已停止；数据卷、原始证据、下载样本和其它用户改动保留。测试应用自己的通知历史与激活登记已清理，没有改用户安装版或产品通知登记。清理证据在 `build/diag/member-delivery-live/cleanup-proof.json` 和 `notification-cleanup-proof.json`。

### 企业部署顺序

本轮未执行企业部署或安装切换。服务器先备份数据库、应用 `deploy/ruoyi-db/easyshare-member-delivery.sql`，再更新 `platform/ruoyi-admin/target/ruoyi-admin.jar`；使用现有公司配置与对象存储，并确认已登记的知识服务地址。最后安装新的客户端构建。桌面安装包单独更新不能补齐服务器投递接口与数据库表。

正式发布前仍需 macOS 编译/真机、完整物理组合键以及公司真实多终端验收。微信文件接入遵从用户最新范围调整，本轮暂缓；后续必须支持自定义存储目录。独立评审此前被宿主模型配置拒绝，本轮界面为主代理截图自查。未提交、推送、发版或安装。
