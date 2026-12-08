# AGENTS.md — EasyShare 项目开发指导

> 本文件是项目开发的通用指导，适用于任何参与本项目的人类开发者或 AI 助手。
> 本文只保留**别处没有**的约定与坑；架构事实、构建细节、迭代流程分别以
> [`docs/architecture.md`](docs/architecture.md)、[`docs/development.md`](docs/development.md)、[`docs/version-iteration.md`](docs/version-iteration.md) 为准。
> 最后更新：2026-12-08

## 产品定位与设计哲学

EasyShare 面向公司员工，提供文件收发、部门/项目文档协作与企业知识管理（见 [`docs/knowledge-platform.md`](docs/knowledge-platform.md)）。核心原则：

- **协同优先**：公司资料、部门文档与项目团队是主要工作入口，个人文件用于草稿。修改空间、成员或文件授权流程时，先看 [`docs/company-collaboration.md`](docs/company-collaboration.md)。
- **开箱即用**：用户不应看到端口、密钥、地址等基础设施细节。账号与云盘接入由 RuoYi 控制面统一管理（ADR-0007），客户端不持任何对象存储静态凭据（`internal/cloud/defaults.go` 已删除，存储走控制面签发的短期预签名 URL）。
- **Windows 深度集成**：不仅限于应用内功能，要在资源管理器「此电脑」可见（Shell NameSpace），像 WPS 云盘一样融入系统。
- **macOS 简约视觉**：圆角卡片、毛玻璃、SF 排版风格。不接受 Windows Fluent 原生风，不接受补丁式中间态修复，要求从架构层面解决根因。
- **技术参数自动推断**：不让用户做不理解的技术选择（如 queryMode、fieldKey）。字段命名按角色/用途，不按实现位置。

## 架构与流程速查（详情见权威文档）

- **架构**：Wails 桌面端 + Go Core 双进程（HTTP/WebSocket 127.0.0.1:19080）+ Python 知识服务（FastAPI，独立进程）+ RuoYi 账号控制面（Java，`platform-drive/` 模块，dev 见 `deploy/ruoyi-db/`）。进程图、端口、API 清单、生命周期 → [`docs/architecture.md`](docs/architecture.md)
- **迭代流程**：先在 `docs/progress.md`「进行中」登记主题 → 建 `docs/iterations/YYYY-MM-DD-主题.md` → 实现与验证 → 更新 progress/README → 用户明确要求时才提交推送。模板与 DoD → [`docs/version-iteration.md`](docs/version-iteration.md)
- **原生命令**（`.zcode/commands/`，随仓库版本化）：`/iterate <主题>` 一键完成开工登记（生成迭代文档骨架 + progress.md 挂牌）；`/verify` 跑 Go/Python/前端/Java 四层 + **活栈（真实控制面）**轻量回归（不含 NSIS 全量；活栈需环境齐备，未起则明确标注未跑）。前端那层同时跑设计 token 守卫和文档证据引用检查
- **CI 闸门**：推 `dev` 会触发 `quality-gates.yml`（文档证据引用 + 设计 token 守卫 + `vue-tsc` 类型检查，不设路径过滤）；桌面安装包仍只在 `v*` tag 时构建。**`check_skill_sync.py`（skill 副本 vs engine/ 一致性）不在 CI 里**，改过 `engine/` 后由作者本地跑（见 `docs/development.md` §6）——它拦的是「忘了同步副本」，与当次改动的质量无关，放 CI 会在前端/文档都绿时单独变红、误导排查
- **构建/测试命令**：完整清单 → [`docs/development.md`](docs/development.md)；全量流水线 `powershell -ExecutionPolicy Bypass -File scripts/build.ps1`；Python 侧 `knowledge/.venv/Scripts/python.exe -m pytest -m "not integration"`
- **文档规矩**：`docs/progress.md` 是进度与路线唯一真相源；架构/端口/API 变化必须同步 `architecture.md`；排障经验写入 `troubleshooting.md` 与迭代记录（"省的下次还有问题"）；状态文档里的证据一律写成 `文件路径` · `符号`（不写行号），由 `node scripts/diag/check-doc-refs.mjs docs` 复算——代码改名而文档不动，这条闸门就变红

**注意**：构建前须退出正在运行的 easyshare.exe，否则 Windows 锁定文件报错。

## 代码约定

### Go

