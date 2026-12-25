// Package config reads the ANNOUNCE_* environment variables.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	_ "time/tzdata" // the image has no time zone files
)

// Config is the validated configuration.
type Config struct {
	// Port is LISTEN_PORT: Kubernetes sets ANNOUNCE_PORT=tcp://… itself for a
	// Service named announce.
	Port string
	// Demo serves made-up messages from memory, without login.
	Demo bool
	// DataFile holds everything.
	DataFile string
	// Location is the time zone of the dates people type and read.
	Location *time.Location

	// PublicURL is the address users open, e.g. https://announce.example.
	PublicURL    string
	Issuer       string
	ClientID     string
	ClientSecret string
	// AdminGroup is the only group allowed to edit.
	AdminGroup string
	// Webhook is the Discord channel's. Empty: admins set it in the page.
	Webhook string
}

// Load reads the configuration and reports every problem at once.
func Load(getenv func(string) string) (Config, error) {
	get := func(name, fallback string) string {
		if v := strings.TrimSpace(getenv("ANNOUNCE_" + name)); v != "" {
			return v
		}
		return fallback
	}
	c := Config{
		Port:         get("LISTEN_PORT", "8080"),
		Demo:         get("DEMO", "false") == "true",
		DataFile:     get("DATA_FILE", "/data/announce.json"),
		PublicURL:    strings.TrimRight(get("PUBLIC_URL", ""), "/"),
		Issuer:       strings.TrimRight(get("OIDC_ISSUER", ""), "/"),
		ClientID:     get("OIDC_CLIENT_ID", ""),
		ClientSecret: get("OIDC_CLIENT_SECRET", ""),
		AdminGroup:   get("ADMIN_GROUP", ""),
		Webhook:      get("DISCORD_WEBHOOK", ""),
	}
	var errs []error
	var err error
	if c.Location, err = time.LoadLocation(get("TIMEZONE", "Europe/Paris")); err != nil {
		errs = append(errs, fmt.Errorf("ANNOUNCE_TIMEZONE: %w", err))
	}
	if c.Demo {
		return c, errors.Join(errs...)
	}
	for _, r := range []struct{ name, value string }{
		{"PUBLIC_URL", c.PublicURL},
		{"OIDC_ISSUER", c.Issuer},
		{"OIDC_CLIENT_ID", c.ClientID},
		{"OIDC_CLIENT_SECRET", c.ClientSecret},
		{"ADMIN_GROUP", c.AdminGroup},
	} {
		if r.value == "" {
			errs = append(errs, fmt.Errorf("ANNOUNCE_%s is required", r.name))
		}
	}
	for _, r := range []struct{ name, value string }{{"PUBLIC_URL", c.PublicURL}, {"OIDC_ISSUER", c.Issuer}} {
		if u, err := url.Parse(r.value); r.value != "" && (err != nil || u.Scheme != "https" || u.Host == "") {
			errs = append(errs, fmt.Errorf("ANNOUNCE_%s must be an https:// address", r.name))
		}
	}
	return c, errors.Join(errs...)
}
