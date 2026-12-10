# EasyShare 开发手册

## 1. 首次准备

```powershell
go version
node --version
npm --version

# Wails 版本与项目保持一致
go install github.com/wailsapp/wails/v2/cmd/wails@v2.14.0

# NSIS 3.x（构建安装包需要）
winget install NSIS.NSIS

go mod download
npm ci --prefix frontend
```

项目 `go.mod` 当前声明 Go 1.25。升级 Go、Wails、Vue 或 Vite 时，应单独作为一次依赖迭代并执行完整验收。

Windows 本地完整构建与 CI 共用 `scripts/check-windows-product-version.ps1`，实际读取桌面 EXE 和 NSIS 安装包的产品/文件版本及固定数值产品版本。修改 `build/windows/info.json` 后必须重建再执行该脚本，配置版本一致不能替代真实 PE 资源校验。

## 2. 日常开发

### 目录与开发入口

```text
main.go                       嵌入 frontend/dist，调用 desktopapp.Run
internal/desktopapp/           桌面 App、Wails 配置、平台实现和同包测试
  run.go                      窗口配置、绑定、启动与退出事件
internal/desktop/             Core 客户端与子进程管理
cmd/core/main.go               Core 组装入口
internal/api/、task/、drive/…   Core 与共享能力
assets/、plugins/、build/       素材、插件种子、平台构建资源
frontend/                     Vue 源码、前端构建资源与生成绑定
```

Wails 命令仍从仓库根运行，桌面测试按 `./internal/desktopapp` 定位。资源目录保留原址，通过 `assets/embed.go`、`plugins/embed.go` 和 `build/assets_windows.go` / `build/assets_darwin.go` 向桌面包提供 SDK、插件与图标；`frontend/embed.go` 嵌入原生表面共用的 `src/style.css`，生产 UI 由根 `main.go` 嵌入。这样满足 `//go:embed` 不允许跨父目录的规则，无需复制素材或另建资源框架。

桌面入口及桌面包使用 `windows || darwin` 构建约束，Linux 运行 Core 和服务端测试。Linux 后端 CI 保持 `go test -count=1 ./internal/... ./cmd/core/...`，不会为未支持的桌面目标引入空实现；Windows/macOS 的完整 Go 回归仍包含桌面测试。`internal/desktopapp/tray_platform_test.go` · `TestDesktopPackageOnlyTargetsSupportedPlatforms` 使用实际 Go 平台选择规则检查两类目标。

### 启动桌面开发模式

```powershell
# Wails 桌面端需要能在 build/bin 找到 Core
go build -o build/bin/easyshare-core.exe ./cmd/core

$wails = Join-Path (go env GOPATH) 'bin\wails.exe'
& $wails dev
```

### 只调试 Core

```powershell
go run ./cmd/core
```

如果已有 Core 在运行，新 Core 会识别兼容实例并正常退出。需要替换 Core 二进制时，先在 UI 中点击“退出全部服务”。

### 任务日志与开发构建（2026-12-09）

任务持久化现在同时使用 `history.json` 检查点与 `history.json.journal` 增量日志。复制/恢复须停止 Core 后一起保存两份，不能把新检查点配上另一时刻的日志。正常恢复和有序退出生成完整旧格式检查点；回滚旧程序前，先用新版恢复成功并正常退出全部服务、关闭客户端，确认日志为空，再同时替换桌面与 Core。坏检查点、完整坏日志记录和未知 schema 保留原件并报错，不允许下一次写任务覆盖。

本轮用户明确跳过测试；以下命令仅用于开发构建，不能替代正式发布验收：

```powershell
wails generate module
npm --prefix frontend run build
go build -o build/bin/easyshare-core.exe ./cmd/core
wails build -s -skipbindings -m -nosyncgomod -nocolour
mvn -B -ntp -f platform/pom.xml -pl ../platform-drive -am package '-Dmaven.test.skip=true' '-DskipTests=true'
node scripts/diag/check-doc-refs.mjs docs
```

