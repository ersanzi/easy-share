package api

import (
	"bytes"
	"easyshare/internal/config"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func governanceHandler(t *testing.T, upstream http.HandlerFunc) http.Handler {
	t.Helper()
	authority := httptest.NewServer(upstream)
	t.Cleanup(authority.Close)
	server := &Server{config: config.Config{APIToken: "ipc-secret", PlatformBaseURL: authority.URL}}
	mux := http.NewServeMux()
	server.registerPermissionGovernanceRoutes(mux)
	return mux
}
func governanceRequest(handler http.Handler, method, path, body, ipc, token string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	request.Header.Set("Authorization", "Bearer "+ipc)
	request.Header.Set("X-EasyShare-Account-Token", token)
	result := httptest.NewRecorder()
	handler.ServeHTTP(result, request)
	return result
}
func TestPermissionGovernanceRoutesRequireIPCAndAccount(t *testing.T) {
	var calls atomic.Int32
	handler := governanceHandler(t, func(w http.ResponseWriter, r *http.Request) { calls.Add(1) })
	for _, test := range []struct {
		ipc, token string
		want       int
	}{{"wrong", "account-secret", 401}, {"ipc-secret", "", 401}} {
		result := governanceRequest(handler, "GET", "/api/permission/admin/baseline", "", test.ipc, test.token)
		if result.Code != test.want {
			t.Errorf("status %d body %s", result.Code, result.Body.String())
		}
	}
	if calls.Load() != 0 {
		t.Fatal("unauthenticated upstream request")
	}
}
func TestPermissionGovernanceUsesFreshScopeEvenWithFeaturesDisabled(t *testing.T) {
	var revoked atomic.Bool
	var audits atomic.Int32
	var checks atomic.Int32
	handler := governanceHandler(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer account-secret" {
			t.Error("forwarded wrong identity")
		}
		if r.URL.Path == "/easyshare/permission/mine" {
			checks.Add(1)
			scope := "dept"
			if revoked.Load() {
				scope = "none"
			}
			io.WriteString(w, `{"code":200,"data":{"userId":"1761100000000000001","drive":false,"adminScope":"`+scope+`"}}`)
			return
		}
		audits.Add(1)
		io.WriteString(w, `{"code":200,"data":{"items":[],"nextBeforeId":null,"hasMore":false}}`)
	})
	first := governanceRequest(handler, "GET", "/api/permission/admin/audit?limit=1", "", "ipc-secret", "account-secret")
	if first.Code != 200 || first.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("first %d %s", first.Code, first.Body.String())
	}
	revoked.Store(true)
	second := governanceRequest(handler, "GET", "/api/permission/admin/audit?limit=1", "", "ipc-secret", "account-secret")
	if second.Code != 403 || audits.Load() != 1 || checks.Load() != 2 {
		t.Fatalf("revoke status=%d audits=%d checks=%d", second.Code, audits.Load(), checks.Load())
	}
}
func TestPermissionGovernanceScopeAllDoesNotBypassUpstreamSuperAdminCheck(t *testing.T) {
	handler := governanceHandler(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/easyshare/permission/mine" {
			io.WriteString(w, `{"code":200,"data":{"userId":"7","adminScope":"all"}}`)
			return
		}
		io.WriteString(w, `{"code":403,"msg":"account-secret raw-audit"}`)
	})
	result := governanceRequest(handler, "GET", "/api/permission/admin/baseline", "", "ipc-secret", "account-secret")
	if result.Code != 403 || strings.Contains(result.Body.String(), "account-secret") || strings.Contains(result.Body.String(), "raw-audit") {
		t.Fatalf("response %d %s", result.Code, result.Body.String())
	}
}
func TestPermissionGovernanceMalformedQueriesAndBodiesDoNotMutate(t *testing.T) {
	var mutations atomic.Int32
	handler := governanceHandler(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/easyshare/permission/mine" {
			io.WriteString(w, `{"code":200,"data":{"userId":"7","adminScope":"all"}}`)
			return
		}
		mutations.Add(1)
	})
	for _, test := range []struct{ method, path, body string }{
		{"GET", "/api/permission/admin/audit?scope=all", ""},
		{"GET", "/api/permission/admin/audit?limit=%ZZ", ""},
		{"GET", "/api/permission/admin/audit?limit=1&limit=100", ""},
		{"GET", "/api/permission/admin/audit/export?targetUserId=1e18", ""},
		{"PUT", "/api/permission/admin/baseline", `{"revision":1}`},
		{"PUT", "/api/permission/admin/baseline", `{"revision":1,"knowledge":false,"meeting":false,"drive":false,"shared":false,"plugin":false}{}`},
	} {
		result := governanceRequest(handler, test.method, test.path, test.body, "ipc-secret", "account-secret")
		if result.Code != 400 {
			t.Errorf("accepted %s: %d %s", test.path, result.Code, result.Body.String())
		}
	}
	if mutations.Load() != 0 {
		t.Fatal("invalid request reached governance operation")
	}
}
func TestPermissionGovernanceExportAndTargetKeepLargeIDsAndNoRawFields(t *testing.T) {
	handler := governanceHandler(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/easyshare/permission/mine":
			io.WriteString(w, `{"code":200,"data":{"userId":"7","adminScope":"dept"}}`)
		case "/easyshare/permission/admin/audit":
			if r.URL.Query().Get("targetUserId") != "1761100000000000001" {
				t.Error(r.URL.RawQuery)
			}
			io.WriteString(w, `{"code":200,"data":{"items":[{"auditId":"1761100000000000001","action":"feature.save","createTime":"2026-11-25 23:50:00","beforeState":"account-secret","afterPermissions":{"drive":false,"token":"account-secret"}}],"hasMore":false,"nextBeforeId":null}}`)
		default:
			t.Error(r.URL.Path)
		}
	})
	result := governanceRequest(handler, "GET", "/api/permission/admin/audit/export?targetUserId=1761100000000000001", "", "ipc-secret", "account-secret")
	if result.Code != 200 {
		t.Fatalf("response %d %s", result.Code, result.Body.String())
	}
	var data struct {
		CSV string `json:"csv"`
	}
	if json.Unmarshal(result.Body.Bytes(), &data) != nil {
		t.Fatal("invalid response")
	}
	if !strings.Contains(data.CSV, "1761100000000000001") || strings.Contains(data.CSV, "account-secret") || strings.Contains(data.CSV, "beforeState") {
		t.Fatal("unsafe CSV", data.CSV)
	}
}
