package plugin

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestPluginStaticRequestsAreBoundedAndPrivate(t *testing.T) {
	manager := installedPlugin(t, "example")
	handler := manager.HTTPHandler(fstest.MapFS{})
	for _, name := range []string{"manifest.json", "./manifest.json", "assets/../manifest.json", "index.html:stream", "../example/index.html"} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/plugins/example/"+name, nil))
		if response.Code != http.StatusNotFound {
			t.Errorf("private/unsafe path %q returned %d", name, response.Code)
		}
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodHead, "/plugins/example/index.html", nil))
	if response.Code != http.StatusOK || response.Body.Len() != 0 {
		t.Fatalf("HEAD returned code %d and %d body bytes", response.Code, response.Body.Len())
	}
	request := httptest.NewRequest(http.MethodGet, "/plugins/example/index.html", nil)
	request.Header.Set("Range", "bytes=0-3")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusPartialContent || response.Body.String() != "<h1>" {
		t.Fatalf("range returned %d %q", response.Code, response.Body.String())
	}
}

type discardedResponse struct{ header http.Header }

func (w discardedResponse) Header() http.Header          { return w.header }
func (discardedResponse) WriteHeader(int)                {}
func (discardedResponse) Write(data []byte) (int, error) { return io.Discard.Write(data) }

func BenchmarkPluginStaticHead(b *testing.B) {
	manager, err := NewManager(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	dir := manager.pluginDir("example")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(`{"id":"example","name":"example","version":"1.0.0"}`), 0o600); err != nil {
		b.Fatal(err)
	}
	file, err := os.Create(filepath.Join(dir, "index.html"))
	if err != nil {
		b.Fatal(err)
	}
	if err := file.Truncate(16 << 20); err != nil {
		b.Fatal(err)
	}
	if err := file.Close(); err != nil {
		b.Fatal(err)
	}
	manager.entries["example"] = Entry{ID: "example", Version: "1.0.0"}
	handler := manager.HTTPHandler(fstest.MapFS{})
	request := httptest.NewRequest(http.MethodHead, "/plugins/example/index.html", nil)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		handler.ServeHTTP(discardedResponse{make(http.Header)}, request)
	}
}