PowerShell 下 Maven 含点的 `-D` 参数使用引号，避免被拆成生命周期参数。新批量移动依赖 `/easyshare/drive/move-selected`，先更新控制面，再替换客户端和 Core；没有数据库 schema 迁移。只构建桌面或继续连接旧 Core 会使新控制与自动批次协议不可用。源码状态和未执行的真实回归见 [本轮记录](iterations/2026-12-09-drive-workflows.md)。

### 企业内网传输入口（2026-12-09）

服务端配置由 `deploy/ruoyi-db/easyshare-drive.yml` 读取：

| 环境变量 | 用途 |
| --- | --- |
| `RUSTFS_ENDPOINT` | 客户端默认入口，可以是企业内网 HTTPS 域名；保留旧客户端能力 |
| `RUSTFS_INTERNAL_ENDPOINT` | 控制面和知识服务访问存储，允许 `http://rustfs:9000` 这类容器地址 |
| `RUSTFS_LAN_ENDPOINT` | 员工可达 HTTPS 入口，如 `https://objects-lan.example.com`；域名在员工网络解析为私有 IP，证书必须可信 |

新安装在 `ops.py init` 增加 `--lan-s3-url`，或用 `RUSTFS_LAN_ENDPOINT` 注入；旧安装在受限的 `control-plane/rustfs.env` 配置后按正常服务更新流程部署。四份 Linux Compose 模板均透传新字段，不新增数据库迁移。新服务先部署，再更新桌面与 Core。客户端自动选择入口，员工不填写 IP、端口或网络模式。

内网 DNS 也可让同一默认 HTTPS 域名在公司解析为私有地址，默认字节入口会直接连接并绕过环境代理。内网入口留空时，仅从服务端内网的字面私有 IP 推导，HTTPS 不降为 HTTP；不推断 Docker 域名。服务端误配可选入口会记录安全日志并保留默认入口；生产初始化工具直接拒绝不合格的内网配置。新客户端连接旧服务时继续使用 `url`，旧客户端忽略 `lanUrl`。

路径、查询串和 Host 参与签名，代理须原样保留；不能签好后把域名换成 IP。云盘正文中途断流由第三轮检查点续传，内网正文故障重连可切默认入口并保留 Range/If-Match；成员收发仍沿用原恢复流程。入口部署前提见[第二轮记录](iterations/2026-12-09-private-network-transfers.md)，断点核验见[第三轮记录](iterations/2026-12-09-resumable-downloads.md)。

### 下载检查点与恢复（2026-12-09）

云盘单文件及批次文件在目标同目录保存任务派生的 `.part` 与 `.part.json`。移动/恢复未完成任务时保留这两份及相应任务历史，不能根据临时文件大小手工改检查点。恢复会重算已确认前缀、截断未确认尾部，并重新核验云端版本和原件权限。暂停保留片段，取消和移除任务清理片段；重启后在传输中心点击「继续下载」。网络连续失败超过三次同样保留进度，等待用户继续。

无需新控制面 API、数据库迁移或配置字段；两份客户端 EXE 同时更新。没有强 ETag 或不支持 Range 的存储会完整读取并匹配前缀，因此该兼容路径仍会传输已接收字节；ETag 的多段上传格式不被当作 MD5。完成前另读实际磁盘 SHA256，服务端 MD5 存在时同时验证；最终授权失败不落位。证据：`internal/drive/download.go` · `OpenDownload`、`internal/task/download.go` · `DownloadCommitted`。

### 协同原生工作区开发（2026-12-10）

Windows 根编排与应用内列表分离，Wails 状态/打开/缓存动作显式传空间；改过 App 导出方法后按绑定级联重生成模型与 service/types。协同根要求控制面账号身份、协同功能、持久目录、上传发布与安全回收能力，缺能力不回退个人盘或 WebDAV；本轮没有专用 SQL。只读属性不代替执行层拒写，原生仍按完整元数据核对，不把 100 项的应用页当完整同步清单。

