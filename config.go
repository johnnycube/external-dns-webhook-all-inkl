// Copyright (c) 2026 Johannes Küber
// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/johnnycube/kasapi"
)

// config is the webhook configuration, read from the environment — the
// external-dns chart passes sidecar settings as env vars.
type config struct {
	login    string
	password string
	authType kasapi.AuthType

	domainFilter   []string
	excludeDomains []string

	zoneCacheTTL time.Duration
	timeout      time.Duration
	dryRun       bool

	webhookAddr string
	healthAddr  string
	logLevel    slog.Level
	logJSON     bool
}

// loadConfig reads the configuration through getenv (os.Getenv outside tests).
func loadConfig(getenv func(string) string) (config, error) {
	c := config{
		login:          strings.TrimSpace(getenv("KAS_LOGIN")),
		authType:       kasapi.AuthType(strings.ToLower(orDefault(getenv("KAS_AUTH_TYPE"), "plain"))),
		domainFilter:   list(getenv("DOMAIN_FILTER")),
		excludeDomains: list(getenv("EXCLUDE_DOMAIN_FILTER")),
		webhookAddr:    orDefault(getenv("WEBHOOK_ADDRESS"), "127.0.0.1:8888"),
		healthAddr:     orDefault(getenv("HEALTH_ADDRESS"), ":8080"),
	}
	var errs []error

	if c.login == "" {
		errs = append(errs, errors.New("KAS_LOGIN is required"))
	}
	// Required so that a missing setting cannot put every domain of the
	// account under external-dns.
	if len(c.domainFilter) == 0 {
		errs = append(errs, errors.New("DOMAIN_FILTER is required: the comma-separated domains to manage"))
	}
	pw, err := password(getenv)
	if err != nil {
		errs = append(errs, err)
	}
	c.password = pw
	if c.authType != kasapi.AuthPlain && c.authType != kasapi.AuthSHA1 {
		errs = append(errs, fmt.Errorf("KAS_AUTH_TYPE %q: want plain or sha1", c.authType))
	}

	c.zoneCacheTTL, err = duration(getenv, "ZONE_CACHE_TTL", time.Hour)
	errs = append(errs, err)
	c.timeout, err = duration(getenv, "REQUEST_TIMEOUT", 5*time.Minute)
	errs = append(errs, err)
	c.dryRun, err = boolean(getenv, "DRY_RUN")
	errs = append(errs, err)
	c.logJSON = strings.EqualFold(getenv("LOG_FORMAT"), "json")
	if err := c.logLevel.UnmarshalText([]byte(orDefault(getenv("LOG_LEVEL"), "info"))); err != nil {
		errs = append(errs, fmt.Errorf("LOG_LEVEL: %w", err))
	}

	return c, errors.Join(errs...)
}

// password prefers KAS_PASSWORD_FILE, so the secret can come from a mounted
// file instead of the process environment.
func password(getenv func(string) string) (string, error) {
	if path := getenv("KAS_PASSWORD_FILE"); path != "" {
		b, err := os.ReadFile(path) //nolint:gosec // G304: the path is operator configuration, not user input
		if err != nil {
			return "", fmt.Errorf("KAS_PASSWORD_FILE: %w", err)
		}
		if pw := strings.TrimSpace(string(b)); pw != "" {
			return pw, nil
		}
		return "", fmt.Errorf("KAS_PASSWORD_FILE %s is empty", path)
	}
	if pw := getenv("KAS_PASSWORD"); pw != "" {
		return pw, nil
	}
	return "", errors.New("KAS_PASSWORD or KAS_PASSWORD_FILE is required")
}

func duration(getenv func(string) string, key string, def time.Duration) (time.Duration, error) {
	v := getenv(key)
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		return def, fmt.Errorf("%s %q: want a non-negative duration such as 30s or 1h", key, v)
	}
	return d, nil
}

func boolean(getenv func(string) string, key string) (bool, error) {
	v := getenv(key)
	if v == "" {
		return false, nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return false, fmt.Errorf("%s %q: want true or false", key, v)
	}
	return b, nil
}

// list splits a comma-separated value, dropping blanks.
func list(v string) []string {
	var out []string
	for s := range strings.SplitSeq(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func orDefault(v, def string) string {
	if v = strings.TrimSpace(v); v != "" {
		return v
	}
	return def
}
