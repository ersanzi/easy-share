# EasyShare macOS 支持指南

> 本文记录 EasyShare 的 macOS 移植：平台差异、构建方式、原生集成与排障。
> 状态：**代码已 mac-ready，待真机复验**。首次 Mac universal 构建已进入桌面端链接阶段，并暴露 Wails/systray 重复 `AppDelegate`；现已改为原生 AppKit 托盘并完成 Windows 与交叉验证，但修复后的 `.app` 构建和运行仍须在 Mac 上确认（Wails 依赖 macOS WebKit/CGO，无法从 Windows 完成最终链接）。
> 最后更新：2026-07-23

## 1. 支持范围

网络核心完全跨平台，无需改动：局域网设备发现（UDP）、文件传输（TCP）、网盘（RustFS/S3）、WebDAV 服务。

平台相关能力做了对等实现：

| 能力 | Windows | macOS |
| --- | --- | --- |
| 「此电脑」品牌入口 | Shell NameSpace 注册表条目 | **Finder 挂载 WebDAV 卷**（侧边栏可见） |
| 系统托盘 | getlantern/systray + ICO 图标 | 自有 AppKit `NSStatusItem` + PNG 图标（不接管 Wails `AppDelegate`） |
| 后台 Core 启动 | `easyshare-core.exe` + 隐藏窗口 | `easyshare-core` + 独立会话（Setsid） |
| 磁盘/卷浏览 | 枚举盘符（kernel32） | 枚举 `/Volumes` 挂载卷（statfs） |
| 配置路径 | `%LOCALAPPDATA%\EasyShare` | `~/Library/Application Support/EasyShare` |
| 日志路径 | `%LOCALAPPDATA%\EasyShare\logs` | `~/Library/Caches/EasyShare/logs` |
| 安装包 | NSIS（.exe） | DMG（.app） |
| 开机自启 | 注册表 Run 键 | LaunchAgent（见 §5） |

macOS 上**没有**的概念：盘符、注册表、COM Shell 扩展（`build/shellext/` 仅 Windows 用，macOS 构建不涉及）。

## 2. 代码结构（平台抽象）

平台差异通过 Go 构建标签隔离，跨平台代码不带标签：

```
internal/fsutil/
  fsutil.go            # 跨平台：DriveInfo/FileEntry/ListDir
  fsutil_windows.go    # //go:build windows — 盘符枚举（kernel32）
  fsutil_darwin.go     # //go:build darwin  — /Volumes 卷枚举（statfs）

internal/desktop/
  process.go           # 跨平台：ProcessOptions/EnsureCore/CoreHealthy
  process_windows.go   # //go:build windows — coreBinaryName(.exe)/隐藏窗口
  process_darwin.go    # //go:build darwin  — coreBinaryName/Setsid

internal/namespace/
  namespace_windows.go # //go:build windows — 注册表 NameSpace
  namespace_darwin.go  # //go:build darwin  — Finder 挂载 WebDAV

internal/config/config.go  # DefaultConfigPath() 跨平台路径

internal/desktopapp/tray_windows.go        # //go:build windows — systray 菜单 + icon.ico
internal/desktopapp/tray_darwin.go         # //go:build darwin  — cgo 回调、状态同步 + trayicon.png
internal/desktopapp/tray_native_darwin.h   # AppKit bridge 接口
internal/desktopapp/tray_native_darwin.m   # NSStatusItem/NSMenu；不定义 AppDelegate、不启动事件循环
```

托盘必须按平台完整隔离，而不能只拆分图标。`getlantern/systray` 保留为 Windows 依赖；它的 Darwin 实现会自定义 `AppDelegate` 并接管 `NSApp` 事件循环，与 Wails v2.13.0 不兼容。

## 3. 构建（在 Mac 上）

```bash
# 前置：Xcode CLT、Go、Node、Wails CLI
xcode-select --install
go install github.com/wailsapp/wails/v2/cmd/wails@v2.13.0

# 一键构建（Core + .app + DMG，自动生成 iconfile.icns）
bash scripts/build-mac.sh
```

产物：`build/bin/easyshare-core`、`build/bin/easyshare.app`、`build/bin/EasyShare.dmg`。

