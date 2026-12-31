// Package config reads the engine's configuration from the environment.
package config

import (
	"fmt"
	"net/url"
	"os"
	"strings"
)

// Config is the runtime configuration.
type Config struct {
	ContentDir string
	DataDir    string
	Listen     string
	// BaseURL is the public origin, e.g. https://card.example.org (no path).
	BaseURL *url.URL
	// Dev relaxes nothing security-relevant; it only logs outgoing mail
	// instead of sending it when no SMTP server is configured.
	Dev bool

	SMTP       SMTP
	OwnerEmail string // where reminders go; empty disables them
	GeoIPDB    string // optional MaxMind-format city or country database
	// ProxySecret, if set, is what the reverse proxy sends in X-Passcard-Proxy;
	// only requests that carry it may name the visitor's address in
	// X-Forwarded-For.
	ProxySecret string
}

// SMTP is the outgoing mail server.
type SMTP struct {
	Host, Port, User, Pass, From string
}

// Enabled reports whether mail can be sent.
func (s SMTP) Enabled() bool { return s.Host != "" && s.From != "" }

// FromEnv reads PASSCARD_* variables.
func FromEnv() (*Config, error) {
	c := &Config{
		ContentDir: env("PASSCARD_CONTENT", "/content"),
		DataDir:    env("PASSCARD_DATA", "/data"),
		Listen:     env("PASSCARD_LISTEN", ":8080"),
		Dev:        os.Getenv("PASSCARD_DEV") == "1",
		SMTP: SMTP{
			Host: os.Getenv("PASSCARD_SMTP_HOST"),
			Port: env("PASSCARD_SMTP_PORT", "587"),
			User: os.Getenv("PASSCARD_SMTP_USER"),
			Pass: os.Getenv("PASSCARD_SMTP_PASS"),
			From: os.Getenv("PASSCARD_SMTP_FROM"),
		},
		OwnerEmail:  os.Getenv("PASSCARD_OWNER_EMAIL"),
		GeoIPDB:     os.Getenv("PASSCARD_GEOIP_DB"),
		ProxySecret: os.Getenv("PASSCARD_PROXY_SECRET"),
	}
	u, err := ParseBaseURL(env("PASSCARD_BASE_URL", "http://localhost:8080"))
	if err != nil {
		return nil, err
	}
	c.BaseURL = u
	return c, nil
}

// ParseBaseURL validates a public origin. Plain http is allowed only for localhost.
func ParseBaseURL(s string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimRight(s, "/"))
	if err != nil || u.Host == "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" {
		return nil, fmt.Errorf("PASSCARD_BASE_URL must be an origin like https://card.example.org, got %q", s)
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1")) {
		return nil, fmt.Errorf("PASSCARD_BASE_URL must use https (http only for localhost), got %q", s)
	}
	u.Path = ""
	return u, nil
}

// Secure reports whether cookies should carry the Secure attribute.
func (c *Config) Secure() bool { return c.BaseURL.Scheme == "https" }

// Origin is the base URL as a string without trailing slash.
func (c *Config) Origin() string { return c.BaseURL.String() }

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