隔离探针存档为 `build/diag/fifth-round/NativeWorkspaceProbe.go`，报告为 `build/diag/fifth-round/workspace-report.json`；重跑时临时复制到 internal/desktopapp 的 Windows Go 文件，再执行忽略目录下的 workspace-probe 主程序，完成后移除临时入口。它验证实际客户端、身份/权限、生命周期与写回引擎，不注册真实同步根；真实 Explorer、安装切换、公司活栈和 macOS 仍独立验收。收尾不能调用 UnregisterSyncRoot 或清空 cloud-drive/cfapi-state，见[第五轮记录](iterations/2026-12-10-native-collaboration-workspaces.md)。

### 大目录分页开发与升级（2026-12-10）

新控制面通过 `pagedDirectoryListing` 协商目录页；工作区和移动目录选择固定每页 100 项。先按发布清单执行 `easyshare-directory-pagination.sql`，再重编部署控制面，最后同时替换桌面与 Core。该迁移依赖持久目录、上传发布、文件成员与标记；增加 parent_path、旧对象核验标记及扫描状态，并优化目录结构守卫。首次接入历史空间会按批整理，暂停客户端不会丢弃已确认的扫描位置。旧正文路径不会被改写成封存引用。

本地隔离探针在忽略目录 `build/diag/fourth-round/`：SQL provider 用 100,003 行验证六种排序、显式/隐式目录与权限；Java 主程序使用实际 MyBatis Mapper、分页服务和数据库事务；Go 主程序验证新协议与兼容回退；浏览器使用独立万级夹具。它们不进入生产源码或 CI，也不替代公司数据、TLS、双机、客户端安装或完整测试套件验收。详细范围见[第四轮记录](iterations/2026-12-10-paged-directory-listing.md)。

控制面模块的编译仍用前文的 reactor package；部署可执行服务时须重新打包 ruoyi-admin，确认其包含当前 easyshare-drive 模块，不能直接使用旧 target JAR。正常目录页不遍历对象存储，原生挂载和完整目录下载保留各自列举策略。

### 只调试前端

```powershell
npm --prefix frontend run dev
```

纯 Vite 页面没有完整 Wails Go Bridge，涉及 `core.ts` 的功能应在 `wails dev` 中验证。

## 3. 常用测试

### 全部 Go 测试

```powershell
# 干净检出须先生成 main.go 的 frontend/dist 嵌入资源
npm ci --prefix frontend
npm --prefix frontend run build
go test -p 1 ./...
```

本地CFAPI单测使用独立临时根；真实服务器和真实鼠标测试默认关闭。Windows个人云盘的协议、迁移和显式验收参数见 [windows-cloud-primary.md](windows-cloud-primary.md)。

### Windows Go race 检查

本机 Go 1.25 的默认 race 链接在程序启动前报 `0xc0000139`。显式外部链接使用已有 MinGW 同步 API 导入库，不需要更改全局 PATH 或安装软件：

```powershell
$env:CC = 'D:\Develop\mingw64\bin\gcc.exe'
$env:CGO_ENABLED = '1'
go test -race -ldflags=-linkmode=external -p 1 -count=1 ./internal/task ./internal/api ./internal/desktop ./internal/desktopapp
```

环境变量仅对当前终端进程生效。2026-12-05 对当时的四包（桌面测试当时位于根包，现为 internal/desktopapp）实际执行后有 179 个顶层测试通过、12 个 opt-in/权限测试跳过，没有竞态报告；该历史结果不是本次目录迁移或完整仓库的 race 验收。独立安全程序和故意竞态程序分别退出 0 与 66，证明检测器运行，证据在 `build/evidence/race-runtime-20261205/diagnosis.md` 与 `build/evidence/nps-2026-12-04/go-race-final-20261205-summary.json`。独立 `go build` 探针还需要 `-w`，不能把它的调试节限制推广成 `go test` 的必需参数。

### 活栈测试（真实控制面 + PostgreSQL + RustFS）★ **发现契约类缺陷的唯一手段**

