//go:build !windows && !darwin

package desktopapp

import "easyshare/internal/delivery"

func syncMemberQuickSettings(_ *App, _ delivery.Settings) {}

func startMemberQuickSend(_ *App) {}
func stopMemberQuickSend(_ *App)  {}
func playMemberDeliverySound()    {}