默认的 `darwin/universal` 会分别构建 arm64、amd64 Core，并通过 `lipo` 合成为 universal `easyshare-core` 后放入 `.app/Contents/MacOS/`。这一步不能省略，否则 Apple Silicon 主机上生成的 universal 桌面端会捆绑仅 arm64 的 Core，Rosetta/x86_64 模式下无法启动后台服务。可检查：

```bash
lipo -info build/bin/easyshare-core
# 预期同时包含 x86_64 和 arm64
```

> 无法从 Windows 交叉编译 `.app`：Wails 在 macOS 上用系统 WKWebView + CGO，必须在 macOS 上 `wails build`。
> 但平台相关的 Go 代码可在任意平台用 `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./internal/... ./cmd/core` 验证编译。

### 3.1 CI 构建（推荐，日常无需 Mac）

仓库带 `.github/workflows/build-mac.yml`，在 GitHub 的 `macos-latest` 构建机上自动出 `.app`/`.dmg`，**本地不需要有 Mac**：

- **推送 `dev`**：GitHub 收到 `dev` 更新后自动构建；在该次 Actions 运行的 Artifacts 下载 `EasyShare-macOS-<run_number>`，其中包含 DMG、`.app.zip` 与 `SHA256SUMS.txt`。
- **手动运行**：在 Actions 页面选择 `macOS Build` → Run workflow，通过 `workflow_dispatch` 选择 `darwin/universal`、`darwin/arm64` 或 `darwin/amd64`。
- **推送 `v*` tag**：自动构建，并在成功后创建 GitHub Release，附带 DMG、`.app.zip` 与 SHA-256 校验文件。
- **补充校验**：当前 workflow 还会对目标分支的 Pull Request 执行构建验证；它不创建 Release。
- **前提**：工作流只在 GitHub 上运行，因此仅推送 Gitee 不会触发 macOS Actions。

### 3.2 双仓库日常推送

项目使用两个独立 remote：`origin` 指向 Gitee，`github` 指向 GitHub。每次提交后都要分别推送：

```bash
git push origin dev
git push github dev
```

日常闭环：`git push github dev` → GitHub Actions 自动构建 → 打开对应运行记录 → 从 Artifacts 下载 DMG。

发布版本时先创建 tag，再同时推送到两个仓库：

```bash
git tag v1.0.0
git push origin v1.0.0
git push github v1.0.0
```

GitHub 收到 `v*` tag 后会自动运行 macOS 构建，并在成功后创建 Release。若 Gitee 已更新但 Actions 没有新运行，优先检查是否漏执行了 `git push github dev` 或 `git push github <tag>`。

## 4. 「此电脑」等价：Finder 挂载 WebDAV

Windows 的「此电脑」品牌入口在 macOS 没有对应物。macOS 版采用 **Finder 挂载 WebDAV 卷**：

- 启动时 `namespace.Register` 挂载网盘卷（`WebDAVPort+1`）与共享卷（`WebDAVPort`），挂载后出现在 **Finder 侧边栏与桌面**，双击即可进入，体验最接近 Windows 的「此电脑」条目。
- 挂载是**真机相关行为，无法在 Windows 验证**，因此做了多策略 fallback + 详细日志，便于在 Mac 上快速定位：
  1. **幂等检测**：先看 `mount` 输出里该 URL 是否已挂载，已挂载则跳过（避免每次启动重复挂）。
  2. **策略 1**：`osascript -e 'mount volume "http://127.0.0.1:PORT/"'`（Finder 原生，无需管理挂载点，最贴合系统；无认证 WebDAV 可能弹连接/认证框）。
  3. **策略 2**：`mount_webdav <url> /Volumes/<名称>`（命令行直挂；创建 /Volumes 挂载点与 mount 可能需要管理员权限）。
  4. 单卷失败不阻断其他卷；每步结果（含命令输出）都经 `namespace.Log` 写入日志。
- **日志位置（排查首选）**：macOS 上桌面端日志在 `~/Library/Caches/EasyShare/logs/desktop.log`。挂载走了哪条策略、为何失败，都在这里。借 Mac 验证时第一时间看这个文件。
- 退出时 `Unregister` 卸载：优先按 URL 从 `mount` 找到挂载点 `diskutil unmount force`，找不到再按卷名 eject（best-effort）。

