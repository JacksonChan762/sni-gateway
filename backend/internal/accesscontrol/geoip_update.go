package accesscontrol

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

const geoDownloadBase = "https://download.db-ip.com/free/"

var errGeoNotFound = errors.New("country database release unavailable")

func geoHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 90 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 || req.URL.Scheme != "https" || req.URL.Host != "download.db-ip.com" {
				return errors.New("unexpected country database redirect")
			}
			return nil
		},
	}
}

// update tries the current release first, then the previous month only when
// the current release has not been published. Failed updates never replace data.
func (g *GeoIP) update(ctx context.Context, client *http.Client, base string, now time.Time) (string, error) {
	for i, month := range geoReleaseMonths(now) {
		if i == 1 {
			active := g.active.Load()
			if active != nil && now.Before(active.expires) && active.builtAt.UTC().Format("2006-01") == month {
				return month, nil
			}
		}
		if err := g.download(ctx, client, base+"dbip-country-lite-"+month+".mmdb.gz"); err != nil {
			if errors.Is(err, errGeoNotFound) {
				continue
			}
			return "", err
		}
		return month, nil
	}
	return "", errGeoNotFound
}

func geoReleaseMonths(now time.Time) []string {
	first := time.Date(now.UTC().Year(), now.UTC().Month(), 1, 0, 0, 0, 0, time.UTC)
	return []string{first.Format("2006-01"), first.AddDate(0, -1, 0).Format("2006-01")}
}

func (g *GeoIP) download(ctx context.Context, client *http.Client, url string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "sni-gateway-country-db/1")
	req.Header.Set("Accept-Encoding", "identity")
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return errGeoNotFound
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("country database download returned HTTP %d", res.StatusCode)
	}
	if res.ContentLength > maxGeoIPFile {
		return errors.New("compressed country database exceeds 64 MiB")
	}
	compressed := &io.LimitedReader{R: res.Body, N: maxGeoIPFile + 1}
	z, err := gzip.NewReader(compressed)
	if err != nil {
		return fmt.Errorf("invalid compressed country database: %w", err)
	}
	defer z.Close()
	if err := os.MkdirAll(filepath.Dir(g.path), 0755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(g.path), ".country-*.mmdb")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	n, err := io.Copy(f, io.LimitReader(z, maxGeoIPFile+1))
	if err != nil {
		return err
	}
	if n > maxGeoIPFile || compressed.N == 0 {
		return errors.New("country database exceeds 64 MiB")
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	candidate := NewGeoIP(f.Name(), g.maxAge)
	if err := candidate.Reload(); err != nil {
		return fmt.Errorf("downloaded country database failed validation: %w", err)
	}
	next := candidate.active.Load()
	if next == nil || !time.Now().Before(next.expires) {
		return errors.New("downloaded country database is stale")
	}
	if old := g.active.Load(); old != nil && next.builtAt.Before(old.builtAt) {
		return errors.New("downloaded country database is older than the active database")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), g.path); err != nil {
		return err
	}
	g.active.Store(next)
	return nil
}
