# EasyShare 第二轮：企业内网优先传输

## 用户问题

提交并推送第一轮升级，然后开始第二轮。EasyShare 面向企业私有化部署，客户端与存储服务器在可达内网时，应直接使用内网传输，避免通过公网入口回流。

## 目标

1. 第一轮提交到 `dev` 并推送 Gitee、GitHub，确认两个远端指向同一提交。
2. 控制面为同一对象/上传会话独立签发默认与内网地址，不替换已经签好的 Host，也不下发存储静态凭据。
3. 客户端优先尝试可达的内网入口，内网连接失败自动回退默认入口，内网直连绕过环境代理；保留正常 TLS 校验。
4. 云盘上传、分片上传、下载和原生入口区间读取使用同一地址选择规则，失败重试保持原对象/会话身份。
5. 内网入口由部署配置管理，员工不用设置 IP/端口；容器内部主机名不当成员工可达地址。

## 已确认现状

`DriveProperties.endpoint` 用于签给客户端，`internalEndpoint` 用于控制面对象读写和知识服务取正文，两者已经分开。客户端 `Open`、分片上传和原生 Range 读取仍只接收一个签名地址。SigV4 的 Host 参与签名，签完后改为内网 IP 会失效。真实企业网络还可能存在 VLAN、VPN 或地址重叠，不能只比较 IP 前几段就声称链路可用。

## 设计决策

默认地址维持兼容，内网地址作为附加短期能力；两条地址对应同一已校验对象键和上传字节范围。内网不可用时只切换字节链路，不重新登记上传、不放宽文件权限。明确区分员工可达内网入口与 Docker 服务内部入口。

HTTPS 默认入口的内网路径保持 HTTPS，防止重叠的私有网段或明文入口暴露上传正文；实际拨号只接受非回环私有 IP，保留证书验证。默认存储使用内网 DNS 时也会绕过环境代理。内网 DNS/拨号共用 1.5 秒预算，GET 等响应头最多 5 秒；PUT 继续按无进展和确认余量控制，不用内网短总时限误杀大文件。网络/服务端故障暂避内网 30 秒，403/404 只影响本文件。

字节传输收敛到 `internal/cloud/transport`，云盘与成员投递共享连接池、回退、禁止重定向及正文重放。图片/PDF 改走本机临时票据，按账号和空间授权读取；SVG 文档禁用脚本。搜索“打开”先创建持久下载，首次成功后按账号路径归属打开文件。

## 部署与兼容

`RUSTFS_LAN_ENDPOINT` / `easyshare.drive.lan-endpoint` 是员工可达的 HTTPS 入口，区别于容器 `RUSTFS_INTERNAL_ENDPOINT`。Linux 初始化新增 `--lan-s3-url`，四份 Compose 模板透传新字段。默认入口、内网入口独立签名，Host、端口和路径原样保留。旧客户端忽略 `lanUrl`，新客户端连接旧服务沿用 `url`；数据库和任务日志没有新迁移。

控制面可选入口误配保留默认存储并记录安全日志；部署初始化拒绝不合格配置。内网域名和证书由部署方统一配置，员工不选 IP/端口。新控制面需按正常流程组装、部署，再更新桌面与 Core；本轮只构建网盘模块 JAR，没有安装或升级公司服务器。正式版本仍为 0.5.9，没有发布新 tag。

## 验证与交付

延续用户加速开发的要求，不新增或运行本地测试套件；完成受影响 Go/Java/Windows 构建、文档引用与静态检查，并直接核验签名与实际 HTTP 路由。未执行的公司现场、跨平台和性能验证明确记录。提交推送不代表安装或部署，本轮不擅自升级公司服务器或替换正在运行的客户端。

## 完成记录

第一轮提交 `3a713f40c81d3b0ab0ca73190264b57f73947dce` 已双仓推送。自动回归发现旧持久化断言和移动行锁前的权限竞态，修复 `916ff5e3435fddaa7e9205bd66ea9784743af8ef` 也已双仓推送，Quality Gates 和 Backend regression 均通过；详情见[第一轮记录](2026-12-09-drive-workflows.md)。

第二轮源码完成。Go 受影响包、Core 和 Windows Wails 构建、绑定生成、前端类型/生产构建、Java reactor package（130 份主源码、跳过测试）通过。部署 Python 语法、设计 token、406 条文档引用与空白检查通过；推送后的 CI 随 `dev` 规则运行。

代码提交 `f4cd6a3f5498161af7908731e9104586d3f23f64` 已推送 Gitee/GitHub `dev`，远端哈希一致。[Quality Gates](https://github.com/ersanzi/easy-share/actions/runs/48217959988) 和 [Backend regression](https://github.com/ersanzi/easy-share/actions/runs/48217959968) 全部通过，后者 Go、Java、部署契约三项均成功。本地测试套件未运行，远端自动回归保留开启。

### 本机运行证据

隔离 HTTP 入口在本机可绑定私有网卡上运行，使用合成数据与合成授权响应，没有读取或修改公司文件；探针在 `build/diag/`，未新增仓库测试用例或运行本地测试套件。

| 核验 | 观测结果 |
| --- | --- |
| 正常完整 GET 与 Range | 内网 GET 2 次、默认入口 0 次，正文及区间一致 |
| 内网不可达、403、307、不同对象、证书不可信、HTTPS 降级、响应头停滞、旧单地址协议 | 均获得正确默认正文；不同对象和 TLS 降级不连接内网，重定向目的地与代理未收到能力请求 |
| PUT 失败回退 | 内网 PUT 1 次、默认 PUT 1 次，完整正文一致；授权 1 次、发布确认 1 次 |
| 36 MiB 分片上传 | 内网 PUT 5 次、默认入口 0 次、发布确认 1 次 |
| JVM SigV4 独立复算 | 两入口 GET、PUT、分片、成员投递签名均有效，原始对象路径一致，Host 不同则签名不同 |
| 服务端入口策略 | Docker 名称不自动下发；HTTPS 不降为 HTTP，误配保留默认入口 |

本地结果文件：`build/diag/private-network-route.json`、`build/diag/private-network-signatures.log`。签名复算使用当前编译的 Java 类和本地依赖；Windows 参数文件改用仓库相对路径，避免中文绝对路径的启动器编码问题。

### 代码证据与剩余范围

- `internal/cloud/transport/client.go` · `Open`、`internal/cloud/transport/client.go` · `Put`
- `platform-drive/src/main/java/org/dromara/easyshare/drive/DriveStorage.java` · `presignGetUrlsAt`
- `internal/drive/transfer_routes.go` · `OpenRange`
- `internal/delivery/download.go` · `downloadFileWithIdleTimeout`
- `internal/desktopapp/app_cloud_preview.go` · `serveCloudPreview`

本机隔离核验不是公司服务器联调或性能基准；没有安装切换、跨平台真机、双机和崩溃演练证据。入口建立成功后正文中断，下载仍从头重试；元数据分页、自动备份、Office 协作和原生团队同步根继续按进度路线处理。
