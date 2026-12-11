package docker

import (
	"archive/tar"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/moby/moby/client"
)

// Exercise the real SDK wire format without pulling images or starting a VPN.
func TestEngineLifecycle(t *testing.T) {
	var created, copied, started atomic.Bool
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(path, "/_ping"):
			w.Header().Set("API-Version", "1.51")
			w.WriteHeader(http.StatusOK)
		case strings.Contains(path, "/images/") && strings.HasSuffix(path, "/json"):
			_, _ = io.WriteString(w, `{"Id":"fixture"}`)
		case r.Method == http.MethodDelete, strings.HasSuffix(path, "/containers/missing/json"):
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"message":"missing"}`)
		case strings.HasSuffix(path, "/containers/create"):
			var req struct {
				Image      string
				HostConfig struct{ NetworkMode string }
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Image != SingBoxImage ||
				req.HostConfig.NetworkMode != VPNNetwork || r.URL.Query().Get("name") != "singbox-test" {
				t.Errorf("invalid create request %+v: %v", req, err)
			}
			created.Store(true)
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"Id":"fixture"}`)
		case strings.HasSuffix(path, "/containers/fixture/archive"):
			reader := tar.NewReader(r.Body)
			h, err := reader.Next()
			if err != nil || h.Name != "sing-box.json" || h.Mode != 0600 || !created.Load() || r.URL.Query().Get("path") != "/tmp" {
				t.Errorf("invalid config archive: %v", err)
			}
			body, err := io.ReadAll(reader)
			if err != nil || string(body) != "{}" {
				t.Errorf("invalid fixture config: %v", err)
			}
			copied.Store(true)
			w.WriteHeader(http.StatusOK)
		case strings.HasSuffix(path, "/containers/fixture/start"):
			if !copied.Load() {
				t.Error("started before configuration was installed")
			}
			started.Store(true)
			w.WriteHeader(http.StatusNoContent)
		case strings.HasSuffix(path, "/containers/singbox-test/json"):
			_, _ = io.WriteString(w, `{"State":{"Status":"running","Running":true}}`)
		case strings.HasSuffix(path, "/containers/singbox-test/logs"):
			w.Header().Set("Content-Type", "application/vnd.docker.raw-stream")
			_, _ = w.Write([]byte{1, 0, 0, 0, 0, 0, 0, 2, 'o', 'k'})
		case strings.HasSuffix(path, "/containers/json"):
			if !strings.Contains(r.URL.Query().Get("filters"), "singbox-") {
				t.Error("missing container filter")
			}
			_, _ = io.WriteString(w, `[{"Names":["/singbox-test"],"State":"running"}]`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer daemon.Close()
	cli, err := client.New(client.WithHost("tcp://" + strings.TrimPrefix(daemon.URL, "http://")))
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()
	c := &Client{cli: cli}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if state, err := c.GetContainerStatus(ctx, "missing"); err != nil || state != "not_found" {
		t.Fatalf("unexpected status: %s (%v)", state, err)
	}
	if err := c.CreateSingBoxContainer(ctx, "test", []byte("{}")); err != nil || !started.Load() {
		t.Fatalf("create/start: %v", err)
	}
	if logs, err := c.GetContainerLogs(ctx, "singbox-test", 10); err != nil || logs != "ok" {
		t.Fatalf("logs %q: %v", logs, err)
	}
	if items, err := c.ListContainersByPrefix(ctx, "singbox-"); err != nil || len(items) != 1 || items[0].Name != "singbox-test" {
		t.Fatalf("list: %+v (%v)", items, err)
	}
}
