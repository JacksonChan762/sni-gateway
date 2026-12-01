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
