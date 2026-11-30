package accesscontrol

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestControlDDiscoveryAndUnverifiedRecords(t *testing.T) {
	ctx := context.Background()
	manager, err := New(ctx, &testStore{}, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	settings := DefaultSettings()
	settings.Enabled = true
	settings.Manual = []ManualEntry{{Network: "192.0.2.2"}}
	settings.ControlD.Enabled = true
	settings.ControlD.EndpointIDs = []string{"chosen"}
	if _, err := manager.Update(ctx, 1, settings); err != nil {
		t.Fatal(err)
	}
	requested := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requested <- r.URL.RequestURI()
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer secret-token" {
			t.Error("expected authenticated read-only request")
		}
		switch r.URL.Path {
		case "/devices":
			_, _ = w.Write([]byte(`{"success":true,"body":{"devices":[{"PK":"chosen","name":"Laptop","resolvers":{"uid":"private-resolver"}},{"PK":"other","name":"Other"}]}}`))
		case "/access":
			_, _ = w.Write([]byte(`{"success":true,"body":{"ips":[{"ip":"192.0.2.7","status":1,"ts":123456}]}}`))
		}
	}))
	defer server.Close()
	control := NewControlD(manager, "secret-token")
	control.base = server.URL
	devices, err := control.Devices(ctx)
	if err != nil || len(devices) != 2 || devices[0].ID != "chosen" {
		t.Fatalf("devices = %+v, %v", devices, err)
	}
	if err := control.Probe(ctx); err == nil {
		t.Fatal("probe ignored global cooldown after discovery")
	}
	control.available = time.Time{}
	if err := control.Probe(ctx); err != nil {
		t.Fatal(err)
	}
	if got := control.Status(); got.State != "unverified" || got.LastSuccessful == nil {
		t.Fatalf("diagnostic status = %+v", got)
	}
	if manager.Allowed(netip.MustParseAddr("192.0.2.7")) {
		t.Fatal("ambiguous record granted access")
	}
	if manager.Allowed(netip.MustParseAddr("192.0.2.9")) {
		t.Fatal("unknown source granted access")
	}
	if !manager.Allowed(netip.MustParseAddr("192.0.2.2")) {
		t.Fatal("manual access was lost")
	}
	if len(requested) != 2 || <-requested != "/devices" || <-requested != "/access?device_id=chosen" {
		t.Fatal("unexpected provider requests")
	}
}

func TestControlDBackoffAndErrorRedaction(t *testing.T) {
	ctx := context.Background()
	manager, err := New(ctx, &testStore{}, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "46")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte("secret-token must be redacted"))
	}))
	defer server.Close()
	control := NewControlD(manager, "secret-token")
	control.base = server.URL
	now := time.Now()
	if _, err := control.Devices(ctx); err == nil || strings.Contains(err.Error(), "secret-token") {
		t.Fatalf("provider error = %v", err)
	}
	if control.available.Before(now.Add(46 * time.Second)) {
		t.Fatal("provider Retry-After was ignored")
	}
	if _, err := control.Devices(ctx); err == nil {
		t.Fatal("immediate retry was allowed")
	}
}
