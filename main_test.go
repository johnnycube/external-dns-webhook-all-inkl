// Copyright (c) 2026 Johannes Küber
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/johnnycube/kasapi/kasapitest"
	"sigs.k8s.io/external-dns/endpoint"
	"sigs.k8s.io/external-dns/provider/webhook/api"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadConfigDefaults(t *testing.T) {
	c, err := loadConfig(env(map[string]string{"KAS_LOGIN": "w0123456", "KAS_PASSWORD": "pw", "DOMAIN_FILTER": "example.com"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.authType != "plain" || c.webhookAddr != "127.0.0.1:8888" || c.healthAddr != ":8080" ||
		c.zoneCacheTTL != time.Hour || c.timeout != 5*time.Minute || c.dryRun || c.logJSON {
		t.Errorf("unexpected defaults: %+v", c)
	}
}

func TestLoadConfigAll(t *testing.T) {
	pwFile := filepath.Join(t.TempDir(), "pw")
	if err := os.WriteFile(pwFile, []byte("from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := loadConfig(env(map[string]string{
		"KAS_LOGIN": "w0123456", "KAS_PASSWORD": "ignored", "KAS_PASSWORD_FILE": pwFile, "KAS_AUTH_TYPE": "SHA1",
		"DOMAIN_FILTER": "example.com, ,example.org", "EXCLUDE_DOMAIN_FILTER": "internal.example.com",
		"ZONE_CACHE_TTL": "10m", "REQUEST_TIMEOUT": "1m", "DRY_RUN": "true",
		"LOG_LEVEL": "debug", "LOG_FORMAT": "json", "WEBHOOK_ADDRESS": ":9999", "HEALTH_ADDRESS": ":9998",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.password != "from-file" || c.authType != "sha1" || len(c.domainFilter) != 2 || c.excludeDomains[0] != "internal.example.com" ||
		c.zoneCacheTTL != 10*time.Minute || c.timeout != time.Minute || !c.dryRun || !c.logJSON ||
		c.logLevel.String() != "DEBUG" || c.webhookAddr != ":9999" || c.healthAddr != ":9998" {
		t.Errorf("unexpected config: %+v", c)
	}
}

func TestLoadConfigErrors(t *testing.T) {
	empty := filepath.Join(t.TempDir(), "empty")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cases := map[string]map[string]string{
		"KAS_LOGIN":         {"KAS_PASSWORD": "pw"},
		"KAS_PASSWORD or":   {"KAS_LOGIN": "w0"},
		"is empty":          {"KAS_LOGIN": "w0", "KAS_PASSWORD_FILE": empty},
		"KAS_PASSWORD_FILE": {"KAS_LOGIN": "w0", "KAS_PASSWORD_FILE": "/nonexistent/pw"},
		"KAS_AUTH_TYPE":     {"KAS_LOGIN": "w0", "KAS_PASSWORD": "pw", "KAS_AUTH_TYPE": "md5"},
		"ZONE_CACHE_TTL":    {"KAS_LOGIN": "w0", "KAS_PASSWORD": "pw", "ZONE_CACHE_TTL": "-1s"},
		"REQUEST_TIMEOUT":   {"KAS_LOGIN": "w0", "KAS_PASSWORD": "pw", "REQUEST_TIMEOUT": "soon"},
		"DRY_RUN":           {"KAS_LOGIN": "w0", "KAS_PASSWORD": "pw", "DRY_RUN": "maybe"},
		"LOG_LEVEL":         {"KAS_LOGIN": "w0", "KAS_PASSWORD": "pw", "LOG_LEVEL": "loud"},
	}
	for want, e := range cases {
		if _, ok := e["DOMAIN_FILTER"]; !ok {
			e["DOMAIN_FILTER"] = "example.com"
		}
		if _, err := loadConfig(env(e)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: got %v, want an error mentioning %q", e, err, want)
		}
	}
}

// TestLoadConfigDomainFilterRequired guards the safety default: without a
// filter the webhook would manage every domain of the account.
func TestLoadConfigDomainFilterRequired(t *testing.T) {
	for _, v := range []string{"", " , ,"} {
		_, err := loadConfig(env(map[string]string{"KAS_LOGIN": "w0", "KAS_PASSWORD": "pw", "DOMAIN_FILTER": v}))
		if err == nil || !strings.Contains(err.Error(), "DOMAIN_FILTER is required") {
			t.Errorf("DOMAIN_FILTER %q: got %v, want the required error", v, err)
		}
	}
	c, err := loadConfig(env(map[string]string{"KAS_LOGIN": "w0", "KAS_PASSWORD": "pw", "DOMAIN_FILTER": "example.com"}))
	if err != nil || len(c.excludeDomains) != 0 {
		t.Errorf("EXCLUDE_DOMAIN_FILTER must stay optional: %+v, %v", c, err)
	}
}

// TestRun starts the webhook against a fake KAS and speaks the protocol the
// way external-dns does.
func TestRun(t *testing.T) {
	srv := kasapitest.New(t, func(action string, _ map[string]any) (string, string) {
		switch action {
		case "get_domains":
			return "<item>" + kasapitest.MapItem("domain_name", "example.com") + "</item>", ""
		case "get_dns_settings":
			return "<item>" + kasapitest.MapItem("record_id", "1") + kasapitest.MapItem("record_name", "www") +
				kasapitest.MapItem("record_type", "A") + kasapitest.MapItem("record_data", "192.0.2.1") +
				kasapitest.MapItem("record_aux", "0") + kasapitest.MapItem("record_changeable", "Y") +
				kasapitest.MapItem("record_deleteable", "Y") + "</item>", ""
		}
		return "", "unexpected_" + action
	})

	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan [2]string, 1)
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, env(map[string]string{
			"KAS_LOGIN": "w0123456", "KAS_PASSWORD": srv.Password,
			"KAS_API_ENDPOINT": srv.APIURL(), "KAS_AUTH_ENDPOINT": srv.AuthURL(),
			"DOMAIN_FILTER": "example.com", "WEBHOOK_ADDRESS": "127.0.0.1:0", "HEALTH_ADDRESS": "127.0.0.1:0",
			"LOG_FORMAT": "json", "LOG_LEVEL": "error",
		}), ready)
	}()
	var addrs [2]string
	select {
	case addrs = <-ready:
	case err := <-done:
		t.Fatalf("run exited early: %v", err)
	}
	base, health := "http://"+addrs[0], "http://"+addrs[1]

	resp := get(t, base+"/")
	defer func() { _ = resp.Body.Close() }()
	if ct := resp.Header.Get("Content-Type"); ct != api.MediaTypeFormatAndVersion {
		t.Errorf("negotiation Content-Type = %q", ct)
	}
	var df endpoint.DomainFilter
	decode(t, resp, &df)
	if !df.Match("www.example.com") || df.Match("example.org") {
		t.Errorf("negotiated filter %+v", df)
	}

	var eps []*endpoint.Endpoint
	recResp := get(t, base+"/records")
	defer func() { _ = recResp.Body.Close() }()
	decode(t, recResp, &eps)
	if len(eps) != 1 || eps[0].DNSName != "www.example.com" || eps[0].Targets[0] != "192.0.2.1" {
		t.Errorf("records = %+v", eps)
	}

	body := `[{"dnsName":"x.example.com","recordType":"TXT","targets":["plain"],"recordTTL":60}]`
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, base+"/adjustendpoints", strings.NewReader(body))
	adjResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = adjResp.Body.Close() }()
	decode(t, adjResp, &eps)
	if eps[0].Targets[0] != `"plain"` || eps[0].RecordTTL != 0 {
		t.Errorf("adjusted = %+v", eps[0])
	}

	for _, path := range []string{"/healthz", "/readyz"} {
		if r := get(t, health+path); r.StatusCode != http.StatusOK {
			t.Errorf("%s = %d", path, r.StatusCode)
		} else {
			_ = r.Body.Close()
		}
	}

	// The GET /records above made one get_domains and one get_dns_settings.
	mr := get(t, health+"/metrics")
	b, _ := io.ReadAll(mr.Body)
	_ = mr.Body.Close()
	for _, want := range []string{
		`allinkl_webhook_build_info{version="dev"} 1`,
		`allinkl_webhook_kas_requests_total{action="get_domains",result="success"} 1`,
		`allinkl_webhook_kas_requests_total{action="get_dns_settings",result="success"} 1`,
		`allinkl_webhook_kas_request_duration_seconds_count{action="get_dns_settings"} 1`,
		`allinkl_webhook_operations_total{operation="records",result="success"} 1`,
		`allinkl_webhook_operations_total{operation="apply_changes",result="error"} 0`,
		"go_goroutines ",
		"process_start_time_seconds ",
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("/metrics lacks %q", want)
		}
	}

	cancel()
	if err := <-done; err != nil {
		t.Errorf("run after shutdown: %v", err)
	}
}

