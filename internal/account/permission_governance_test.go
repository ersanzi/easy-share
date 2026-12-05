package account

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const governanceLargeID = "1761100000000000001"
const governancePolicy = `{"revision":3,"knowledge":false,"meeting":false,"drive":true,"shared":false,"plugin":false}`
const governanceAudit = `{"items":[{"auditId":"1761100000000000001","actorId":null,"action":"feature.save","targetId":"1761100000000000002","targetUserId":"1761100000000000002","createTime":"2026-11-25 23:40:00","beforePermissions":{"knowledge":true,"password":"secret-password"},"afterPermissions":{"drive":false},"beforeState":"secret-token","nickName":"private-name"}],"nextBeforeId":"1761100000000000001","hasMore":true}`

func TestPermissionGovernanceBaselineRoundtrip(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		t.Run(method, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != method || r.URL.Path != "/easyshare/permission/admin/baseline" {
					t.Errorf("request %s %s", r.Method, r.URL.Path)
				}
				if r.Header.Get("Authorization") != "Bearer fixed-token" || r.Header.Get("clientid") == "" {
					t.Error("missing authentication")
				}
				if method == http.MethodPut {
					var body PermissionBaseline
					if json.NewDecoder(r.Body).Decode(&body) != nil || body.Revision != 3 || !body.Drive {
						t.Error("policy not forwarded")
					}
				}
				io.WriteString(w, `{"code":200,"data":{"revision":"3","knowledge":false,"meeting":false,"drive":true,"shared":false,"plugin":false}}`)
			}))
			defer server.Close()
			c := New(server.URL)
			var result *PermissionBaseline
			var err error
			if method == http.MethodGet {
				result, err = c.AdminPermissionBaseline(context.Background(), "fixed-token")
			} else {
				result, err = c.AdminSavePermissionBaseline(context.Background(), "fixed-token", PermissionBaseline{Revision: 3, Drive: true})
			}
			if err != nil || result.Revision != 3 || !result.Drive {
				t.Fatalf("result %+v err %v", result, err)
			}
		})
	}
}
func TestPermissionGovernanceAuditKeepsIDsLocalTimesAndRemovesRawFields(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/easyshare/permission/admin/audit" {
			t.Error(r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("targetUserId") != governanceLargeID || q.Get("fromTime") != "2026-11-25T22:00" || q.Get("toTime") != "2026-11-25T23:59:59.123" {
			t.Errorf("query %v", q)
		}
		io.WriteString(w, `{"code":200,"data":`+governanceAudit+`}`)
	}))
	defer server.Close()
	client := New(server.URL)
	query := PermissionAuditQuery{Limit: 1, TargetUserID: governanceLargeID, FromTime: "2026-11-25T22:00", ToTime: "2026-11-25T23:59:59.123"}
	page, err := client.AdminPermissionAudit(context.Background(), "secret-token", query)
	if err != nil {
		t.Fatal(err)
	}
	if page.Items[0].AuditID != governanceLargeID || *page.NextBeforeID != governanceLargeID || page.Items[0].CreateTime != "2026-11-25T23:40:00" {
		t.Fatalf("page %+v", page)
	}
	raw, _ := json.Marshal(page)
	result, err := client.AdminPermissionAuditExport(context.Background(), "secret-token", query)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"secret-token", "secret-password", "private-name", "beforeState"} {
		if strings.Contains(string(raw), secret) || strings.Contains(result.CSV, secret) {
			t.Errorf("leak %s", secret)
		}
	}
	if !strings.Contains(result.CSV, governanceLargeID) || !result.HasMore || calls != 2 {
		t.Errorf("export %+v calls %d", result, calls)
	}
}
func TestPermissionGovernanceErrorsAreBoundedAndSanitized(t *testing.T) {
	for _, test := range []struct {
		name   string
		status int
		body   string
		want   int
	}{
		{"http forbidden", 403, `{"msg":"secret-token private-name"}`, 403},
		{"business unauthorized", 200, `{"code":401,"msg":"secret-token"}`, 401},
		{"conflict", 200, `{"code":409,"msg":"beforeState secret-token"}`, 409},
		{"missing data", 200, `{"code":200}`, 502},
		{"invalid policy", 200, `{"code":200,"data":{"revision":1}}`, 502},
		{"oversize", 200, strings.Repeat("X", (1<<20)+1), 502},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(test.status); io.WriteString(w, test.body) }))
			defer server.Close()
			result, err := New(server.URL).AdminPermissionBaseline(context.Background(), "secret-token")
			var typed *PermissionGovernanceError
			if result != nil || !errors.As(err, &typed) || typed.Status != test.want || strings.Contains(err.Error(), "secret-token") {
				t.Fatalf("result %+v error %v", result, err)
			}
			if test.want == 401 && !errors.Is(err, ErrUnauthorized) {
				t.Error("missing unauthorized sentinel")
			}
		})
	}
}
func TestPermissionGovernanceNeverFollowsRedirect(t *testing.T) {
	forwarded := false
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { forwarded = true }))
	defer sink.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, sink.URL, 302) }))
	defer source.Close()
	_, err := New(source.URL).AdminPermissionBaseline(context.Background(), "secret-token")
	if err == nil || forwarded {
		t.Fatalf("redirect accepted=%v err=%v", forwarded, err)
	}
}
func TestPermissionGovernanceInvalidQueryNeverCallsUpstream(t *testing.T) {
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
	defer server.Close()
	for _, q := range []PermissionAuditQuery{{Limit: 101}, {BeforeID: "1e18"}, {TargetUserID: "../secret"}, {ActorID: "9223372036854775808"}, {Action: "raw.dump"}, {FromTime: "2026-11-25T00:00:00Z"}, {FromTime: "2026-11-26T00:00", ToTime: "2026-11-25T00:00"}} {
		if _, err := New(server.URL).AdminPermissionAudit(context.Background(), "token", q); err == nil {
			t.Errorf("accepted %+v", q)
		}
	}
	if called {
		t.Fatal("invalid query reached upstream")
	}
}
func TestPermissionGovernanceRejectsUnsafeAuditPayload(t *testing.T) {
	for _, body := range []string{
		strings.Replace(governanceAudit, `"auditId":"1761100000000000001"`, `"auditId":1761100000000000001`, 1),
		strings.Replace(governanceAudit, "feature.save", "=HYPERLINK(secret)", 1),
		strings.Replace(governanceAudit, `"targetId":"1761100000000000002"`, `"targetId":"=COMMAND()"`, 1),
		strings.Replace(governanceAudit, `"nextBeforeId":"1761100000000000001"`, `"nextBeforeId":"9"`, 1),
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{"code":200,"data":`+body+`}`) }))
		result, err := New(server.URL).AdminPermissionAuditExport(context.Background(), "token", PermissionAuditQuery{})
		server.Close()
		if err == nil || result != nil {
			t.Fatalf("unsafe export %+v %v", result, err)
		}
	}
}
func TestPermissionGovernanceHandoverCountsAndLargeID(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/easyshare/permission/admin/handover/"+governanceLargeID+"/summary" {
			t.Error(r.URL.Path)
		}
		io.WriteString(w, `{"code":200,"data":{"userId":"1761100000000000001","status":"1","deptId":null,"permission":{"permissions":{"userId":"1761100000000000001"},"permissionSource":"inactive","baselineRevision":"3"},"adminScope":"none","assignedRoleCount":"2","assets":{"personalActiveFiles":"4","personalRegisteredBytes":"123"},"assetCoverage":"registered_metadata_only","transferSupported":false}}`)
	}))
	defer server.Close()
	result, err := New(server.URL).AdminPermissionHandoverSummary(context.Background(), "token", governanceLargeID)
	if err != nil || result.UserID != governanceLargeID || result.AssignedRoleCount != 2 || result.Assets.PersonalActiveFiles != 4 || *result.Permission.BaselineRevision != 3 {
		t.Fatalf("result %+v err %v", result, err)
	}
}
func TestPermissionGovernancePolicyMissingAndNullAreRejected(t *testing.T) {
	for _, body := range []string{`{"revision":1}`, strings.Replace(governancePolicy, `"knowledge":false`, `"knowledge":null`, 1), strings.Replace(governancePolicy, `"shared":false`, `"shared":true`, 1)} {
		var value PermissionBaseline
		// shared=true 在 drive=true 时有效，另构造缺 drive 的非法策略。
		if strings.Contains(body, `"shared":true`) {
			body = strings.Replace(body, `"drive":true`, `"drive":false`, 1)
		}
		if err := json.Unmarshal([]byte(body), &value); err == nil {
			t.Errorf("accepted %s", body)
		}
	}
}
