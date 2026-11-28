package geoip

import (
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/oschwald/maxminddb-golang"
)

// dbSource describes one downloadable MMDB database.
type dbSource struct {
	file         string
	url          string
	databaseType string
	probeIP      string
}

// sources lists the databases to download with their canonical URLs (AI.md
// PART 19 "Database Sources"). AI.md is the source of truth for these URLs.
// Manager.mirrorBase lets tests use a local host.
func sources() []dbSource {
	return []dbSource{
		{fileASN, "https://github.com/sapics/ip-location-db/releases/download/latest/iptoasn-asn.mmdb", "asn ipv4", "8.8.8.8"},
		{fileCountry, "https://github.com/sapics/ip-location-db/releases/download/latest/iptoasn-country.mmdb", "country ipvAll", "8.8.8.8"},
		{fileCityV4, "https://github.com/sapics/ip-location-db/releases/download/latest/dbip-city-ipv4.mmdb", "city ipv4", "8.8.8.8"},
		{fileCityV6, "https://github.com/sapics/ip-location-db/releases/download/latest/dbip-city-ipv6.mmdb", "city ipv6", "2001:4860:4860::8888"},
	}
}

// resolveURL returns the download URL for src, honoring a configured mirror
// base host when set.
func (m *Manager) resolveURL(src dbSource) string {
	if m.mirrorBase != "" {
		return m.mirrorBase + "/" + src.file
	}
	return src.url
}

// Update downloads every enabled database into the GeoIP directory and reloads
// the open readers. It implements the scheduler's geoip_update task (AI.md
// PART 18/19). Downloads are atomic (temp file + rename); a per-file failure is
// logged and does not abort the remaining databases. It returns an error only
// when nothing downloaded and at least one attempt failed.
func (m *Manager) Update(ctx context.Context) error {
	if !m.cfg.Enabled {
		return nil
	}
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		return fmt.Errorf("create geoip dir: %w", err)
	}
	client := &http.Client{Timeout: 10 * time.Minute}

	var firstErr error
	downloaded := 0
	for _, src := range sources() {
		dest := filepath.Join(m.dir, src.file)
		if err := downloadValidatedFile(ctx, client, m.resolveURL(src), dest, src.databaseType, src.probeIP, m.validateDatabase); err != nil {
			log.Printf("geoip: update %s failed: %v", src.file, err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		downloaded++
	}

	var stampErr error
	if downloaded == len(sources()) {
		stamp := []byte(time.Now().UTC().Format(time.RFC3339) + "\n")
		stampErr = atomicWrite(filepath.Join(m.dir, ".last_updated"), stamp, 0o600)
	}
	m.Load()
	if stampErr != nil {
		return fmt.Errorf("write geoip update timestamp: %w", stampErr)
	}

	if downloaded == 0 && firstErr != nil {
		return firstErr
	}
	return nil
}

// downloadFile fetches url and writes it to dest atomically (temp file in the
// same directory, then rename). The temp file is removed on any failure.
func downloadFile(ctx context.Context, client *http.Client, url, dest string) error {
	return downloadValidatedFile(ctx, client, url, dest, "", "", nil)
}

func downloadValidatedFile(ctx context.Context, client *http.Client, url, dest, databaseType, probeIP string, validate func(string, string, string) error) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status %d", resp.StatusCode)
	}

	tmp, err := os.CreateTemp(filepath.Dir(dest), ".geoip-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	if _, err := io.Copy(tmp, resp.Body); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	info, err := os.Stat(tmpName)
	if err != nil {
		return err
	}
	if info.Size() == 0 {
		return fmt.Errorf("downloaded database is empty")
	}
	if databaseType != "" {
		if validate == nil {
			return fmt.Errorf("MMDB validator is not configured")
		}
		if err := validate(tmpName, databaseType, probeIP); err != nil {
			return fmt.Errorf("invalid MMDB database: %w", err)
		}
	}
	return os.Rename(tmpName, dest)
}

func validateMMDB(path, expectedType, probeAddress string) error {
	reader, err := maxminddb.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = reader.Close() }()
	metadata := reader.Metadata
	if metadata.DatabaseType != expectedType {
		return fmt.Errorf("database_type %q, want %q", metadata.DatabaseType, expectedType)
	}
	now := uint(time.Now().Unix())
	if metadata.BuildEpoch < 946684800 || metadata.BuildEpoch > now+86400 {
		return fmt.Errorf("build_epoch %d is outside the sane range", metadata.BuildEpoch)
	}
	if metadata.NodeCount == 0 {
		return fmt.Errorf("node_count is zero")
	}
	if metadata.RecordSize != 24 && metadata.RecordSize != 28 && metadata.RecordSize != 32 {
		return fmt.Errorf("record_size %d is unsupported", metadata.RecordSize)
	}
	ip := net.ParseIP(probeAddress)
	if ip == nil {
		return fmt.Errorf("invalid validation address %q", probeAddress)
	}
	var record map[string]interface{}
	if err := reader.Lookup(ip, &record); err != nil {
		return fmt.Errorf("lookup %s: %w", probeAddress, err)
	}
	return nil
}

func atomicWrite(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".geoip-stamp-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpPath, path)
}
