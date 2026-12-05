package desktop

import (
	"context"
	"easyshare/internal/account"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPermissionGovernanceDesktopMethodsBindIdentityAndPreserveQuery(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Authorization") != "Bearer ipc-secret" || r.Header.Get("X-EasyShare-Account-Token") != "fixed-account" {
			t.Error("identity missing")
		}
		switch r.URL.Path {
		case "/api/permission/admin/baseline":
			io.WriteString(w, `{"revision":1,"knowledge":false,"meeting":false,"drive":false,"shared":false,"plugin":false}`)
		case "/api/permission/admin/audit", "/api/permission/admin/audit/export":
			if r.URL.Query().Get("beforeId") != "1761100000000000001" || r.URL.Query().Get("fromTime") != "2026-11-25T22:01" {
				t.Error(r.URL.RawQuery)
			}
			if r.URL.Path == "/api/permission/admin/audit" {
				io.WriteString(w, `{"items":[],"hasMore":false,"nextBeforeId":null}`)
			} else {
				io.WriteString(w, `{"csv":"header","hasMore":false,"nextBeforeId":null}`)
			}
		case "/api/permission/admin/handover/1761100000000000001/summary":
			io.WriteString(w, `{"userId":"1761100000000000001","assetCoverage":"registered_metadata_only","transferSupported":false}`)
		default:
			t.Error(r.URL.Path)
		}
	}))
	defer server.Close()
	original := NewClient(server.URL, "ipc-secret")
	client := original.WithAccountToken("fixed-account")
	ctx := context.Background()
	query := account.PermissionAuditQuery{Limit: 1, BeforeID: "1761100000000000001", FromTime: "2026-11-25T22:01"}
	if _, err := client.AdminPermissionBaseline(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := client.AdminSavePermissionBaseline(ctx, account.PermissionBaseline{Revision: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.AdminPermissionAudit(ctx, query); err != nil {
		t.Fatal(err)
	}
	if _, err := client.AdminPermissionAuditExport(ctx, query); err != nil {
		t.Fatal(err)
	}
	if result, err := client.AdminPermissionHandoverSummary(ctx, "1761100000000000001"); err != nil || result.UserID != "1761100000000000001" {
		t.Fatalf("%+v %v", result, err)
	}
	if calls != 5 || original.accountToken != "" {
		t.Fatalf("calls=%d original account=%q", calls, original.accountToken)
	}
}
func TestPermissionGovernanceDesktopDoesNotConvertFailureToEmptySuccess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(403)
		io.WriteString(w, `{"code":"permission_forbidden","message":"范围已撤销"}`)
	}))
	defer server.Close()
	client := NewClient(server.URL, "ipc").WithAccountToken("token")
	result, err := client.AdminPermissionAuditExport(context.Background(), account.PermissionAuditQuery{})
	if err == nil || result != nil {
		t.Fatalf("result %+v err %v", result, err)
	}
}