`go test ./...` 默认**跳过**活栈用例（未设环境变量即 `Skip`）。它们覆盖「单测永远看不见」的那一层：
真实雪花 ID、真实 JSON 契约、真实对象存储。**本仓 KI-18 ~ KI-26 全部只能在这里暴露**。

覆盖面：`internal/drive`（CAS/分片/回收站/move/单请求重试/**跨用户权限边界**/**配额闸门**）、`internal/account`（空间与配额接口）、
`internal/spacedav`（「此电脑」挂载盘的读写/改名/Range——该包历史上出过 KI-9/12/13 三个高危缺陷，
此前零活栈覆盖）。**新写活栈用例时**：清理一律用 `t.Cleanup` 且要一路走到 `RecyclePurge`
（只 `RemoveAll` 是软删，行会留在回收站——见 KI-25）。

```powershell
# 前置：PG + Redis + RustFS 起好（deploy/ruoyi-db、deploy/rustfs），控制面在 8090
docker ps --format "{{.Names}}	{{.Status}}" | Select-String "ruoyi|rustfs"

$env:EASYSHARE_LIVE_DRIVE='1'
$env:EASYSHARE_LIVE_BASE='http://127.0.0.1:8090'
$env:EASYSHARE_LIVE_USER_A='<专用测试账号>'; $env:EASYSHARE_LIVE_PASS_A='<测试账号口令>'
# 权限用例另外用到两个专用测试账号，凭据由本机安全配置注入，不写进仓库。
# 需要的环境装配（只在首次做一次）：
#   admin 对共享空间 write、test 对共享空间 read、test1 **不授权**
#   test / test1 各开 1 GiB 个人空间、共享空间配容量
# 装配走生产同链路接口（App/account 的 SetPersonalQuota / SetSharedQuota / GrantShared）
go test ./internal/drive/ ./internal/account/ ./internal/spacedav/ -run "TestLive" -count=1 -v
```

> **为什么必须有这一层**：单测里的 `fileId`、`sessionId` 是**自己编的小数字**，
> 而真实控制面签发的是 19 位雪花 ID（超 JS 安全整数、被序列化成字符串）。
> 于是「单测全绿」与「真实可用」之间曾经隔着**六个**缺陷（KI-18…KI-23），
> 其中三个能静默丢数据。判据同样是**看输出里有没有 `--- PASS: TestLive...`**。

### 前端测试与类型构建

```powershell
npm --prefix frontend test
npm --prefix frontend run build
```

### 状态动效浏览器验收

静态守卫不依赖浏览器，涵盖插件、知识实验台、驾驶舱和 WPS 页面：

```powershell
node --test scripts/diag/static-ui-motion.test.mjs
```

实际交互及帧时间脚本使用已安装的 Playwright 与本机 Chromium 浏览器；浏览器和测试包不作为产品运行时依赖。设置 `EASYSHARE_PLAYWRIGHT_MODULE` 为可被 Node require 的 Playwright 模块绝对路径，`EASYSHARE_BROWSER` 为 Chrome/Edge 可执行文件绝对路径；省略后者默认使用已安装的 Chrome。

```powershell
# 终端一：隔离 Wails 替身的真实 Vue 预览，仅监听回环
node frontend/node_modules/vite/bin/vite.js docs/design/oil-ui-redesign/preview `
  --config docs/design/oil-ui-redesign/preview/vite.config.ts --host 127.0.0.1 --port 5178 --strictPort

# 终端二：按本机安装位置设置上述两个环境变量后运行
node scripts/diag/check-motion-browser.mjs build/motion-evidence
node scripts/diag/check-static-ui-motion-browser.mjs
```

第一份脚本验证快速反向、离场 inert、键盘焦点、减少动态效果、窄窗口和千行列表更新/滚动，并输出帧间隔 p50/p95/max、布局次数/耗时及截图。后者覆盖静态 UI 加载/错误/保存/关闭/响应乱序。两者使用隔离接口数据，不访问企业后端，不能替代安装版 WebView2、真实 WPS 宿主、多账号活栈与低配设备验收。性能报告必须同时记录尾部卡顿，不以 p95 掩盖最大帧间隔。

### Java 控制面测试（platform-drive）

```powershell
mvn -B -ntp -f platform/pom.xml -pl ../platform-drive -am clean test `
  -Dmaven.test.skip=false -DskipTests=false
```

