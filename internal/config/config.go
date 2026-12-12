// Package config reads Rydr's settings from environment variables. Nothing
// installation-specific lives in the code.
package config

import (
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"
)

// Config is the server configuration.
type Config struct {
	Listen  string // RYDR_LISTEN, default ":8080"
	DataDir string // RYDR_DATA, default "./data"
	// BaseURL is the public address (RYDR_BASE_URL), e.g. https://rydr.example.org.
	// It decides about secure cookies and the allowed origin of form posts.
	BaseURL *url.URL
	// Map tiles (RYDR_TILE_URL, RYDR_TILE_ATTRIBUTION).
	TileURL         string
	TileAttribution string
	// Zone is the time zone for files that don't record theirs (RYDR_TIMEZONE, else TZ, else the system's).
	Zone *time.Location
	// ClientIPHeader names a header with the real client address set by a trusted
	// proxy, e.g. "CF-Connecting-IP" behind a Cloudflare Tunnel (RYDR_CLIENT_IP_HEADER).
	ClientIPHeader string
}

// FromEnv reads the configuration.
func FromEnv() (*Config, error) {
	c := &Config{
		Listen:          env("RYDR_LISTEN", ":8080"),
		DataDir:         env("RYDR_DATA", "./data"),
		TileURL:         env("RYDR_TILE_URL", "https://tile.openstreetmap.org/{z}/{x}/{y}.png"),
		TileAttribution: env("RYDR_TILE_ATTRIBUTION", `&copy; <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a>`),
		ClientIPHeader:  os.Getenv("RYDR_CLIENT_IP_HEADER"),
		Zone:            time.Local,
	}
	if b := strings.TrimRight(os.Getenv("RYDR_BASE_URL"), "/"); b != "" {
		u, err := url.Parse(b)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return nil, fmt.Errorf("RYDR_BASE_URL must be an absolute URL like https://rydr.example.org, got %q", b)
		}
		c.BaseURL = u
	}
	tz := os.Getenv("RYDR_TIMEZONE")
	if tz == "" {
		tz = os.Getenv("TZ")
	}
	if tz != "" {
		z, err := time.LoadLocation(tz)
		if err != nil {
			return nil, fmt.Errorf("time zone %q: %w", tz, err)
		}
		c.Zone = z
	}
	return c, nil
}

// TileOrigin is the scheme and host of the tile server, for the content security policy.
func (c *Config) TileOrigin() string {
	u, err := url.Parse(strings.NewReplacer("{s}", "a", "{z}", "0", "{x}", "0", "{y}", "0", "{r}", "").Replace(c.TileURL))
	if err != nil || u.Host == "" {
		return ""
	}
	host := u.Host
	if strings.Contains(c.TileURL, "{s}.") {
		host = "*." + strings.SplitN(host, ".", 2)[1]
	}
	return u.Scheme + "://" + host
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