func TestRunErrors(t *testing.T) {
	ctx := context.Background()
	if err := run(ctx, env(nil), nil); err == nil {
		t.Error("want config error")
	}
	base := map[string]string{"KAS_LOGIN": "w0", "KAS_PASSWORD": "pw", "DOMAIN_FILTER": "example.com", "KAS_API_ENDPOINT": "http://example.com/api"}
	if err := run(ctx, env(base), nil); err == nil || !strings.Contains(err.Error(), "https") {
		t.Errorf("want endpoint error, got %v", err)
	}
	delete(base, "KAS_API_ENDPOINT")
	base["WEBHOOK_ADDRESS"] = "256.0.0.1:1"
	if err := run(ctx, env(base), nil); err == nil || !strings.Contains(err.Error(), "webhook listener") {
		t.Errorf("want webhook listener error, got %v", err)
	}
	base["WEBHOOK_ADDRESS"] = "127.0.0.1:0"
	base["HEALTH_ADDRESS"] = "256.0.0.1:1"
	if err := run(ctx, env(base), nil); err == nil || !strings.Contains(err.Error(), "health listener") {
		t.Errorf("want health listener error, got %v", err)
	}
}

func get(t *testing.T, url string) *http.Response {
	t.Helper()
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func decode(t *testing.T, resp *http.Response, v any) {
	t.Helper()
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, b)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("decoding %s: %v", b, err)
	}
}