> ⚠️ **必须带 `clean`，且必须确认输出里有 `Tests run: N`**。两个坑都踩过：
>
> 1. 上游 RuoYi 父 POM（`platform/pom.xml:78`）设了 `<maven.test.skip>true</maven.test.skip>`，
>    使得 `mvn test` 打印 `Tests are skipped.` 却仍返回 **`BUILD SUCCESS`**——
>    看起来通过，实际一个测试都没编译、没执行。模块 POM 已覆盖为 `false`（KI-8）。
> 2. 不带 `clean` 时**增量构建会给出陈旧结果**：改了源码但结论对不上，
>    对着旧 class 下判断。本轮因此误判过两次。
>
> **判据不是退出码，是 `Tests run: N`。** 任何层看不到具体用例数，都要怀疑它没真跑。

### 工程规模与性能复跑

源码规模用同一脚本比较 Git 基线与工作区，源代码、测试、SQL/脚本支持资产分开统计；不把生成绑定或 skill 副本计作业务删除：

```powershell
node scripts/diag/codebase-health.mjs --ref HEAD --output build/evidence/codebase-before.json
node scripts/diag/codebase-health.mjs --output build/evidence/codebase-after.json
go test ./internal/drive -run '^$' -bench '^BenchmarkApplyChanges(Sequential)?$' -benchmem -benchtime=100ms -count=5
knowledge/.venv/Scripts/python.exe knowledge/scripts/benchmark_retrieval.py --baseline-ref 1c13c10
```

Go 对照在同一个二进制内执行；Python 从指定 Git 提交取得原始实现、核对相同查询结果，独立记录延迟和分配。规模、稀有词/热查询条件和未覆盖的端到端成本必须随倍率报告。具体证据见 [2026-12-08 工程整顿](iterations/2026-12-08-engineering-rebuild.md)。

### Python 知识服务测试

```powershell
cd knowledge
.venv/Scripts/python.exe -m pytest -m "not integration"
```

> 集成测试依赖 RustFS（`-m "not integration"` 排除），需要真实对象存储时单独跑。

### Windows WebClient 真实映射测试

该测试会临时创建一个真实网络驱动器映射，只能使用确认空闲的盘符：

```powershell
Get-PSDrive -Name Y -ErrorAction SilentlyContinue
net use Y:

$env:EASYSHARE_TEST_DRIVE = 'Y:'
go test ./internal/drive -run '^TestWindowsWebClientDigestIntegration$' -count=1 -v
Remove-Item Env:EASYSHARE_TEST_DRIVE

net use Y:
```

测试应自动取消映射；最后一条命令应报告找不到连接。若盘符已有用途，绝对不要运行该测试。

### RustFS 对象存储一致性测试

普通测试不会依赖 Docker。只有本机 RustFS 已启动且明确设置环境变量时，才运行真实 Multipart、预签名下载和 SHA-256 闭环：

```powershell
Set-Location deploy/rustfs
Copy-Item .env.example .env
# 替换 .env 凭证后启动服务，并在 Console 创建测试 bucket
docker compose up -d
```

完整环境变量和测试命令见 [`../deploy/rustfs/README.md`](../deploy/rustfs/README.md)。不要把开发 HTTP 配置用于公网或生产环境。

### 完整生产流水线

```powershell
powershell -ExecutionPolicy Bypass -File scripts/build.ps1
```

该脚本依次执行文档证据引用检查（含检查器自检）、Go 测试、前端测试、前端构建、Core 编译和 Wails production 构建（含 NSIS 安装包）。脚本会自动检测 NSIS 安装路径。产物为 `build/bin/easyshare.exe`、`build/bin/easyshare-core.exe` 和 `build/bin/EasyShare-amd64-installer.exe`。

