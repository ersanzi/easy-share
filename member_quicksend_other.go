//go:build !windows && !darwin

package main

import "easyshare/internal/delivery"

func syncMemberQuickSettings(_ *App, _ delivery.Settings) {}

func startMemberQuickSend(_ *App) {}
func stopMemberQuickSend(_ *App)  {}
func playMemberDeliverySound()    {}
