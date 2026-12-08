# EasyShare 根目录工程化整理

## 用户问题

桌面代码、平台原生桥和测试散落在仓库根，按职责寻找文件困难；上一轮拆分大文件后根目录文件数进一步增加。用户要求先提交推送已有优化，再整理工程结构。

## 目标

- 根目录保留 Wails 启动入口、Go/Wails 工程配置和项目说明。
- 桌面实现、原生桥和测试在 `internal/desktopapp` 内聚，文件命名统一。
- 保持全部 Wails 方法、DTO、Shell 转发及窗口/托盘/Core 生命周期；构建资产与测试仍从同一来源读取。
- 验证并向双仓 `dev` 提交推送，不改变正式发行资产。

## 设计决策

- 根 `main.go` 负责嵌入前端生产资源并调用桌面启动模块；桌面 `Run` 负责 Wails 配置和事件生命周期。
- `internal/desktop` 继续只负责 Core 客户端和子进程控制；桌面应用单独归入 `internal/desktopapp`，不与 Core 混包。
- 平台 Go/Objective-C/头文件保留同包与构建标签。HTML 随桌面包迁移；SDK、插件种子、样式和图标由资源所在目录嵌入，避免父目录 embed 或重复副本。
- Wails 反射命名空间从 `main.App` 变为 `desktopapp.App`，由工具重新生成，并同步所有前端调用与预览替身。
- 活栈测试通过共同 helper 从源码位置查找仓库根；不全局切换工作目录，不移动用户运行数据。

## 兼容与迁移

没有端口、配置、数据库或 Core 协议迁移。桌面二进制与前端作为同一构建产物更新；Wails 调用声明、参数和 DTO 应逐项等价。`build/windows/icon.ico` 等打包资源保留原路径。应用安装目录及用户云盘、日志、缓存保持各自运行位置。

## 测试计划

- 检查 206 项 Wails 调用和所有 DTO 在包名正规化后保持一致。
- 全仓 Go、桌面 race、前端测试与类型/生产构建。
- 文档证据检查、预览构建和旧路径扫描。
- Windows Core/Wails/NSIS 完整构建；macOS 原生运行与真实多终端另行记录实际验收状态。

## 发布与回滚

首轮工程优化 `788dabb` 已推送 Gitee/GitHub `dev`。本轮布局整理形成单独提交，便于独立回退。用户已授权提交推送；正式版本、tag 与部署不在本轮目录整理范围。

## 完成记录

根目录受版本控制文件从 123 个降为 7 个：`.gitignore`、`AGENTS.md`、`README.md`、`go.mod`、`go.sum`、`wails.json`、`main.go`。105 个 Go 文件、9 个原生 `.m/.h` 文件和 2 个 HTML 页面迁入桌面包；命名不统一的会议、插件、升级和挂载文件同步改为下划线风格。旧根 `dev.exe` 保留到本地 `build/diag/root-artifacts/`，没有删除用户运行数据。

`main.go` · `assets` 只负责嵌入生产 UI；`internal/desktopapp/run.go` · `Run` 保留 Shell 早转发、Startup 后启动托盘、普通关闭隐藏和明确退出语义。桌面/Core 协议、配置、端口与所有绑定方法的参数/返回值保持。`plugins/embed.go` · `Clipboard` 仍是可卸载普通插件的首次运行种子；`frontend/embed.go` · `StyleCSS` 同时供主界面和原生圆环读取 token。`internal/desktopapp/repository_paths_test.go` · `testRepositoryRoot` 从测试源码向上验证 `module easyshare`，不改并行测试进程工作目录。

| 验证 | 结果 |
| --- | --- |
| Wails 方法/JS/DTO 对照 | 206 项方法、参数与返回值相同；JS 调用与全部模型按命名空间比较相同，仅 `main` 改为 `desktopapp` |
| 平台桥与 HTML 对照 | 11 个文件在统一 CRLF/LF 后内容相同，构建标签、头文件和 cgo export 名称保留 |
| Go | 全仓构建、已有全仓回归、迁移后的桌面包回归通过；production 原生测试编译通过，没有实际启动 GUI |
| Windows race | 桌面包 121 项顶层通过、15 项 opt-in 跳过，无竞态报告 |
| 前端与预览 | 253 项测试、类型/Vite 生产构建、Oil UI 预览生产构建通过 |
| 文档 | 证据引用与检查器自检通过，历史测试统计保持历史口径 |
| Windows 生产构建 | `scripts/build.ps1` 完整通过，Core/桌面/NSIS 均重新生成，桌面与安装包 PE 产品版本 0.5.8 |
| 只读收尾复审 | 没有发现可证明的 P1/P2 迁包回归，确认资源 FS 根与生命周期保持 |
| macOS / 活栈现场 | 没有执行本轮 macOS Wails 链接、麦克风代理/托盘真机或完整控制面/多终端验收 |

源码布局单独提交，既有优化 `788dabb` 保持可独立追踪。本次不按文件移动宣称代码删除或性能提升；安装版和正式 0.5.8 发行资产保持各自版本流程。

本地证据在 `build/evidence/desktop-layout-20261208/`：layout-before.json、layout-verification.json、desktop-tests.log、desktop-production-compile.log、desktop-race.jsonl、frontend-tests.log、frontend-build.log、preview-build.log、windows-full-build.log 与 build-manifest.json。证据日志、预览产物与二进制没有纳入公开源码。