前端两道闸门藏在本机命令里，不单独列出：`npm test`（vitest）内含设计 token 守卫 `frontend/src/__tests__/designTokens.test.ts`，裸色值、纯灰中性色、文字档掉到 WCAG AA 以下都会在这里变红；`npm run build` 先跑 `vue-tsc --noEmit`，Wails 绑定没同步（TS2305/TS2339）也在这里变红。

文档证据引用的口径是：`docs/` 下凡写成 `文件路径` · `符号` 的证据，文件必须存在、符号必须能在该文件里命中；顺带查链接方括号里是不是空文本（空文字链接渲染出来是看不见的空串，只有图片允许空 alt）。检查器自身的正确性由 `node scripts/diag/check-doc-refs.mjs --self-test` 兜底（注入坏引用与空链接必须被抓到，六类该跳过的必须跳过）。

Windows 正在运行的 EXE 可能被锁定，因此构建前先退出桌面和 Core。

## 4. 按功能定位代码

| 要修改的内容 | 首选入口 | 同步检查 |
| --- | --- | --- |
| Core API | `internal/api/server.go` | `internal/desktop/client.go`、API 测试、架构文档 |
| 启动/退出顺序 | `internal/desktopapp/run.go`、`internal/desktopapp/app.go`、`cmd/core/main.go`、`internal/api/server.go` | `internal/api/drive_lifecycle_test.go`、桌面同包测试、前端退出测试 |
| 网络驱动器 | `internal/drive` | Windows 集成测试、故障排查文档 |
| 配置字段 | `internal/config/config.go` | 验证、默认值、兼容迁移、README |
| 设备发现 | `internal/discovery` | UDP 端口、防火墙、双机验收 |
| 文件传输 | `internal/transfer`、`internal/task` | 路径安全、中断、重名和大文件测试 |
| 对象存储数据面 | internal/cloud/objectstore | RustFS adapter、错误分类、opt-in 一致性测试、ADR-0006 |
| Wails Go 方法 | `internal/desktopapp/app.go` | `frontend/src/services/core.ts`、重新生成 bindings |
| 前端状态流 | `frontend/src/composables/useEasyShare.ts` | composable 测试、Core 退出后禁止轮询 |
| UI/样式 | `frontend/src/components`、`style.css` | 组件测试、窗口尺寸、中文显示 |
| 日志 | `internal/logging`、`internal/desktopapp/app.go`、`cmd/core/main.go` | 敏感信息、轮转、troubleshooting 文档 |
| 安装包 | `build/windows/installer/project.nsi`、`wails.json` info 字段 | 双进程部署、卸载清理、版本号、NSIS PATH |

## 5. 生成文件与禁止事项

- `frontend/wailsjs` 由 Wails 生成；增加或删除 `App` 导出方法后运行 `wails generate module`（或 `wails dev` / `wails build`），不要手改绑定。桌面包迁移后命名空间为 `desktopapp.App`，生成文件位于 `frontend/wailsjs/go/desktopapp`；同步检查 `frontend/src/services/core.ts`、`frontend/src/types/core.ts` 与预览替身。
- `frontend/dist`、`build/bin` 是构建产物，不作为源码维护。
- 不要提交 `%LOCALAPPDATA%\EasyShare\config.json`，其中包含 Token 和密码。
- 不要通过修改 `BasicAuthLevel=2` 来“修复”映射；当前 Digest 认证就是为了兼容默认策略。
- 不要把 HTTP URL 直接传给 `net use`；必须使用 `\\host@port\DavWWWRoot`。
- 不要在 `ShutdownAll` 之后调用 refresh 或其他 Core API。
- 不要让取消映射逻辑删除无法确认归 EasyShare 所有的盘符。

## 6. 提交前检查

