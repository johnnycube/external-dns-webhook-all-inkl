// Copyright (c) 2026 Johannes Küber
// SPDX-License-Identifier: MIT

//go:build live

package kasprovider

// The live round-trip test writes real records to a KAS zone and checks that
// what KAS stores reads back in the canonical form the provider plans with.
// It settles the facts the stored record format rests on: trailing dots on
// host names, the SRV field in record_aux, TXT quoting, TXT values over 255
// characters, wildcard names and the apex name. Run it with `make test-live`;
// README.md lists the environment it needs.

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/johnnycube/kasapi"
)

// liveCase is one record the test writes, in external-dns form.
type liveCase struct {
	label  string // case name in the test output
	name   string // record name relative to the zone
	typ    string
	target string // the target as external-dns sends it
}

func liveEnv(t *testing.T) (client *kasapi.Client, zone, prefix string) {
	t.Helper()
	login := strings.TrimSpace(os.Getenv("KAS_LOGIN"))
	password := os.Getenv("KAS_PASSWORD")
	if path := os.Getenv("KAS_PASSWORD_FILE"); path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("KAS_PASSWORD_FILE: %v", err)
		}
		password = strings.TrimSpace(string(b))
	}
	if login == "" || password == "" {
		t.Fatal("set KAS_LOGIN and KAS_PASSWORD or KAS_PASSWORD_FILE")
	}
	zone = hostname(os.Getenv("TEST_ZONE_NAME"))
	if zone == "" {
		zone = "openbeehive.org"
	}
	prefix = strings.TrimSpace(os.Getenv("TEST_RECORD_PREFIX"))
	if prefix == "" {
		prefix = "_edns-verify"
	}
	// The sweep deletes everything carrying the prefix, so it must be
	// specific enough not to match real records.
	if len(prefix) < 6 || strings.ContainsAny(prefix, ".* ") {
		t.Fatalf("TEST_RECORD_PREFIX %q: want one label of at least 6 characters", prefix)
	}
	authType := kasapi.AuthType(strings.ToLower(os.Getenv("KAS_AUTH_TYPE")))
	if authType == "" {
		authType = kasapi.AuthPlain
	}
	client, err := kasapi.New(kasapi.Config{
		Login: login, Password: password, AuthType: authType,
		UserAgent: "external-dns-webhook-allinkl/live-test",
	})
	if err != nil {
		t.Fatal(err)
	}
	return client, zone, prefix
}

// ours reports whether r is a record this test wrote: a name with a label
// that starts with the prefix, or an apex TXT whose value does.
func ours(r kasapi.DNSRecord, prefix string) bool {
	if !r.Changeable || !r.Deletable {
		return false
	}
	for label := range strings.SplitSeq(strings.ToLower(r.Name), ".") {
		if strings.HasPrefix(label, prefix) {
			return true
		}
	}
	return strings.TrimSpace(r.Name) == "" && strings.EqualFold(r.Type, "TXT") &&
		strings.HasPrefix(unquote(r.Data), prefix)
}

// sweep deletes the records of earlier, aborted runs.
func sweep(ctx context.Context, t *testing.T, client *kasapi.Client, zone, prefix string) {
	t.Helper()
	recs, err := client.DNS.List(ctx, zone)
	if err != nil {
		t.Errorf("sweep: listing %s: %v", zone, err)
		return
	}
	for _, r := range recs {
		if !ours(r, prefix) {
			continue
		}
		t.Logf("sweep: deleting leftover id=%s name=%q type=%s data=%q aux=%d", r.ID, r.Name, r.Type, r.Data, r.Aux)
		if err := client.DNS.Delete(ctx, r.ID); err != nil {
			t.Errorf("sweep: deleting id=%s: %v", r.ID, err)
		}
	}
}

func TestLiveRoundTrip(t *testing.T) {
	client, zone, prefix := liveEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()

	sweep(ctx, t, client, zone, prefix)
	// Registered first, so it runs last: it catches records whose id the
	// test never learned, such as a create that failed after KAS stored it.
	t.Cleanup(func() { sweep(context.Background(), t, client, zone, prefix) })

	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	cases := []liveCase{
		{"A", prefix + "-a", "A", "192.0.2.1"},
		{"AAAA", prefix + "-aaaa", "AAAA", "2001:db8::1"},
		{"CNAME", prefix + "-cname", "CNAME", "target.example.com"},
		{"MX", prefix + "-mx", "MX", "10 mail.example.com"},
		{"NS", prefix + "-ns", "NS", "ns1.example.com"},
		// Priority 10 and weight 20 differ, so the stored record shows which
		// of the two KAS keeps in record_aux.
		{"SRV", "_sip._tcp." + prefix + "-srv", "SRV", "10 20 5060 sip.example.com."},
		{"TXT", prefix + "-txt", "TXT", `"v=verify ` + stamp + `"`},
		{"TXT>255", prefix + "-txtlong", "TXT", `"` + prefix + "-" + strings.Repeat("0123456789", 30) + `"`},
		{"wildcard", "*." + prefix + "-wild", "A", "192.0.2.2"},
		// A unique value at the apex, so no existing apex TXT is touched.
		{"apex", "", "TXT", `"` + prefix + "-" + stamp + `"`},
	}

	ids := map[string]string{} // case label -> record id
	for _, c := range cases {
		data, aux, err := kasValue(c.typ, c.target)
		if err != nil {
			t.Fatalf("%s: kasValue: %v", c.label, err)
		}
		rec := kasapi.DNSRecord{Zone: zone, Name: c.name, Type: c.typ, Data: data, Aux: aux}
		t.Logf("%s: writing name=%q type=%s data=%q aux=%d (%d characters)", c.label, c.name, c.typ, data, aux, len(data))
		id, err := client.DNS.Create(ctx, rec)
		if err != nil {
			t.Errorf("%s: KAS refused or lost the record: %v", c.label, err)
			continue
		}
		ids[c.label] = id
		t.Cleanup(func() {
			if err := client.DNS.Delete(context.Background(), id); err != nil {
				t.Errorf("%s: deleting id=%s: %v", c.label, id, err)
			}
		})
	}

	recs, err := client.DNS.List(ctx, zone)
	if err != nil {
		t.Fatalf("listing %s: %v", zone, err)
	}
	byID := map[string]kasapi.DNSRecord{}
	for _, r := range recs {
		byID[r.ID] = r
	}

	for _, c := range cases {
		t.Run(c.label, func(t *testing.T) {
			id, ok := ids[c.label]
			if !ok {
				t.Skip("not created; see the error above")
			}
			got, ok := byID[id]
			if !ok {
				t.Fatalf("record id=%s is missing from get_dns_settings", id)
			}
			t.Logf("KAS stored: name=%q type=%q data=%q aux=%d changeable=%v deletable=%v",
				got.Name, got.Type, got.Data, got.Aux, got.Changeable, got.Deletable)
			if !managed(got) {
				t.Errorf("record is not managed (type supported, changeable and deletable)")
			}
			if g, w := fqdn(got.Name, zone), fqdn(c.name, zone); g != w {
				t.Errorf("name reads back as %q, want %q", g, w)
			}
			if g, w := canonicalTarget(got), normalizeTarget(c.typ, c.target); g != w {
				t.Errorf("target reads back as %q, want %q — external-dns would rewrite this record on every sync", g, w)
			}
		})
	}
}
