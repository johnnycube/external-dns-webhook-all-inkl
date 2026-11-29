// Copyright (c) 2026 Johannes Küber
// SPDX-License-Identifier: MIT

package kasprovider

import (
	"testing"

	"github.com/johnnycube/kasapi"
)

func TestCanonicalTarget(t *testing.T) {
	cases := []struct {
		rec  kasapi.DNSRecord
		want string
	}{
		{kasapi.DNSRecord{Type: "A", Data: " 192.0.2.1 "}, "192.0.2.1"},
		{kasapi.DNSRecord{Type: "AAAA", Data: "2001:db8::1"}, "2001:db8::1"},
		{kasapi.DNSRecord{Type: "CNAME", Data: "Target.Example.com."}, "target.example.com"},
		{kasapi.DNSRecord{Type: "ns", Data: "ns1.example.net"}, "ns1.example.net"},
		{kasapi.DNSRecord{Type: "MX", Data: "mail.example.com.", Aux: 10}, "10 mail.example.com"},
		{kasapi.DNSRecord{Type: "SRV", Data: "5  5060 sip.example.com", Aux: 1}, "1 5 5060 sip.example.com."},
		{kasapi.DNSRecord{Type: "TXT", Data: "v=spf1 -all"}, `"v=spf1 -all"`},
		{kasapi.DNSRecord{Type: "TXT", Data: `"already quoted"`}, `"already quoted"`},
	}
	for _, c := range cases {
		if got := canonicalTarget(c.rec); got != c.want {
			t.Errorf("canonicalTarget(%+v) = %q, want %q", c.rec, got, c.want)
		}
	}
}

func TestKasValue(t *testing.T) {
	cases := []struct {
		typ, target string
		data        string
		aux         int
	}{
		{"A", "192.0.2.1", "192.0.2.1", 0},
		{"CNAME", "target.example.com", "target.example.com.", 0},
		{"CNAME", "target.example.com.", "target.example.com.", 0},
		{"MX", "10 mail.example.com", "mail.example.com.", 10},
		{"SRV", "1 5 5060 sip.example.com.", "5 5060 sip.example.com.", 1},
		{"TXT", `"heritage=external-dns,external-dns/owner=default"`, "heritage=external-dns,external-dns/owner=default", 0},
		{"TXT", "plain", "plain", 0},
	}
	for _, c := range cases {
		data, aux, err := kasValue(c.typ, c.target)
		if err != nil || data != c.data || aux != c.aux {
			t.Errorf("kasValue(%s, %q) = %q, %d, %v; want %q, %d", c.typ, c.target, data, aux, err, c.data, c.aux)
		}
	}
	for _, bad := range [][2]string{
		{"MX", "mail.example.com"},
		{"MX", "x mail.example.com"},
		{"MX", "70000 mail.example.com"},
		{"SRV", "1 5 sip.example.com."},
		{"SRV", "-1 5 5060 sip.example.com."},
	} {
		if _, _, err := kasValue(bad[0], bad[1]); err == nil {
			t.Errorf("kasValue(%s, %q): want error", bad[0], bad[1])
		}
	}
}

func TestNormalizeTarget(t *testing.T) {
	if got := normalizeTarget("TXT", "v=spf1"); got != `"v=spf1"` {
		t.Errorf("TXT: got %q", got)
	}
	if got := normalizeTarget("CNAME", "A.Example.com."); got != "a.example.com" {
		t.Errorf("CNAME: got %q", got)
	}
	if got := normalizeTarget("MX", "garbage"); got != "garbage" {
		t.Errorf("invalid MX should pass through, got %q", got)
	}
}

func TestSrvRestEmpty(t *testing.T) {
	if got := srvRest("  "); got != "" {
		t.Errorf("srvRest(blank) = %q", got)
	}
}

func TestFQDN(t *testing.T) {
	cases := [][3]string{
		{"", "example.com", "example.com"},
		{"@", "example.com.", "example.com"},
		{"WWW", "example.com", "www.example.com"},
		{"_acme-challenge.app", "example.com", "_acme-challenge.app.example.com"},
	}
	for _, c := range cases {
		if got := fqdn(c[0], c[1]); got != c[2] {
			t.Errorf("fqdn(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

func TestSplitName(t *testing.T) {
	zones := []string{"example.com", "sub.example.com", "example.org"}
	cases := []struct{ in, zone, name string }{
		{"example.com", "example.com", ""},
		{"www.example.com.", "example.com", "www"},
		{"a.b.example.org", "example.org", "a.b"},
		{"x.sub.example.com", "sub.example.com", "x"},
		{"*.Example.com", "example.com", "*"},
	}
	for _, c := range cases {
		zone, name, err := splitName(c.in, zones)
		if err != nil || zone != c.zone || name != c.name {
			t.Errorf("splitName(%q) = %q, %q, %v; want %q, %q", c.in, zone, name, err, c.zone, c.name)
		}
	}
	if _, _, err := splitName("notexample.com", zones); err == nil {
		t.Error("notexample.com must not match example.com")
	}
}
