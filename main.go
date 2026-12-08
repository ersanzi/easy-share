//go:build windows || darwin

package main

import (
	"embed"

	"easyshare/internal/desktopapp"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	if err := desktopapp.Run(assets); err != nil {
		println("Error:", err.Error())
	}
}
