# 成员投递与管理体验参考取证

本记录用于 2026-12-06 开始的无人值守迭代。参考内容、EasyShare 实现和真实运行验收分别记证，参考产品的功能不能作为本项目已经具备功能的证据。

## Filee

来源：[KnifeLemon/Filee](https://github.com/KnifeLemon/Filee)，参考提交 `d3ec27b67077d934a495d42cec3592ebdfb0843f`，MIT。README、架构、TriggerService、GestureDetector 和 TriggerGesture 源文件保存于 `build/diag/member-delivery-references/`。

它是桌面文件转换器：按住 Ctrl（macOS Option）拖动文件，在指针附近展开圆环，再拖到目标操作。借鉴的是拖动阈值、修饰键、环形目标与取消反馈；EasyShare 的目标换成有身份和下载授权的成员，发送走持久队列。没有把 Filee 转换流程当作已有的团队投递能力。

## Cloudreve

来源：[cloudreve/cloudreve](https://github.com/cloudreve/cloudreve)，参考提交 `f64017ed1479c536216834a569960d1e879abbd5`，GPL-3.0。公开 README/目录证据和官网实际截图已留档；演示站当时返回 502，不能声称已走过其管理流程。

参考的是文件产品的信息组织：成员、空间、权限分开管理，列表保留文件状态与操作，常用任务可以从概览直接进入。EasyShare 沿用自己的 WPS KD token 和 Vue/Go/Java 实现，没有复制 Cloudreve 的 GPL 实现。

## 原生文件接口

Microsoft.Web.WebView2 `1.0.3296.44` 的官方 NuGet 包中 `WebView2.h` 声明 `ICoreWebView2File` IID 为 `f2c19559-6bc1-4583-a757-90021be9afec`。AdditionalObjects 返回 IUnknown，须 QueryInterface 后取得路径。对应实现与非同址接口用例：`internal/desktopapp/member_file_windows.go` · `memberWebViewFilePath`、`internal/desktopapp/member_file_windows_test.go` · `TestNativeFilePathQueriesTheFileInterface`。此检查不能代替真正的文件拖放验收。

## 微信接收链路的当前证据

当前安装版本为 Windows 微信 `4.2.0.53`。使用 reverse-engineer-anything 技能及本机 REA `6.9.0`，已对 launcher `Weixin.exe` 的 PE 导入表取证：`ev_0426e8b2700e3538e6f4bcf2392bdd72f582343870ecddff6093ea712756229d`，载体 SHA-256 `5c2ed2f6894f0477d4e5eb887773f16f524507cf3dff2275b2c57ab5a9867cad`。完整证据在 `build/diag/member-delivery-references/weixin-launcher-imports.json`。

launcher 约 3 MB，版本目录中的 `Weixin.dll` 约 204 MB；导入目录记录 KERNEL32 及若干延迟加载的系统库。它尚未确立文件消息回调、自动下载接口、发送人身份映射或注入点。本轮没有以任意目录监听冒充聊天接收，也未修改正在运行的聊天进程。

REA 原文限制：

- “Rows reproduce the PE import and delay-load directories; they do not establish that an import is bound, forwarded or reachable at runtime.”
- “Bound import snapshots, the import address table as loaded, and export-forward resolution in another DLL remain unobserved.”

## EasyShare 运行证据

真实成员活栈验证上传、下载、首次选择、双方历史、同名保护、越权拒绝、撤回和暂停接收；真实知识服务开启鉴权，客户端票据在 Core 重启与知识票据清空后恢复受保护的文档读取。Vue 检查包含管理分区、历史搜索、网盘直投、接收选择、设置保存/刷新读回/失败重试及窄窗口。证据位于 `build/diag/member-delivery-live/` 和 `build/diag/member-delivery-ui/acceptance/`，后者使用独立 Wails 替身，未接企业部署。

2026-12-08 用户再次恢复隔离窗口操作后，Windows 实际 OLE 投递、真实 Wails 首次接收/后续自动下载和通知中心均通过；带 race/checkptr 的原生投递也通过。最新运行结论以[迭代记录](2026-12-06-unattended-member-delivery.md)为准。macOS 与完整物理修饰键仍未实机验收，独立评审调用此前被宿主未知模型配置拒绝，界面由主代理截图自查。

用户已明确暂缓微信接入。后续必须支持用户自选存储目录；现有静态回调候选和反编译输出不证明聊天文件事件或下载接口，不作为已实现功能。