1. 更新或新增对应测试。
2. `gofmt` 所有 Go 文件。
3. 运行 `go test ./...`。
4. 运行前端测试和构建。
5. 运行 `node scripts/diag/check-doc-refs.mjs --self-test` 与 `node scripts/diag/check-doc-refs.mjs docs`。
6. **改过 `engine/` 就跑 `python scripts/check_skill_sync.py`**（不一致时加 `--apply` 重新生成副本）。
   `skills/minutes-from-transcript/scripts` 是 `engine/minutecraft` 的复制版（给别人整目录复制走），
   两处并存必然漂移。**这一步按用户要求只在本地做，不进 CI**（2026-10-20）：
   它拦的是「忘了同步副本」，与当次提交的改动质量无关，放进 CI 会在前端/文档都没问题时
   单独变红、把人引向错误方向——实际已经发生过两次。忘记跑不会红，所以改引擎时先跑它。
7. 运行 `scripts/build.ps1`。
8. 涉及 Windows 集成时执行手工验收清单。
9. 更新架构、排障或迭代文档。
10. 检查日志和 diff 中没有 Token、密码、个人文件路径或测试残留映射。

## 7. 发布、CI 与运行数据

### macOS 构建

在 Mac 或 GitHub Actions macOS runner 上：

```bash
bash scripts/build-mac.sh
```

默认产出 universal `.app`/DMG，并用 `lipo` 合成同时包含 arm64 与 x86_64 的 Core：

```text
build/bin/easyshare-core
build/bin/easyshare.app
build/bin/EasyShare.dmg
```

`.github/workflows/build-mac.yml` 两种使用方式：

1. 推送 `v*` tag：自动构建并创建 GitHub Release，发布 `EasyShare.dmg`、`EasyShare.app.zip` 和 `SHA256SUMS.txt`；推送 `master`/PR 不再触发构建；
2. `workflow_dispatch`：Actions 页面手动运行，可选 `darwin/universal`、`darwin/arm64` 或 `darwin/amd64`。

macOS 详细构建与排障见 [`macos-port.md`](macos-port.md)。

### 双仓库推送与版本约定

提交代码后两个远程都要推（GitHub 承载 macOS CI，Gitee 为国内主仓库）：

```bash
git push origin dev
git push github dev
```

版本阶段约定：`test` 仅用于流水线冒烟，`preview` 用于功能仍在完善且尚未完成全部真机验收的公开预览，`beta` 用于主要功能稳定后的扩大测试，`rc` 用于正式版候选。所有带 `-` 的 SemVer 预发布 tag（如 `v0.1.0-preview.1`）自动标记为 GitHub Prerelease，**不发布到普通客户端更新源**。

**正式 tag 是常规发版唯一入口（2026-11-23 起）**：先投递兼容的控制面/SQL → 同步 `internal/version/version.go`、`wails.json`、`frontend/package.json` 三处版本 → 本地验证 → 用户要求时提交并推送双仓库 → 推送对应的 `vX.Y.Z` tag。GitHub Windows/macOS 各自构建成功后，独立 `publish-update` 任务下载**本次 run** 的资产，核验版本/tag/提交/目标控制面/文件 SHA256，再调用 `scripts/publish-release.mjs` 自动发布到 RuoYi。发布后用匿名 latest 和实际下载 SHA256 回验；发布任务成功才表示该平台已进入在线更新源。不再要求每次手动运行发布脚本；单个平台失败不阻塞另一平台，macOS 仍是下载后手动安装。

### 在线更新发布首次配置

GitHub 仓库 Settings → Secrets and variables → Actions：

- **Variable `PLATFORM_URL`**：同一地址用于烘焙客户端和控制面发布，禁止发布到另一个服务器却给用户发原服务器的包。沿用工作流现有公网兜底仅为兼容；正式部署应显式设置真实目标，推荐 HTTPS。
- **Secrets `EASYSHARE_RELEASE_USERNAME` / `EASYSHARE_RELEASE_PASSWORD`**：控制面专用发布账号（现有发布 API 要求 `superadmin`），不要沿用默认 `admin/admin123`，不要在命令、日志或仓库中填写真值。凭据只注入发布步骤，不给构建步骤；不需要向 CI 配置任何 RustFS 静态密钥。
- runner 必须能访问**控制面及预签名 URL 所指向的 RustFS**。GitHub-hosted runner 不能直接访问公司 `192.168.*`；纯内网部署须安排受控的内网发布 runner/可达通路，不能只把 `PLATFORM_URL` 改成内网地址就认为已接通。本轮未配置或验证真实网络与 secrets。

