//go:build windows || darwin

package desktopapp

import (
	"context"
	"io/fs"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// Run 组装桌面窗口与应用生命周期；前端资源由仓库根的 Wails 入口嵌入。
func Run(assets fs.FS) error {
	// Shell 菜单的短进程必须先转发，避免创建第二套客户端或托盘。
	if platformShellCommandHandled() {
		return nil
	}

	app := NewApp()
	return wails.Run(&options.App{
		Title:     "EasyShare",
		Width:     1180,
		Height:    780,
		MinWidth:  860,
		MinHeight: 640,
		Frameless: true,
		DragAndDrop: &options.DragAndDrop{
			EnableFileDrop: true,
		},
		AssetServer: &assetserver.Options{
			Assets: assets,
			// 静态宿主路径先于 Vite 的 SPA 回退接管，开发和安装版使用同一通路。
			Middleware: pluginAssetMiddleware(app),
			Handler:    app.AssetHandler(),
		},
		BackgroundColour: &options.RGBA{R: 233, G: 237, B: 243, A: 1},
		OnStartup: func(ctx context.Context) {
			app.Startup(ctx)
			startTray(app)
		},
		OnShutdown: app.Shutdown,
		OnBeforeClose: func(ctx context.Context) bool {
			// 明确退出时关闭窗口；普通关闭仍隐藏到托盘，让 Core 继续运行。
			if app.isQuitting() {
				return false
			}
			runtime.WindowHide(ctx)
			return true
		},
		Bind: []interface{}{app},
	})
}
