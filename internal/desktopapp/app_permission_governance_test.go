//go:build windows || darwin

package desktopapp

import (
	"easyshare/internal/account"
	"io"
	"net/http"
	"reflect"
	"testing"
)

func TestPermissionGovernanceFacadeDropsEveryStaleAccountResult(t *testing.T) {
	cases := []struct {
		name, body string
		call       func(*App) (any, error)
	}{
		{"baseline", `{"revision":1,"knowledge":false,"meeting":false,"drive":false,"shared":false,"plugin":false}`, func(a *App) (any, error) { return a.AdminPermissionBaseline() }},
		{"save", `{"revision":2,"knowledge":false,"meeting":false,"drive":false,"shared":false,"plugin":false}`, func(a *App) (any, error) {
			return a.AdminSavePermissionBaseline(account.PermissionBaseline{Revision: 1})
		}},
		{"audit", `{"items":[],"nextBeforeId":null,"hasMore":false}`, func(a *App) (any, error) { return a.AdminPermissionAudit(account.PermissionAuditQuery{}) }},
		{"export", `{"csv":"alice-private","nextBeforeId":null,"hasMore":false}`, func(a *App) (any, error) { return a.AdminPermissionAuditExport(account.PermissionAuditQuery{}) }},
		{"handover", `{"userId":"1761100000000000001"}`, func(a *App) (any, error) { return a.AdminPermissionHandoverSummary("1761100000000000001") }},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			var app *App
			app = taskScopeReviewApp(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-EasyShare-Account-Token") != "alice" {
					t.Error("old call used new token")
				}
				app.accountMu.Lock()
				app.accountSession = &account.Session{Token: "bob"}
				app.accountMu.Unlock()
				io.WriteString(w, test.body)
			})
			result, err := test.call(app)
			if err == nil || !reflect.ValueOf(result).IsNil() {
				t.Fatalf("stale data %+v err %v", result, err)
			}
		})
	}
}
func TestPermissionGovernanceFacadeRequiresAccountBeforeIPC(t *testing.T) {
	calls := 0
	app := taskScopeReviewApp(t, func(w http.ResponseWriter, r *http.Request) { calls++ })
	app.accountSession = nil
	result, err := app.AdminPermissionBaseline()
	if result != nil || err == nil || calls != 0 {
		t.Fatalf("result %+v err %v calls %d", result, err, calls)
	}
}
