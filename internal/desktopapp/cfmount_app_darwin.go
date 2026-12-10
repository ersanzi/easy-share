//go:build darwin

package desktopapp

import "errors"

// 非 Windows 平台的 CfApi 空壳：CfApi 是 Windows Cloud Files API，
// macOS 的等价能力是 FileProvider（阶段 5 另一片）。这里保持类型与函数签名一致，
// 让 app.go / space_mount.go 的调用点无需平台判断。

// cfapiMounts 是 Windows 版 cfapiMounts 的空壳（无字段无行为）。
type cfapiMounts struct{}

type nativeWorkspaceMounts struct{}

func (a *App) clearNativeWorkspaceEntriesOnStartup() {}
func (a *App) nativeWorkspaceInfo(space string) (NativeWorkspaceInfo, error) {
	return NativeWorkspaceInfo{Space: space, State: "unsupported", Message: "此平台的协同原生工作区尚未接通"}, nil
}
func (a *App) openNativeWorkspace(string) error {
	return errors.New("此平台的协同原生工作区尚未接通")
}
func (a *App) applyNativeWorkspaceCache(string, string, bool) error {
	return errors.New("此平台不支持协同工作区本地缓存操作")
}

// 非 Windows 保留既有 WebDAV/Finder 生命周期。
func (a *App) refreshNativeSpaceMounts() bool        { return false }
func (a *App) openNativeCurrentSpace() (bool, error) { return false, nil }

// mountCfapiSpaces 挂载个人空间 CfApi 占位符同步根（Windows 专属，此处为空实现）。
func (a *App) mountCfapiSpaces() {}

// unmountCfapiSpaces 卸载 CfApi 同步根（Windows 专属，此处为空实现）。
func (a *App) unmountCfapiSpaces() {}

// CfapiMountPath 返回个人空间 CfApi 同步根路径（非 Windows 恒为空串，前端隐藏入口）。
func (a *App) CfapiMountPath() string { return "" }

// OpenCfapiFolder 打开占位符目录（非 Windows 恒报未挂载）。
func (a *App) OpenCfapiFolder() error { return nil }

// CloudKeepOnDevice 「始终保留在这台电脑上」（Windows CfApi 专属）。
//
// 前端在 `CfapiMountPath()` 为空时会隐藏这两个入口，因此正常路径不会走到这里；
// 返回错误而不是 nil，是为了让任何**意外的**调用暴露出来而不是静默成功。
func (a *App) CloudKeepOnDevice(string) error {
	return errors.New("此平台不支持本地保留")
}

// CloudFreeUpSpace 「释放空间」（Windows CfApi 专属，macOS 等价能力是 FileProvider）。
func (a *App) CloudFreeUpSpace(string) error {
	return errors.New("此平台不支持释放本地空间")
}

func (a *App) nativeDropAvailable(string) error { return nil }
func (a *App) refreshNativeSpaceLabel()         { go a.refreshSpaceMounts() }