已知限制（待 Mac 上实测调优）：
- 挂载卷的显示名由 WebDAV 服务端响应决定，不一定能精确显示为「EasyShare 网盘」。
- 无认证的回环 WebDAV，Finder 可能弹出访客/匿名连接提示。
- 若两条策略都因权限失败，日志会明确给出原因（如 Operation not permitted），届时需评估是否改用 FileProvider（见产品规划）。

## 5. 开机自启（LaunchAgent）

macOS 用 LaunchAgent 替代 Windows 注册表 Run 键。在 `~/Library/LaunchAgents/com.easyshare.app.plist` 放置：

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>Label</key>
    <string>com.easyshare.app</string>
    <key>ProgramArguments</key>
    <array>
        <string>/Applications/easyshare.app/Contents/MacOS/easyshare</string>
    </array>
    <key>RunAtLoad</key>
    <true/>
</dict>
</plist>
```

加载：`launchctl load ~/Library/LaunchAgents/com.easyshare.app.plist`。
（路径按实际安装位置调整；后续可在安装器或设置页中自动写入。）

## 6. 待 Mac 侧完成 / 验证

- [ ] 拉取 2026-07-23 托盘修复后，在 Mac 上重跑 `scripts/build-mac.sh`，确认不再出现重复 `AppDelegate`，并产出 `.app` 与 DMG。
- [ ] 实测 Finder WebDAV 挂载：能否挂载、显示名、双击进入、退出卸载。
- [ ] 实测菜单栏图标外观（当前复用应用图标，建议替换为黑白 template 图以适配深浅色）。
- [ ] 实测局域网发现/传输在 macOS 防火墙下的行为（首次可能弹防火墙授权）。
- [ ] 生成正式 `iconfile.icns`（脚本已自动从 appicon.png 生成，可替换为设计稿）。
- [ ] 代码签名与公证（Gatekeeper），便于分发。

## 7. 排障

| 现象 | 原因与解法 |
| --- | --- |
| Windows 上 `wails build -platform darwin` 失败 | 预期行为——macOS 版必须在 Mac 上构建（WebKit/CGO） |
| Mac 上 `go build` 报 fsutil/namespace/desktop 未定义 | 确认这些包有 `_darwin.go` 文件且带 `//go:build darwin` 标签 |
| clang/ld 报 `duplicate symbol ... AppDelegate` | Wails 与会接管应用生命周期的 Darwin 托盘库同时进入了二进制。运行 `go list -deps . \| grep getlantern/systray`，当前实现应无输出；macOS 托盘必须使用 `internal/desktopapp/tray_native_darwin.m`，不能再次导入 systray |
| 绑定生成反复显示 `Not found: time.Time` | Wails v2.13.0 的非致命绑定生成提示；继续看末尾是否出现 `Done` 以及真正的 clang/Go/Vite `ERROR`，不要把它误判为链接失败 |
| universal `.app` 中 Core 无法启动或报架构不兼容 | 用 `lipo -info build/bin/easyshare-core` 检查是否同时包含 arm64/x86_64；必须通过新版 `scripts/build-mac.sh` 构建，不能手工塞入宿主单架构 Core |
| Finder 不挂载 WebDAV | 确认 Core 已启动且 WebDAV 端口可达；`curl http://127.0.0.1:19080/` 验证；查看 osascript 报错 |
| 菜单栏图标过大/颜色不对 | 当前用应用图标占位，替换 `build/darwin/trayicon.png` 为 22px 黑白 template 图 |
| 配置文件找不到 | macOS 在 `~/Library/Application Support/EasyShare/config.json`（非 LOCALAPPDATA） |
| `.app` 打不开（Gatekeeper） | 系统设置→隐私与安全性→仍要打开；或签名公证 |

不要用 `-Wl,-multiply_defined,suppress`、覆盖 `NSApp.delegate` 或让托盘库再次调用 `[NSApp run]` 来“修好”重复符号。这些方法最多掩盖链接错误，会让 Wails 窗口、关闭拦截、退出回调在运行期失效。AppKit 菜单的新建和更新也必须继续调度到 main queue。
