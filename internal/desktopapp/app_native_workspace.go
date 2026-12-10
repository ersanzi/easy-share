//go:build windows || darwin

package desktopapp

// NativeWorkspaceInfo 只公开员工能理解的连接与本机副本状态，不公开提供方或凭据参数。
type NativeWorkspaceInfo struct {
	Space                string `json:"space"`
	SpaceName            string `json:"spaceName"`
	State                string `json:"state"`
	CanOpen              bool   `json:"canOpen"`
	CanCache             bool   `json:"canCache"`
	ReadOnly             bool   `json:"readOnly"`
	Message              string `json:"message"`
	LocalContentRetained bool   `json:"localContentRetained"`
}

// CloudNativeWorkspace 按当前账号与明确空间读取原生连接状态。
func (a *App) CloudNativeWorkspace(space string) (NativeWorkspaceInfo, error) {
	if err := validateDriveSpace(space); err != nil {
		return NativeWorkspaceInfo{}, err
	}
	return a.nativeWorkspaceInfo(space)
}

// CloudOpenNativeWorkspace 打开原空间入口；断开后只打开该账号已经保留的本机目录。
func (a *App) CloudOpenNativeWorkspace(space string) error {
	if err := validateDriveSpace(space); err != nil {
		return err
	}
	return a.openNativeWorkspace(space)
}

// CloudKeepOnDeviceInSpace 与 CloudFreeUpSpaceInSpace 不复用个人盘的缓存目标。
func (a *App) CloudKeepOnDeviceInSpace(space, key string) error {
	if err := validateDriveSpace(space); err != nil {
		return err
	}
	return a.applyNativeWorkspaceCache(space, key, true)
}

func (a *App) CloudFreeUpSpaceInSpace(space, key string) error {
	if err := validateDriveSpace(space); err != nil {
		return err
	}
	return a.applyNativeWorkspaceCache(space, key, false)
}
