//go:build windows || darwin

package desktopapp

import (
	"testing"

	"easyshare/internal/drive"
)

func TestCloudMoveRejectsTraversalInEverySpace(t *testing.T) {
	for _, space := range []string{drive.SpacePersonal, drive.SpaceShared, "1001"} {
		for _, dir := range []string{"..", "../elsewhere", "a/..", "a/../b", `a\..\b`, "C:/outside", "a\x00b"} {
			t.Run(space+"/"+dir, func(t *testing.T) {
				app := &App{}
				err := app.CloudMoveInSpace(space, "report.txt", dir)
				if err == nil || err.Error() != "目标目录不合法" {
					t.Fatalf("未在请求账号/控制面前拒绝路径：%v", err)
				}
				if space == drive.SpacePersonal {
					if err = app.CloudMove("report.txt", dir); err == nil || err.Error() != "目标目录不合法" {
						t.Fatalf("个人兼容入口绕过统一验证：%v", err)
					}
				}
			})
		}
	}
}

func TestCloudMoveKeepsNoopAndRejectsUnknownSpace(t *testing.T) {
	app := &App{}
	for _, space := range []string{drive.SpacePersonal, drive.SpaceShared, "1001"} {
		if err := app.CloudMoveInSpace(space, "folder/report.txt", "folder"); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.CloudMoveInSpace("unexpected", "report.txt", ""); err == nil {
		t.Fatal("未知空间不能通过原地移动绕过验证")
	}
	for _, key := range []string{"", "../report.txt", `a\report.txt`} {
		if err := app.CloudMoveInSpace(drive.SpacePersonal, key, ""); err == nil || err.Error() != "文件路径不合法" {
			t.Fatalf("非法源文件路径：%q %v", key, err)
		}
	}
}
