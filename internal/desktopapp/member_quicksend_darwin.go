//go:build darwin

package desktopapp

/*
#cgo LDFLAGS: -framework Cocoa
#include <stdlib.h>
#include "member_quicksend_darwin.h"
*/
import "C"

import (
	"bytes"
	"context"
	"easyshare/internal/delivery"
	"encoding/json"
	"regexp"
	"sync"
	"time"
	"unsafe"
)

var memberDarwinMu sync.Mutex
var memberDarwinApp *App
var memberDarwinCancel context.CancelFunc
var memberDarwinSession delivery.Session
var memberDarwinMembers []delivery.Member
var memberDarwinEpoch uint64
var memberDarwinConfig []byte

func startMemberQuickSend(a *App) {
	memberDarwinMu.Lock()
	if memberDarwinApp != nil {
		memberDarwinMu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(a.knowledgeContext())
	memberDarwinApp = a
	memberDarwinCancel = cancel
	memberDarwinMu.Unlock()
	C.easyshare_member_start()
	go func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			session := a.memberSession()
			settings, err := a.MemberSettings()
			if err == nil {
				members, listErr := a.MemberList("")
				if listErr == nil && a.memberSession().Same(session) {
					setMemberDarwinConfig(session, settings, members)
				}
			}
			if session.Token == "" {
				setMemberDarwinConfig(delivery.Session{}, delivery.Settings{}, nil)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}
func stopMemberQuickSend(a *App) {
	memberDarwinMu.Lock()
	if memberDarwinApp != a {
		memberDarwinMu.Unlock()
		return
	}
	if memberDarwinCancel != nil {
		memberDarwinCancel()
	}
	memberDarwinApp = nil
	memberDarwinMembers = nil
	memberDarwinSession = delivery.Session{}
	memberDarwinConfig = nil
	memberDarwinEpoch++
	memberDarwinMu.Unlock()
	C.easyshare_member_stop()
}
func playMemberDeliverySound() { C.easyshare_member_sound() }
func syncMemberQuickSettings(a *App, settings delivery.Settings) {
	memberDarwinMu.Lock()
	members := append([]delivery.Member(nil), memberDarwinMembers...)
	session := memberDarwinSession
	active := memberDarwinApp == a
	memberDarwinMu.Unlock()
	if active && a.memberSession().Same(session) {
		setMemberDarwinConfig(session, settings, members)
	}
}
func setMemberDarwinConfig(session delivery.Session, settings delivery.Settings, members []delivery.Member) {
	palette := map[string]string{}
	for role, token := range map[string]string{"surface": "bg", "ink": "kd-text-2", "muted": "kd-text-3", "brand": "kd-blue-6", "selected": "blue-selected"} {
		pattern := regexp.MustCompile(`(?m)^\s*--` + token + `:\s*(#[a-fA-F0-9]{6})\s*;`)
		if match := pattern.FindSubmatch(memberQuickCSS); len(match) > 1 {
			palette[role] = string(match[1])
		}
	}
	config := map[string]any{"settings": settings, "members": members, "palette": palette}
	data, _ := json.Marshal(config)
	memberDarwinMu.Lock()
	if memberDarwinApp == nil || memberDarwinSession.Same(session) && bytes.Equal(data, memberDarwinConfig) {
		memberDarwinMu.Unlock()
		return
	}
	memberDarwinSession = session
	memberDarwinMembers = append([]delivery.Member(nil), members...)
	memberDarwinConfig = data
	memberDarwinEpoch++
	config["epoch"] = memberDarwinEpoch
	memberDarwinMu.Unlock()
	data, _ = json.Marshal(config)
	value := C.CString(string(data))
	defer C.free(unsafe.Pointer(value))
	C.easyshare_member_config(value)
}

//export easyshareMemberDrop
func easyshareMemberDrop(raw *C.char) {
	var event struct {
		Recipient string   `json:"recipient"`
		Paths     []string `json:"paths"`
		Epoch     uint64   `json:"epoch"`
	}
	if json.Unmarshal([]byte(C.GoString(raw)), &event) != nil || len(event.Paths) == 0 || len(event.Paths) > 100 {
		return
	}
	memberDarwinMu.Lock()
	a := memberDarwinApp
	session := memberDarwinSession
	epoch := memberDarwinEpoch
	var selected delivery.Member
	for _, member := range memberDarwinMembers {
		if member.UserID == event.Recipient {
			selected = member
			break
		}
	}
	memberDarwinMu.Unlock()
	if a == nil || selected.UserID == "" || event.Epoch != epoch || !a.memberSession().Same(session) {
		return
	}
	go func() {
		if !a.memberSession().Same(session) {
			return
		}
		if _, err := a.memberSendExpected(session, selected, event.Paths); err != nil {
			a.reportError("快捷发送", err)
			a.showWindow()
			a.emitKnowledgeEvent("delivery:open-picker", map[string]any{"ownerId": session.UserID, "paths": event.Paths})
		}
	}()
}
