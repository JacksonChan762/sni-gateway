package accesscontrol

import (
	"context"
	"errors"
	"io"
	"log"
	"net/netip"
	"os"
	"sync/atomic"
	"time"

	"github.com/oschwald/maxminddb-golang"
)

const maxGeoIPFile = 64 << 20

type GeoStatus struct {
	State      string     `json:"state"`
	AutoUpdate bool       `json:"auto_update"`
	BuiltAt    *time.Time `json:"built_at,omitempty"`
	AgeSeconds int64      `json:"age_seconds"`
}

type geoSnapshot struct {
	reader   *maxminddb.Reader
	builtAt  time.Time
	expires  time.Time
	size     int64
	modified time.Time
}

type GeoIP struct {
	path       string
	maxAge     time.Duration
	autoUpdate bool
	active     atomic.Pointer[geoSnapshot]
}

func NewGeoIP(path string, maxAge time.Duration, autoUpdate ...bool) *GeoIP {
	return &GeoIP{path: path, maxAge: maxAge, autoUpdate: len(autoUpdate) > 0 && autoUpdate[0]}
}

func (g *GeoIP) Reload() error {
	if g.path == "" {
		return nil
	}
	f, err := os.Open(g.path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if old := g.active.Load(); old != nil && old.size == info.Size() && old.modified.Equal(info.ModTime()) {
		return nil
	}
	if !info.Mode().IsRegular() || info.Size() > maxGeoIPFile {
		return errors.New("GeoIP database must be a regular file up to 64 MiB")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxGeoIPFile+1))
	if err != nil {
		return err
	}
	if len(data) > maxGeoIPFile {
		return errors.New("GeoIP database exceeds 64 MiB")
	}
	// FromBytes keeps an immutable heap-backed copy, so readers holding the old
	// snapshot can finish safely while reload replaces it.
	reader, err := maxminddb.FromBytes(data)
	if err != nil {
		return err
	}
	if reader.Metadata.DatabaseType != "DBIP-Country-Lite" || reader.Metadata.IPVersion != 6 {
		return errors.New("expected a DB-IP Country Lite IPv4/IPv6 MMDB")
	}
	builtAt := time.Unix(int64(reader.Metadata.BuildEpoch), 0).UTC()
	now := time.Now()
	if reader.Metadata.BuildEpoch == 0 || builtAt.After(now.Add(24*time.Hour)) {
		return errors.New("invalid GeoIP database build timestamp")
	}
	if old := g.active.Load(); old != nil && builtAt.Before(old.builtAt) {
		return errors.New("GeoIP replacement is older than the active database")
	}
	if err := reader.Verify(); err != nil {
		return err
	}
	g.active.Store(&geoSnapshot{reader: reader, builtAt: builtAt, expires: builtAt.Add(g.maxAge), size: info.Size(), modified: info.ModTime()})
	return nil
}

func (g *GeoIP) Run(ctx context.Context, interval time.Duration) {
	if g.path == "" || interval <= 0 {
		return
	}
	client := geoHTTPClient()
	// Initial download is asynchronous; management stays available.
	var checkedMonth string
	for {
		wait := interval
		if err := g.Reload(); err != nil {
			log.Printf("Reload country database: %v", err)
		}
		if g.autoUpdate {
			now := time.Now().UTC()
			month := now.Format("2006-01")
			active := g.active.Load()
			if active != nil && now.Before(active.expires) && active.builtAt.Format("2006-01") == month {
				checkedMonth = month
			}
			if checkedMonth != month || active == nil || !now.Before(active.expires) {
				downloadedMonth, err := g.update(ctx, client, geoDownloadBase, now)
				if err != nil {
					if ctx.Err() == nil {
						log.Printf("Update country database: %v", err)
					}
					wait = min(interval, 15*time.Minute)
				} else if downloadedMonth == month {
					checkedMonth = month
				}
			}
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (g *GeoIP) Country(ip netip.Addr) string {
	active := g.active.Load()
	if active == nil || !ip.IsValid() || !time.Now().Before(active.expires) {
		return ""
	}
	var result struct {
		Country struct {
			Code string `maxminddb:"iso_code"`
		} `maxminddb:"country"`
	}
	if err := active.reader.Lookup(ip.Unmap().AsSlice(), &result); err != nil || !validCountry(result.Country.Code) {
		return ""
	}
	return result.Country.Code
}

func (g *GeoIP) Status() GeoStatus {
	if g.path == "" {
		return GeoStatus{State: "not_configured", AutoUpdate: g.autoUpdate}
	}
	active := g.active.Load()
	if active == nil {
		return GeoStatus{State: "unavailable", AutoUpdate: g.autoUpdate}
	}
	now := time.Now()
	status := GeoStatus{State: "ready", AutoUpdate: g.autoUpdate, BuiltAt: &active.builtAt, AgeSeconds: max(0, int64(now.Sub(active.builtAt)/time.Second))}
	if !now.Before(active.expires) {
		status.State = "stale"
	}
	return status
}
