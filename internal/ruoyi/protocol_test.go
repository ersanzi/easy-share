package ruoyi

import (
	"net/http"
	"strings"
	"testing"
)

func TestSetAuthHeaders(t *testing.T) {
	req, err := http.NewRequest(http.MethodGet, "http://example.com/test", nil)
	if err != nil {
		t.Fatal(err)
	}
	SetAuthHeaders(req, "jwt-token")
	if got := req.Header.Get("Authorization"); got != "Bearer jwt-token" {
		t.Fatalf("Authorization = %q, want Bearer jwt-token", got)
	}
	if got := req.Header.Get("clientid"); got != PCClientID {
		t.Fatalf("clientid = %q, want %q", got, PCClientID)
	}

	anon, _ := http.NewRequest(http.MethodGet, "http://example.com/anon", nil)
	SetAuthHeaders(anon, "")
	if got := anon.Header.Get("Authorization"); got != "" {
		t.Fatalf("expected empty Authorization, got %q", got)
	}
	if got := anon.Header.Get("clientid"); got != PCClientID {
		t.Fatalf("clientid = %q, want %q", got, PCClientID)
	}
}

func TestDecodeEnvelopeAndUnmarshalData(t *testing.T) {
	env, err := DecodeEnvelope(strings.NewReader(`{"code":200,"msg":"ok","data":{"name":"easyshare"}}`), 0)
	if err != nil {
		t.Fatalf("DecodeEnvelope unexpected error: %v", err)
	}
	if env.Code != 200 || !env.HasData() {
		t.Fatalf("unexpected envelope: %+v", env)
	}
	var payload struct {
		Name string `json:"name"`
	}
	if err := env.UnmarshalData(&payload); err != nil {
		t.Fatalf("UnmarshalData error: %v", err)
	}
	if payload.Name != "easyshare" {
		t.Fatalf("payload.Name = %q, want easyshare", payload.Name)
	}

	nullEnv, err := DecodeEnvelope(strings.NewReader(`{"code":200,"msg":"ok","data":null}`), 1024)
	if err != nil {
		t.Fatalf("DecodeEnvelope null data error: %v", err)
	}
	if nullEnv.HasData() {
		t.Fatalf("expected HasData=false for null data")
	}

	if _, err := DecodeEnvelope(strings.NewReader(`not-json`), 1024); err == nil {
		t.Fatalf("expected error for invalid JSON")
	}
}