- 新增代码使用中文注释
- Entity/Model 放在对应 internal 包，不建独立 module
- API 路由在 `internal/api/server.go`，handler 与 service 分层
- 错误处理：向上 wrap 时附加上下文（`fmt.Errorf("cloud upload: %w", err)`）
- `task.Store` 添加 `persist()` 调用时必须用显式 `mutex.Unlock()` 替代 defer（否则 persist 内部 RLock 死锁）

### 前端（Vue 3 + TypeScript）

- 状态管理集中在 `frontend/src/composables/useEasyShare.ts`
- API 调用统一走 `frontend/src/services/core.ts`（封装 Wails 绑定）
- 类型定义在 `frontend/src/types/core.ts`
- 样式写在 `frontend/src/style.css`（单文件，按功能分段注释）
- 组件放 `frontend/src/components/`，单文件 .vue

### Wails 绑定级联（重要）

新增/修改 Go 导出方法后必须：
1. `wails generate module`（或 `wails build`）重生成 TS 绑定
2. 同步更新 `frontend/src/types/core.ts`（结构体新字段）
3. 同步更新 `frontend/src/services/core.ts`（新 API 封装）
4. 否则 vue-tsc 报 TS2305/TS2339

## 关键坑与排障

| 问题 | 原因与解法 |
| --- | --- |
| 拖放无反应 | 必须前端 JS `OnFileDrop(cb, false)` 注册 DOM 监听，Go 端 `runtime.OnFileDrop` 只订阅事件不注册监听器 |
| 托盘图标不显示 | Windows SetIcon 需 ICO 字节，PNG 无效。用 `build/windows/icon.ico` |
| NSIS "Bad text encoding" | project.nsi 需 UTF-8 BOM（`printf '\xEF\xBB\xBF'`） |
| PowerShell .ps1 中文乱码/解析错误 | Windows PowerShell 5.1 按 GBK 读无 BOM 的 .ps1，含中文的脚本必须存 UTF-8 **带 BOM**（`printf '\xEF\xBB\xBF' \| cat - file > tmp && mv tmp file`） |
| WPS 加载项登记不生效 | 新版个人版（≥12.1.0.16910）忽略手工 jsplugins.xml，读 jsaddons 的 publish.xml；**在线模式必须用 `<jspluginonline>` 标签**（`<jsplugin>` 是离线模式，url 应指 .7z 包）；改登记后必须 `taskkill /IM wps.exe /F` 彻底退出（常驻进程不重读登记）；曾误判离线会在 `jsaddons\jsaddinblockhost.ini` 留域名拦截、`authaddin.json` 留旧记录，需一并清理 |
| wails build 文件锁定 | 先 `Stop-Process -Name easyshare` |
| platform-drive 编译 | 顶层 Maven 模块的父 POM 指向 `platform/pom.xml`（RuoYi 源码工程，已 gitignore）——本仓 clone 后不能直接 `mvn`，需先按 `deploy/ruoyi-db/README.md` 准备 RuoYi 工程目录 |
| wails CLI 升级不生效 | GOPATH 是自定义 `D:\GoWorks`，`go install` 装到 `D:\GoWorks\bin`，但 PATH 命中的是旧默认位置 `C:\Users\lishi\go\bin` 的旧版——升级后 `wails version` 仍显旧版即此坑，把新 exe 覆盖过去即可 |
| 只跑 wails build 后新 API 不生效 | `wails build` 只编桌面端壳，`build/bin/easyshare-core.exe` 不会重编——桌面端冒烟前必须 `go build -o build/bin/easyshare-core.exe ./cmd/core` 或直接跑 `scripts/build.ps1` |
| Git Bash 调安装包静默参数失效 | MSYS 会把 `/S` 当路径转换（装出交互界面挂住），须 `MSYS_NO_PATHCONV=1 installer.exe /S`；对二进制 grep 须加 `-a` |
| AWS SDK PutObject 非 seekable 流 | 须加 `v4.SwapComputePayloadSHA256ForUnsignedPayloadMiddleware` |
| 此电脑入口显示名异常 | 删除 CLSID 下 LocalizedString/System.Category/TileInfo 等劫持显示名的旧值 |
| WebClient 剥离 DavWWWRoot 前缀 | webdav.Handler 用 `Prefix:"/"` 即正确，不要设 `/DavWWWRoot` |
| Explorer 缓存顽固 | 改注册表后须 Stop-Process explorer 重启，清 iconcache/thumbcache |
| macOS 链接重复 `AppDelegate` | Wails 与 getlantern/systray 的 Darwin 实现都会定义/接管 AppDelegate；macOS 不得导入 systray，必须使用只创建 `NSStatusItem` 的 `tray_native_darwin.m`，且不可用 linker suppress 掩盖 |

