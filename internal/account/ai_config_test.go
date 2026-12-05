package account

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// 管理员配置跨 Go 控制面边界不丢模型字段，也不能把未填密钥替换为掩码。
func TestAiConfigReadAndSaveModelContract(t *testing.T) {
	var saved AiConfigSave
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/easyshare/service/ai-config" || r.Header.Get("Authorization") != "Bearer admin-token" {
			t.Errorf("unexpected authenticated request: %s %s", r.Method, r.URL.Path)
		}
		if r.Method == http.MethodPut {
			if err := json.NewDecoder(r.Body).Decode(&saved); err != nil {
				t.Errorf("decode save: %v", err)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":200,"data":{"llmBaseUrl":"https://chat.example/v1","llmModel":"chat","apiKeySet":true,"apiKeyMasked":"****1234","embeddingBaseUrl":"https://embedding.example/v1","embeddingModel":"embedding","embeddingDim":1536,"embeddingApiKeySet":true,"embeddingApiKeyMasked":"****5678","rerankModel":"rerank","rerankApiKeySet":true,"rerankApiKeyMasked":"****9012","pushed":true}}`))
	}))
	defer server.Close()
	client := New(server.URL)
	read, err := client.AiConfig(context.Background(), "admin-token")
	if err != nil {
		t.Fatal(err)
	}
	if !read.ApiKeySet || !read.EmbeddingApiKeySet || !read.RerankApiKeySet || read.EmbeddingDim == nil || *read.EmbeddingDim != 1536 {
		t.Fatalf("missing masked model configuration: %+v", read)
	}
	dim := 1536
	result, err := client.SetAiConfig(context.Background(), "admin-token", AiConfigSave{
		LlmBaseUrl: read.LlmBaseUrl, LlmModel: read.LlmModel,
		EmbeddingBaseUrl: read.EmbeddingBaseUrl, EmbeddingModel: read.EmbeddingModel, EmbeddingDim: &dim,
		RerankModel: read.RerankModel,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Pushed || saved.EmbeddingModel != "embedding" || saved.EmbeddingDim == nil || *saved.EmbeddingDim != 1536 || saved.RerankModel != "rerank" {
		t.Fatalf("model configuration not transmitted: %+v", saved)
	}
	if saved.LlmApiKey != "" || saved.EmbeddingApiKey != "" || saved.RerankApiKey != "" {
		t.Fatal("empty key fields must remain empty for server-side retention")
	}
}