缺凭据、版本不一致、错包、上传失败或匿名回验失败都使发布任务报红；已有 GitHub Release **不代表**控制面发布成功。失败后修配置并重跑失败任务；同版本同平台相同摘要的已发布包只做回验，禁止覆盖不同正文。不要删除重打正式 tag；变更正文须升新版本。补发旧 tag 不得抢占更高版本。

手工发布仅作为隔离部署/故障恢复入口，PowerShell 参数保持兼容，但去掉 localhost/默认口令回退，内部共用 Node 22 发布器与校验：

```powershell
# 先在当前进程安全注入 EASYSHARE_RELEASE_USERNAME/PASSWORD，不在命令里写密码。
powershell -ExecutionPolicy Bypass -File scripts/publish-release.ps1 -PlatformUrl https://<控制面域名> -Version 0.5.3 -Notes "更新说明"
```

本地发布回归（仅 loopback mock，不发布真实资产）：

```bash
node scripts/check-release-version.mjs
node scripts/diag/check-release-pipeline.mjs
node --test scripts/diag/release-version.test.mjs scripts/diag/publish-release.test.mjs
```

证据：`scripts/check-release-version.mjs` · `checkReleaseVersion`；`scripts/check-release-artifact.mjs` · `releaseArtifact`；`scripts/publish-release.mjs` · `publishRelease`。

### CI 触发规则

- `dev` 推送：触发 Knowledge Tests（Python 知识面测试，按 `knowledge/**` 路径过滤）与 Quality Gates（`quality-gates.yml`：文档证据引用 + 设计 token 守卫 + `vue-tsc` 类型检查，不设路径过滤）；桌面构建只在打 `v*` tag 时跑，日常验证靠本地 `scripts/build.ps1`。
- Windows / macOS CI（`build-windows.yml` / `build-mac.yml`）：仅 `v*` tag 推送自动触发，另有手动触发逃生通道；`master` 推送与 PR 不再触发。正式 tag 的 `publish-update` 独立任务自动把本次平台资产发布到控制面；预发布和手动构建不触发该任务。
- Rolling Release（`rolling-release.yml`）：跟随上述 tag 构建跑，双平台对同一 tag 成功后删除重建 `latest` Release；手动触发的构建不重建 latest。注意 tag 触发的 run `head_branch` 是 tag 名，本工作流不能再用 `branches` 过滤，改用 job 级 `if` 判定 `v*` 前缀。

### 服务端联调（控制面栈）

要联调登录与云盘，需先起服务端栈：`docker compose -f deploy/ruoyi-db/compose.yaml up -d`（PostgreSQL + Redis），再按 [`../deploy/ruoyi-db/README.md`](../deploy/ruoyi-db/README.md) 启动 RuoYi admin 与 RustFS。不启动控制面时桌面端可正常使用局域网传输，「知识」页也可连独立部署的知识服务器。只做桌面端/知识服务开发不需要 Java；开发控制面（`platform-drive/`）额外需要 JDK 21、Maven 与 RuoYi 源码工程（`platform/`，已 gitignore，准备步骤见 deploy/ruoyi-db README）。

### 运行数据位置

| 内容 | 默认位置 |
| --- | --- |
| 配置 | `%LOCALAPPDATA%\EasyShare\config.json` |
| 日志 | `%LOCALAPPDATA%\EasyShare\logs` |
| 接收文件 | `%USERPROFILE%\Downloads\EasyShare` |
| WebDAV 共享目录 | `%USERPROFILE%\EasyShare` |

`config.json` 包含 API Token 和 WebDAV 密码，不要提交或直接分享；排查问题时只需提供日志目录中的文件。