## 界面设计体系（以 WPS KD 为准）

颜色、圆角、字号、阴影一律走 `frontend/src/style.css` 的 `:root` token，**组件里不写字面色值**。
体系来源与全部实测数据见 [`docs/wps-dingtalk-ui-reverse.md`](docs/wps-dingtalk-ui-reverse.md)（WPS `.kuip` 明文 XML 逆向 + 钉钉逐像素测量）。

四条硬约束（违反其中任一条都会让界面「看着不像专业软件」）：

1. **中性色带 220° 蓝相，越浅越去饱和**（S 31%→14%）。不要用纯灰，纯灰会发死。
2. **品牌色 S=76%，不用满饱和蓝**（`#1F69E0` 而非 `#007aff`）。大屏上满饱和会刺眼。
3. **透明叠加用「深色基 + alpha」**：`--line-rgb`/`--fill-rgb` 都是 `38,46,62`。用浅色基配低 alpha（如 `228,230,235` + `.12`）在白底上会淡到看不见。
4. **`var()` 不能直接塞进 `rgba()`**，必须拆 `--x-rgb: r,g,b` 三元组。

这四条不是口头约定：规则实现在 `frontend/src/utils/designTokensLint.ts`，由 `frontend/src/__tests__/designTokens.test.ts` 在 `npm test` 与 CI（`quality-gates.yml`）里挡住回退——裸色值、纯灰中性色、文字档低于 WCAG AA 都会直接变红。改规则时同步改守卫用例，别把闸门关掉。

## 逆向取证：该用 REA 时必须用

本机 REA 工具链的安装、耗时基线、大目标通路见 [`docs/toolchain-rea.md`](docs/toolchain-rea.md)。

**以下情况必须上 REA 取证，不许凭印象下结论：**

1. 第三方软件（钉钉 / WPS / 竞品）的**行为**无法从文档、资源文件、界面推断时——协议格式、加密方式、状态机、错误码取值域、注册表写入时机。
2. 需要给出**可复现证据**的判断。REA 每次返回 `evidence_id`（`ev_<sha256>`），写文档要引用它，不要只写「反编译看到」。
3. 排查疑难现场（谁改了这个键、占位符何时触发、失败分支走了哪条）需要确认「程序到底做了什么」。

**反向的一条同样重要：视觉/设计层的逆向不要用 REA。**
配色、圆角、字号不写在机器码里，而是以数据躺在资源包内——WPS 的 `office6/**/*.kuip` 是明文 XML，钉钉的 `web_content.dat` 是 AES 加密的 ZIP。解析资源比反编译快一个量级，Ghidra 在这里只会浪费时间。

## 架构边界

- UI 不直接依赖 WebDAV；文件入口是 Core 提供的一种能力
- Core API 只监听 127.0.0.1，版本化路由
- 云端凭据不暴露给前端或 Shell 扩展
- 传输任务模型后续要统一表示上传/下载/同步/局域网直传
- `DriveMapped` 状态不扩展为所有云盘状态的总开关

## 提交规范

```
<type>: <中文简述>

<可选正文，说明 why 而非 what>
```

type 取值：feat / fix / refactor / chore / docs / test

示例：`feat: 拖拽发送 — 原生文件拖放 + 设备选择浮层`

### 双仓库推送

项目同时维护两个远程仓库，提交代码后**两个都要推送**：

- `origin` → Gitee（https://gitee.com/liilaifeng/easy-share.git）
- `github` → GitHub（ssh://git@ssh.github.com:443/ersanzi/easy-share.git）

```bash
git push origin dev
git push github dev
```

GitHub 仓库承载 macOS CI 构建（GitHub Actions），Gitee 为国内主仓库。tag 推送同理：`git push origin v1.0.0 && git push github v1.0.0`。

## 环境备忘

- Windows 10/11，bash 环境（Git Bash）
- heredoc (`go run - <<'EOF'`) 不生效，须写临时 .go 文件
- `copy` 命令不可用，用 `cp`
- Bash 工具用 `dir_path` 参数指定工作目录，不用 `cd /d`
- MinGW 8.1.0 在 `D:\Develop\mingw64`（Shell 扩展编译用）
- Docker v24.0.6 可用；RustFS 本地 127.0.0.1:9000，bucket "easyshare"
