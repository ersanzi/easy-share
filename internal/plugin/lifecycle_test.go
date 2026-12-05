package plugin

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func pluginPackage(t *testing.T, id string, permissions ...string) []byte {
	t.Helper()
	var data bytes.Buffer
	writer := zip.NewWriter(&data)
	manifest, _ := json.Marshal(Manifest{ID: id, Name: id, Version: "1.0.0", Permissions: permissions})
	for name, content := range map[string][]byte{"manifest.json": manifest, "index.html": []byte("<h1>plugin</h1>")} {
		file, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func installedPlugin(t *testing.T, id string, permissions ...string) *Manager {
	t.Helper()
	manager, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.InstallBytes(pluginPackage(t, id, permissions...), ""); err != nil {
		t.Fatal(err)
	}
	return manager
}

func TestPluginDisabledAndUnknownCannotInvoke(t *testing.T) {
	manager := installedPlugin(t, "example", PermStorage, PermNotification)
	registry := NewRegistry()
	called := 0
	registry.Register("ping", "", func(json.RawMessage) (any, error) { called++; return true, nil })
	registry.Register("notify", PermNotification, func(json.RawMessage) (any, error) { called++; return true, nil })
	if _, err := manager.InvokeFor(registry, "example", "ping", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	if err := manager.SetDisabled("example", true); err != nil {
		t.Fatal(err)
	}
	for _, api := range []string{"ping", "notify", "storage.set"} {
		if _, err := manager.InvokeFor(registry, "example", api, json.RawMessage(`{"key":"test","value":1}`)); err == nil {
			t.Errorf("disabled plugin invoked %s", api)
		}
	}
	if _, err := manager.InvokeFor(registry, "missing", "ping", json.RawMessage(`{}`)); err == nil {
		t.Error("unknown plugin invoked host capability")
	}
	if called != 1 {
		t.Errorf("host capability called %d times, want 1", called)
	}
	if err := manager.SetDisabled("example", false); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.InvokeFor(registry, "example", "notify", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
}

func TestPluginConcurrentStorageKeepsAllKeys(t *testing.T) {
	manager := installedPlugin(t, "example", PermStorage)
	registry := NewRegistry()
	var workers sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 40; i++ {
		workers.Add(1)
		go func(i int) {
			defer workers.Done()
			<-start
			args := json.RawMessage(fmt.Sprintf(`{"key":"key-%02d","value":%d}`, i, i))
			if _, err := manager.InvokeFor(registry, "example", "storage.set", args); err != nil {
				t.Errorf("storage.set: %v", err)
			}
		}(i)
	}
	close(start)
	workers.Wait()
	keys, err := manager.InvokeFor(registry, "example", "storage.keys", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := len(keys.([]string)); got != 40 {
		t.Fatalf("retained %d keys after 40 successful writes", got)
	}
	for i := 0; i < 40; i++ {
		value, err := manager.InvokeFor(registry, "example", "storage.get", json.RawMessage(fmt.Sprintf(`{"key":"key-%02d"}`, i)))
		if err != nil {
			t.Fatal(err)
		}
		if string(value.(json.RawMessage)) != fmt.Sprint(i) {
			t.Fatalf("wrong value for key %d: %s", i, value)
		}
	}
}

func TestPluginFailedSwapPreservesOldVersion(t *testing.T) {
	root := t.TempDir()
	final := filepath.Join(root, "example")
	if err := os.Mkdir(final, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(final, "index.html"), []byte("old-version"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := swapIn(final, filepath.Join(root, "missing-staging")); err == nil {
		t.Fatal("missing staged version was installed")
	}
	data, err := os.ReadFile(filepath.Join(final, "index.html"))
	if err != nil || string(data) != "old-version" {
		t.Fatalf("failed upgrade removed old plugin: data=%q err=%v", data, err)
	}
}

func TestPluginCorruptStorageIsPreserved(t *testing.T) {
	for _, corrupt := range []string{`{"important-draft":`, `null`} {
		t.Run(corrupt, func(t *testing.T) {
			testPluginCorruptStorageIsPreserved(t, []byte(corrupt))
		})
	}
}

func testPluginCorruptStorageIsPreserved(t *testing.T, corrupt []byte) {
	t.Helper()
	manager := installedPlugin(t, "example", PermStorage)
	path := manager.kvPath("example")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.InvokeFor(NewRegistry(), "example", "storage.set", json.RawMessage(`{"key":"new","value":1}`)); err == nil {
		t.Fatal("corrupt user data silently replaced")
	}
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(data, corrupt) {
		t.Fatalf("original data lost: data=%q err=%v", data, err)
	}
}

func TestPluginPackageAcceptsDirectoriesAndRejectsEscapes(t *testing.T) {
	for _, name := range []string{"assets/", "..", "../escape", "assets/../../escape", "C:escape", "assets/file:stream"} {
		t.Run(strings.ReplaceAll(name, "/", "_"), func(t *testing.T) {
			var data bytes.Buffer
			writer := zip.NewWriter(&data)
			file, err := writer.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := file.Write(nil); err != nil {
				t.Fatal(err)
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			reader, err := zip.NewReader(bytes.NewReader(data.Bytes()), int64(data.Len()))
			if err != nil {
				t.Fatal(err)
			}
			err = extractZip(reader, t.TempDir())
			if name == "assets/" && err != nil {
				t.Fatalf("ordinary directory entry rejected: %v", err)
			}
			if name != "assets/" && err == nil {
				t.Fatalf("unsafe entry %q extracted", name)
			}
		})
	}
}
