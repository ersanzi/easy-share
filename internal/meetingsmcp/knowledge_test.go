package meetingsmcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"easyshare/internal/knowledge"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func connectedMCP(t *testing.T, lookup SessionLookup) (*mcp.ClientSession, context.Context) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	server, err := New(Options{Version: "test", Lookup: lookup}).Connect(ctx, serverTransport)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	client, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, clientTransport)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client, ctx
}

func resultText(result *mcp.CallToolResult) string {
	var text strings.Builder
	for _, block := range result.Content {
		if content, ok := block.(*mcp.TextContent); ok {
			text.WriteString(content.Text)
		}
	}
	return text.String()
}

func TestKnowledgeQueryUsesDesktopIdentityAndCitations(t *testing.T) {
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-user" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var request map[string]any
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		if r.URL.Path != "/query" || request["question"] != "报销标准" || len(request) != 1 {
			t.Errorf("unexpected query: %s %v", r.URL.Path, request)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"answer":"上限五千元","contexts":[{"file_id":"1876001234567890123","version_id":"version-1","filename":"报销制度.pdf","text":"单笔上限五千元"}]}`))
	}))
	defer remote.Close()
	client, ctx := connectedMCP(t, func() (knowledge.Session, error) {
		return knowledge.Session{ServerURL: remote.URL, Token: "fixture-user"}, nil
	})
	result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "query_knowledge", Arguments: map[string]any{"question": "报销标准"}})
	if err != nil {
		t.Fatal(err)
	}
	if result.IsError || !strings.Contains(resultText(result), "报销制度.pdf") || !strings.Contains(resultText(result), "上限五千元") {
		t.Fatalf("query result: %v %s", result.IsError, resultText(result))
	}
	data, err := json.Marshal(result.StructuredContent)
	if err != nil || !strings.Contains(string(data), "1876001234567890123") || strings.Contains(string(data), "fixture-user") {
		t.Fatalf("wrong structured citations: %s %v", data, err)
	}
}

func TestKnowledgeQueryRejectsLoggedOutAndChangedIdentity(t *testing.T) {
	t.Run("logged-out", func(t *testing.T) {
		client, ctx := connectedMCP(t, func() (knowledge.Session, error) { return knowledge.Session{}, errors.New("请登录") })
		result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "query_knowledge", Arguments: map[string]any{"question": "报销标准"}})
		if err != nil || !result.IsError {
			t.Fatalf("logged-out query: result=%v err=%v", result, err)
		}
	})
	t.Run("changed-identity", func(t *testing.T) {
		var mu sync.Mutex
		token := "before"
		remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			token = "after"
			mu.Unlock()
			_, _ = w.Write([]byte(`{"answer":"old-private-answer","contexts":[]}`))
		}))
		defer remote.Close()
		client, ctx := connectedMCP(t, func() (knowledge.Session, error) {
			mu.Lock()
			defer mu.Unlock()
			return knowledge.Session{ServerURL: remote.URL, Token: token}, nil
		})
		result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "query_knowledge", Arguments: map[string]any{"question": "报销标准"}})
		if err != nil || !result.IsError || strings.Contains(resultText(result), "old-private-answer") {
			t.Fatalf("old account answer leaked: result=%v err=%v", result, err)
		}
	})
}
