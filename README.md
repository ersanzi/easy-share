<div align="center">

<img src="docs/assets/banner.svg" alt="EasyShare —— 局域网秒传 · 私有云盘 · AI 知识库" width="680"/>

**把「传文件、存文件、找文件」装进公司自己的服务器。**

Windows 10/11 · macOS · 全套私有化部署 · 数据不出内网

</div>

**最新正式版：[v0.5.9](https://github.com/ersanzi/easy-share/releases/tag/v0.5.9)**。提供 Windows 安装包与 macOS 双架构安装包，本版强化传输可靠性、大批量目录处理并完成工程结构整理；两个平台的在线更新和实际下载摘要均已核验。

**当前工作区升级（尚未发布）**：多选上传、保留目录和空目录的批量下载、云任务暂停/取消、逐项结果与失败重试已接通；任务改用增量日志，删除/移动按所选文件身份和版本保护。按本轮用户要求跳过测试，编译与静态检查的范围见[迭代记录](docs/iterations/2026-12-09-drive-workflows.md)。[五类竞品对标](docs/drive-competitors-2026-12.md)记录实际差距与后续优先级。

**第二轮：企业内网优先传输**。上传、分片、下载、原生区间读取和成员投递共用内网优先的字节链路，内网失效时回退默认入口；图片/PDF 预览由桌面进程取数。部署方配置员工可达的 HTTPS 存储入口，员工无需选择地址或端口。源码与本地核验、服务端启用方式见[第二轮记录](docs/iterations/2026-12-09-private-network-transfers.md)。

**第三轮：下载断点续传**。云盘暂停、断网和重启后可核验片段继续下载，内网正文断流后保留续传条件切默认入口；校验完成并重新确认版本、权限与账号后才落位。本机隔离核验已通过，源码尚未发布，范围及构建记录见[第三轮记录](docs/iterations/2026-12-09-resumable-downloads.md)。

**第四轮：大目录分页与列表性能**。网盘列表按当前目录每页展示 100 项，检索与排序由控制面执行；移动目标逐层读取，历史对象按批整理，权限与迟到响应仍受保护。配套 SQL 和控制面需先升级，旧控制面保留兼容读取；源码与隔离核验范围见[第四轮记录](docs/iterations/2026-12-10-paged-directory-listing.md)。

**第五轮：部门/项目原生工作区与同步**。Windows 公司、部门与项目空间各用独立原生根，复用条件写回；只读执行层拒绝云端写入，权限变化保留本机内容，并可从跨空间提醒打开原副本。源码与本地构建已完成，已同步双仓 dev 并通过 CI，尚未安装或发布，边界与证据见[第五轮记录](docs/iterations/2026-12-10-native-collaboration-workspaces.md)。

---

## ✨ 它有什么

不用公网、不用注册账号：一台公司里的服务器，每人电脑装一个客户端。

**文件，像本地一样快**

- 🔌 **局域网秒传** —— 同网段自动发现设备，拖拽即发，文件夹自动打包，接收方可另存或拒绝
- **公司协同网盘** —— 公司资料、部门文档、项目团队与个人草稿分开组织；同部门自动加入，项目按成员或部门邀请，文件操作、历史与回收站各自隔离。后台可以调整员工部门、成员角色和空间容量，权限刷新保留当前菜单。开通与升级见[公司协同网盘说明](docs/company-collaboration.md)
- **紧凑文件工作区** —— 窄窗口自动收起空间栏，支持目录前进/后退、快捷搜索与列表/网格浏览；记住手动布局，收藏与最近包含嵌套文件，全选只作用于可见结果。界面与本地验收见[网盘便捷改版](docs/iterations/2026-12-08-compact-drive.md)
- **成员定向收发** —— 选择文件或网盘文件发送给成员，Windows 快捷头像环支持拖放投递；首次按发送人选择自动下载或检查后下载，保存目录、声音与通知可调整，独立历史显示双方与结果。知识沿用客户端账号，管理后台按概览、成员、空间、权限、知识与 AI、治理分区。Windows 真实拖放、首次接收和后续自动下载已验收，配套服务已升级；macOS 真机、物理组合手势与多终端仍待验收，微信接入暂缓，见[本轮记录](docs/iterations/2026-12-06-unattended-member-delivery.md)
- 🗂 **个人云盘接入「此电脑」** —— Windows 实验通路使用原生 CFAPI：根目录新建、编辑、粘贴和拖入通过版本条件写回服务器；上传校验后自动回收透明缓存，重新打开时按需读取。macOS 保留既有 Finder/WebDAV 通路
- 🔐 **数据不出内网** —— 文件存在自己的服务器上（RustFS 对象存储），客户端不持有任何存储凭据，每次上传下载都经控制面签发的短期预签名 URL 授权

**Windows 云盘实验边界**：须先部署配套的目录协议和数据库迁移；共享 CFAPI 挂载、删除/改名双向同步及远端更新自动替换已有缓存尚未支持。主窗口共享空间与局域网传输保留。使用、兼容与验收要求见 [Windows 云端主存说明](docs/windows-cloud-primary.md)。这不是正式发版或完整同步盘承诺。

**知识，问一句就有答案**

- 🧠 **文档自动变知识库** —— Word / PDF / Excel / PPT / 扫描件放进共享目录，约 1 分钟解析入库；目录监听持续同步，文件更新答案跟着新
- 💬 **桌面与 WPS 都能问** —— 桌面客户端「知识」页、WPS 里选中段落一键查询；答案附引用出处，点开即看原文。浏览器 `/lab` 仅用于独立部署的本地诊断，企业模式关闭调试入口
- 🛡 **权限跟着组织走** —— 角色／权限组与部门管理范围控制五项能力；授权写入与审计同事务，撤权、停用和权限服务失败均由服务端执行；共享文件有管理／编辑／查看下载／仅查看四档，文件管理员可在网盘管理成员。网盘文件显式加入知识库后，问答与阅读实时检查文件权限，原件下载单独受控（需配套控制面与知识服务升级；公司多账号验收尚未完成；迁移与验证见[企业权限与状态动效](docs/iterations/2026-11-25-企业权限与状态动效.md)）
- 📊 **质量看得见** —— 管理员汇总页与观察期周报展示使用率、盲区和回答质量；本地知识驾驶舱用于独立部署调试

**IT，省心**

- ⚙️ **可核验的部署与恢复** —— Linux 单机方案提供迁移门禁、业务就绪检查、完整备份校验和空目标恢复；企业 HTTPS 与首次恢复演练按部署清单验收
- **复用已有对象存储** —— 同机已有 RustFS 时接入专用桶，EasyShare 不再创建另一套 RustFS；备份只冻结本产品桶，共享存储继续运行。服务器切换与实际验证见[记录](docs/iterations/2026-12-07-复用既有RustFS.md)
- 🚀 **一分钟分发** —— 公司版安装包烧录服务器地址，同事装完即用；后续版本在线自动升级
- 🎛 **状态变化有反馈** —— 弹层、页面、进度和加载状态使用统一节奏，连续操作可打断，遵循系统减少动态效果；千行列表已有可复跑的浏览器性能检查
- 🧩 **插件生态** —— 内置官方插件商城，剪贴板旗舰等插件按需安装
- **Agent 知识接入** —— 现有 MCP 配对通道支持企业知识问答与会议工具，复用桌面登录态和文档权限，答案附结构化引用。插件停用、并发数据写入、升级回滚、载入恢复与生成正文上传 Retry 已加固。异机恢复、宿主、LAN 配对/TLS 与第三方执行隔离仍需完成。正式部署差距见[本轮审查](docs/iterations/2026-12-04-正式使用与Agent平台冲刺.md)

**当前部署验收状态（2026-12-08）**：既有试点已完成三域 TLS、账号与网盘活栈、正文与知识原件、同机空目标恢复和每日完整备份；NPS 公网入口与管理员发布凭据已核验。此前控制面、29 份 SQL manifest 与知识服务升级已完成，共享 RustFS 继续运行，既有记录/正文、空间与投递接口、知识来源、公网入口和 health/monitor 通过。[v0.5.9](https://github.com/ersanzi/easy-share/releases/tag/v0.5.9) 客户端的 Windows/macOS 构建、各自在线更新与 rolling latest 均成功，实际下载确认 GitHub 与更新源的安装包大小/SHA256 相同，实际产品版本与 macOS 双架构通过；双仓 dev/master 已同步，发行标签保留在已验证提交。本次 Java/Python 性能与权限优化需独立升级服务器后生效，本机安装版未替换。员工名单、真实模型、旧 TLS 客户端兼容性、原生多终端、异机备份/恢复、证书续期和正式使用条件仍待完成。见[本次发行记录](docs/iterations/2026-12-08-v0.5.9-release.md)、[部署进度与证据](docs/iterations/2026-12-04-NPS部署与管理员模型配置.md)和[公网开通记录](docs/iterations/2026-12-05-公网入口开通.md)。

<div align="center">
<img src="docs/assets/workbench.png" alt="EasyShare 工作台" width="680"/>
<br><sub>工作台：系统状态、设备、任务与共享空间，统一在一个入口</sub>
</div>

**工程整顿（2026-12-08）**：首轮优化已提交双仓 `dev`，桥接真正净删 244 行；万文件千事件增量合并实测约 411 倍，万片段稀有词检索约 287 倍。桌面实现、原生桥和测试现集中在 `internal/desktopapp`，根目录保留启动入口和工程配置；Wails 绑定同步为 `desktopapp.App`。LAN 提交/取消/同名保护、任务耐久性、Range 和回收站权限已加固。局部倍率不代表全系统提速，安装版、企业部署与多终端另行验收。技术取舍与实测边界见[工程审视](docs/engineering-review.md)、[首轮验证](docs/iterations/2026-12-08-engineering-rebuild.md)和[目录整理记录](docs/iterations/2026-12-08-desktop-layout.md)。

<div align="center">
<img src="docs/assets/knowledge-qa.png" alt="知识问答：答案附引用来源" width="680"/>
<br><sub>知识问答：向私有知识库提问，回答附引用来源，点开即看原文</sub>
</div>

## ⚙️ 它是怎么工作的

<img src="docs/assets/architecture.svg" alt="EasyShare 架构：客户端 · 控制面 · 对象存储 · 知识服务" width="880"/>

四个组件，各司其职：

| 组件 | 技术 | 职责 |
| --- | --- | --- |
| 桌面客户端 | Go（Core 后台进程）+ Vue 3 | 文件传输、系统集成（此电脑 / 托盘 / 悬浮窗）、插件宿主、知识网关 |
| 控制面 | Java（RuoYi-Vue-Plus 6.0） | 账号与登录、空间配额、文件身份、在线升级、插件商城、服务发现 |
| 对象存储 | RustFS（S3 兼容，自托管） | 文件与知识库产物的唯一存储，客户端凭短期预签名直传 |
| 知识服务 | Python（FastAPI） | 解析 → 清洗 → 切块 → 检索 → 生成全管线，WPS 加载项托管，MCP 接入 |

客户端只预知控制面一个地址，其余一切登录后自动下发；同一账号令牌通行桌面端与知识服务（SSO 单点登录）。

## 🚀 快速上手

**👨‍💼 同事（使用）**

拿到公司安装包 → 下一步装完 → 用分配的账号登录 → 完事。日常怎么用看[《同事上手指南》](docs/company-desktop-guide.md)（复制正文即可发群）。

<div align="center">
<img src="docs/assets/first-run.png" alt="EasyShare 首启登录页" width="300"/>
<br><sub>首启即见：品牌、账号入口与你公司的服务器地址——私有部署，开箱即用</sub>
</div>

**🛠 IT（部署）**

一台 2C4G 起步的内网 Linux 服务器：

```bash
git clone https://gitee.com/liilaifeng/easy-share.git /opt/easyshare/repo
sudo bash /opt/easyshare/repo/deploy/server-linux/deploy.sh \
  --root /opt/easyshare \
  --public-url https://drive.example.com \
  --knowledge-url https://knowledge.example.com \
  --s3-url https://objects.example.com
```

以上是占位域名，需替换为企业可达且客户端信任证书的地址，并准备 TLS 代理。初始化基础设施后仍需投递控制面、完成就绪检查和恢复演练，再分发同批客户端。完整顺序见[部署日 Checklist](deploy/server-linux/DEPLOY-CHECKLIST.md)。恢复约束见[企业试点可靠性与可用性](docs/iterations/2026-11-25-企业试点可靠性与可用性.md)，当前独立试点的实测与未完成项见[NPS 部署记录](docs/iterations/2026-12-04-NPS部署与管理员模型配置.md)。

**💻 开发者（构建）**

```powershell
# 依赖：Go 1.25+ / Node.js / Wails CLI 2.14 / NSIS 3.x（打安装包时需要）
go install github.com/wailsapp/wails/v2/cmd/wails@v2.14.0
go mod download
npm ci --prefix frontend

# 桌面端开发模式
go build -o build/bin/easyshare-core.exe ./cmd/core
wails dev

# 全量流水线：Go 测试 + 前端测试 + 构建 + NSIS 安装包
powershell -ExecutionPolicy Bypass -File scripts/build.ps1
```

环境细节、服务端联调、macOS 构建、CI 与版本约定见[**开发手册**](docs/development.md)；代码结构与改动入口见[架构文档](docs/architecture.md)。

**正式发版**：三处版本与 `vX.Y.Z` tag 一致 → CI 构建 → 自动发布到控制面在线更新源；预发布 tag 不进入普通用户更新。首次需配置发布账号 secrets 和 runner 可达的控制面/RustFS，详见[在线更新发布配置](docs/development.md#在线更新发布首次配置)。客户端仍从控制面检查，不依赖 GitHub 下载；对应平台发布任务成功才表示在线更新已上线。

## 📚 文档导航

| 我想… | 去哪 |
| --- | --- |
| 了解架构、端口、API 事实 | [docs/architecture.md](docs/architecture.md) |
| 看进度、路线、迭代记录 | [docs/progress.md](docs/progress.md)（唯一真相源） |
| 部署到公司服务器 | [deploy/server-linux/DEPLOY-CHECKLIST.md](deploy/server-linux/DEPLOY-CHECKLIST.md) |
| 部署知识服务 / WPS 插件（Windows 服务器） | [docs/company-rollout-guide.md](docs/company-rollout-guide.md) |
| 搭开发环境、跑构建 | [docs/development.md](docs/development.md) |
| 理解知识平台的设计与边界 | [docs/knowledge-platform.md](docs/knowledge-platform.md) |
| macOS 支持与构建 | [docs/macos-port.md](docs/macos-port.md) |
| 排障 | [docs/troubleshooting.md](docs/troubleshooting.md) |

## 📌 当前状态

**当前源码版本 v0.5.2**：桌面文件产品阶段 0–2 与云端 MVP 已落地。本轮补齐安全文件发布、稳定身份的历史版本、任务恢复、知识更新、默认授权与审计，以及 Linux 部署和备份恢复门禁，并完善重试与管理界面。公司真实环境的迁移、恢复演练、多账号及负载验收仍待执行；本地构建通过不等于已生产部署。路线图与迭代记录见 [docs/progress.md](docs/progress.md)。
