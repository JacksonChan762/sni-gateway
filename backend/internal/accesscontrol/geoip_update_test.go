package accesscontrol

import (
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestGeoReleaseMonths(t *testing.T) {
	for _, tc := range []struct {
		date string
		want []string
	}{
		{"2026-01-31", []string{"2026-01", "2025-12"}},
		{"2026-03-31", []string{"2026-03", "2026-02"}},
	} {
		now, _ := time.Parse("2006-01-02", tc.date)
		if got := geoReleaseMonths(now); !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("release months = %v, want %v", got, tc.want)
		}
	}
}

func TestGeoDownloadFallbackAndInvalidDatabasePreserved(t *testing.T) {
	requested := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requested <- r.URL.Path
		if r.URL.Path == "/dbip-country-lite-2026-01.mmdb.gz" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		z := gzip.NewWriter(w)
		_, _ = z.Write([]byte("not an MMDB"))
		_ = z.Close()
	}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "country.mmdb")
	if err := os.WriteFile(path, []byte("original database"), 0600); err != nil {
		t.Fatal(err)
	}
	geo := NewGeoIP(path, 45*24*time.Hour, true)
	_, err := geo.update(context.Background(), server.Client(), server.URL+"/", time.Date(2026, 1, 31, 0, 0, 0, 0, time.UTC))
	if err == nil {
		t.Fatal("invalid MMDB accepted")
	}
	if len(requested) != 2 || <-requested != "/dbip-country-lite-2026-01.mmdb.gz" || <-requested != "/dbip-country-lite-2025-12.mmdb.gz" {
		t.Fatal("unexpected fallback requests")
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "original database" {
		t.Fatalf("existing database changed: %q, %v", data, err)
	}
	matches, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".country-*.mmdb"))
	if err != nil || len(matches) != 0 {
		t.Fatalf("temporary file leaked: %v, %v", matches, err)
	}
}

func TestFallbackReusesOnlyUsablePreviousMonth(t *testing.T) {
	now := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	for _, fresh := range []bool{true, false} {
		calls := make(chan string, 4)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls <- r.URL.Path; http.NotFound(w, r) }))
		g := NewGeoIP(filepath.Join(t.TempDir(), "country.mmdb"), 45*24*time.Hour, true)
		expires := now
		if fresh {
			expires = now.Add(time.Hour)
		}
		g.active.Store(&geoSnapshot{builtAt: now.AddDate(0, -1, 0), expires: expires})
		for i := 0; i < 2; i++ {
			month, err := g.update(context.Background(), server.Client(), server.URL+"/", now)
			if fresh && (err != nil || month != "2026-01") {
				t.Fatal(month, err)
			}
			if !fresh && err == nil {
				t.Fatal("expired fallback reused")
			}
		}
		server.Close()
		close(calls)
		var paths []string
		for path := range calls {
			paths = append(paths, path)
		}
		current, prior := "/dbip-country-lite-2026-02.mmdb.gz", "/dbip-country-lite-2026-01.mmdb.gz"
		want := []string{current, current}
		if !fresh {
			want = []string{current, prior, current, prior}
		}
		if !reflect.DeepEqual(paths, want) {
			t.Fatal(paths)
		}
	}
}
