// Copyright (c) 2026 Johannes Küber
// SPDX-License-Identifier: MIT

package kasprovider

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/johnnycube/kasapi"
	"sigs.k8s.io/external-dns/endpoint"
	"sigs.k8s.io/external-dns/plan"
)

func seeded() *fakeKAS {
	f := newFakeKAS("example.com", "example.org", "other.net")
	f.add(fakeRecord{zone: "example.com", name: "", typ: "NS", data: "ns5.kasserver.com.", readOnly: true})
	f.add(fakeRecord{zone: "example.com", name: "", typ: "A", data: "192.0.2.1"})
	f.add(fakeRecord{zone: "example.com", name: "www", typ: "A", data: "192.0.2.10"})
	f.add(fakeRecord{zone: "example.com", name: "www", typ: "A", data: "192.0.2.11"})
	f.add(fakeRecord{zone: "example.com", name: "", typ: "MX", data: "mail.example.com.", aux: 10})
	f.add(fakeRecord{zone: "example.com", name: "", typ: "CAA", data: `0 issue "letsencrypt.org"`})
	f.add(fakeRecord{zone: "example.com", name: "a-www", typ: "TXT", data: "heritage=external-dns,external-dns/owner=default"})
	f.add(fakeRecord{zone: "example.org", name: "app.lan", typ: "CNAME", data: "host.example.org."})
	f.add(fakeRecord{zone: "other.net", name: "x", typ: "A", data: "198.51.100.1"})
	return f
}

func epStrings(eps []*endpoint.Endpoint) []string {
	out := make([]string, 0, len(eps))
	for _, ep := range eps {
		out = append(out, ep.DNSName+" "+ep.RecordType+" "+strings.Join(ep.Targets, ","))
	}
	return out
}

func TestRecords(t *testing.T) {
	f := seeded()
	p := newTestProvider(t, f, Config{})
	eps, err := p.Records(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"example.com A 192.0.2.1",
		"www.example.com A 192.0.2.10,192.0.2.11",
		"example.com MX 10 mail.example.com",
		`a-www.example.com TXT "heritage=external-dns,external-dns/owner=default"`,
		"app.lan.example.org CNAME host.example.org",
		"x.other.net A 198.51.100.1",
	}
	if got := epStrings(eps); !reflect.DeepEqual(got, want) {
		t.Errorf("Records:\n got %q\nwant %q", got, want)
	}
}

func TestRecordsDomainFilter(t *testing.T) {
	f := seeded()
	// A filter on a subdomain must still read the parent zone, since KAS
	// keeps subdomain records there.
	p := newTestProvider(t, f, Config{DomainFilter: endpoint.NewDomainFilter([]string{"lan.example.org"})})
	eps, err := p.Records(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got, want := epStrings(eps), []string{"app.lan.example.org CNAME host.example.org"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Records = %q, want %q", got, want)
	}
	if n := f.count("get_dns_settings"); n != 1 {
		t.Errorf("get_dns_settings called %d times, want 1 (only example.org is in scope)", n)
	}
	if p.GetDomainFilter() == nil {
		t.Error("GetDomainFilter returned nil")
	}
}

func TestZoneCache(t *testing.T) {
	f := seeded()
	p := newTestProvider(t, f, Config{ZoneCacheTTL: time.Hour})
	now := time.Unix(1000, 0)
	p.now = func() time.Time { return now }
	ctx := context.Background()
	for range 3 {
		if _, err := p.Zones(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if n := f.count("get_domains"); n != 1 {
		t.Errorf("get_domains called %d times within the TTL, want 1", n)
	}
	now = now.Add(2 * time.Hour)
	if _, err := p.Zones(ctx); err != nil {
		t.Fatal(err)
	}
	if n := f.count("get_domains"); n != 2 {
		t.Errorf("get_domains called %d times after expiry, want 2", n)
	}
}

func TestRecordsErrors(t *testing.T) {
	f := seeded()
	f.fail["get_domains"] = "kas_login_incorrect"
	p := newTestProvider(t, f, Config{})
	if _, err := p.Records(context.Background()); err == nil {
		t.Error("want error when get_domains fails")
	}
	f.fail = map[string]string{"get_dns_settings": "zone_not_found"}
	if _, err := p.Records(context.Background()); err == nil {
		t.Error("want error when get_dns_settings fails")
	}
}

func TestAdjustEndpoints(t *testing.T) {
	p := New(&kasapi.Client{}, Config{})
	ep := endpoint.NewEndpointWithTTL("x.example.com", "TXT", 300, "v=spf1 -all")
	ep.ProviderSpecific = endpoint.ProviderSpecific{{Name: "aws/weight", Value: "1"}}
	cname := endpoint.NewEndpoint("c.example.com", "CNAME", "Target.Example.com.")
	got, err := p.AdjustEndpoints([]*endpoint.Endpoint{ep, cname})
	if err != nil {
		t.Fatal(err)
	}
	if got[0].RecordTTL != 0 || got[0].ProviderSpecific != nil || got[0].Targets[0] != `"v=spf1 -all"` {
		t.Errorf("TXT endpoint not adjusted: %+v", got[0])
	}
	if got[1].Targets[0] != "target.example.com" {
		t.Errorf("CNAME target = %q", got[1].Targets[0])
	}
}

// TestRoundTrip checks that a desired endpoint, once adjusted and written,
// reads back identical — the property that keeps external-dns from planning
// the same change on every sync.
func TestRoundTrip(t *testing.T) {
	f := newFakeKAS("example.com")
	p := newTestProvider(t, f, Config{})
	desired := []*endpoint.Endpoint{
		endpoint.NewEndpoint("example.com", "MX", "10 Mail.example.com", "20 backup.example.com."),
		endpoint.NewEndpoint("_sip._tcp.example.com", "SRV", "1 5 5060 sip.example.com."),
		endpoint.NewEndpoint("www.example.com", "CNAME", "lb.example.net"),
		endpoint.NewEndpoint("a-www.example.com", "TXT", `"heritage=external-dns,external-dns/owner=default,external-dns/resource=ingress/default/web"`),
		endpoint.NewEndpoint("deep.lan.example.com", "AAAA", "2001:db8::1"),
	}
	adjusted, _ := p.AdjustEndpoints(desired)
	if err := p.ApplyChanges(context.Background(), &plan.Changes{Create: adjusted}); err != nil {
		t.Fatal(err)
	}
	got, err := p.Records(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string]*endpoint.Endpoint{}
	for _, ep := range got {
		byKey[ep.DNSName+" "+ep.RecordType] = ep
	}
	for _, want := range adjusted {
		have := byKey[want.DNSName+" "+want.RecordType]
		if have == nil || !have.Targets.Same(want.Targets) {
			t.Errorf("%s %s: read back %v, want %v", want.DNSName, want.RecordType, have, want.Targets)
		}
	}
	if s := f.state(); !contains(s, "example.com TYPE=MX aux=10 mail.example.com.") ||
		!contains(s, "_sip._tcp.example.com TYPE=SRV aux=1 5 5060 sip.example.com.") ||
		!contains(s, "deep.lan.example.com TYPE=AAAA aux=0 2001:db8::1") {
		t.Errorf("stored records: %q", s)
	}
}

func contains(list []string, s string) bool { return slices.Contains(list, s) }

func TestApplyChanges(t *testing.T) {
	f := seeded()
	p := newTestProvider(t, f, Config{})
	changes := &plan.Changes{
		Create: []*endpoint.Endpoint{
			endpoint.NewEndpoint("new.example.com", "A", "192.0.2.50", "192.0.2.51"),
			endpoint.NewEndpoint("app.lan.example.org", "TXT", `"owned"`),
		},
		UpdateOld: []*endpoint.Endpoint{endpoint.NewEndpoint("www.example.com", "A", "192.0.2.10", "192.0.2.11")},
		UpdateNew: []*endpoint.Endpoint{endpoint.NewEndpoint("www.example.com", "A", "192.0.2.11", "192.0.2.12")},
		Delete: []*endpoint.Endpoint{
			endpoint.NewEndpoint("example.com", "MX", "10 mail.example.com"),
			endpoint.NewEndpoint("gone.example.com", "A", "192.0.2.99"), // already absent
		},
	}
	if err := p.ApplyChanges(context.Background(), changes); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"app.lan.example.org TYPE=CNAME aux=0 host.example.org.",
		"app.lan.example.org TYPE=TXT aux=0 owned",
		"example.com TYPE=A aux=0 192.0.2.1",
		`example.com TYPE=CAA aux=0 0 issue "letsencrypt.org"`,
		"example.com TYPE=NS aux=0 ns5.kasserver.com.",
		"a-www.example.com TYPE=TXT aux=0 heritage=external-dns,external-dns/owner=default",
		"new.example.com TYPE=A aux=0 192.0.2.50",
		"new.example.com TYPE=A aux=0 192.0.2.51",
		"www.example.com TYPE=A aux=0 192.0.2.11",
		"www.example.com TYPE=A aux=0 192.0.2.12",
		"x.other.net TYPE=A aux=0 198.51.100.1",
	}
	if got := f.state(); !sameSet(got, want) {
		t.Errorf("state:\n got %q\nwant %q", got, want)
	}
	// 192.0.2.10 -> 192.0.2.12 is one update, not a delete plus a create.
	if u, d, c := f.count("update_dns_settings"), f.count("delete_dns_settings"), f.count("add_dns_settings"); u != 1 || d != 1 || c != 3 {
		t.Errorf("calls: update=%d delete=%d add=%d, want 1, 1, 3", u, d, c)
	}
	// One read per affected zone.
	if n := f.count("get_dns_settings"); n != 2 {
		t.Errorf("get_dns_settings called %d times, want 2", n)
	}
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	m := map[string]int{}
	for _, s := range a {
		m[s]++
	}
	for _, s := range b {
		m[s]--
	}
	for _, n := range m {
		if n != 0 {
			return false
		}
	}
	return true
}

func TestApplyChangesIdempotentCreate(t *testing.T) {
	f := seeded()
	p := newTestProvider(t, f, Config{})
	create := &plan.Changes{Create: []*endpoint.Endpoint{endpoint.NewEndpoint("www.example.com", "A", "192.0.2.10")}}
	if err := p.ApplyChanges(context.Background(), create); err != nil {
		t.Fatal(err)
	}
	if n := f.count("add_dns_settings"); n != 0 {
		t.Errorf("existing target created again (%d calls)", n)
	}
}

func TestApplyChangesUpdateRemovesDriftAndDuplicates(t *testing.T) {
	f := newFakeKAS("example.com")
	f.add(fakeRecord{zone: "example.com", name: "www", typ: "A", data: "192.0.2.1"})
	f.add(fakeRecord{zone: "example.com", name: "www", typ: "A", data: "192.0.2.1"})
	f.add(fakeRecord{zone: "example.com", name: "www", typ: "A", data: "203.0.113.7"}) // added by hand
	p := newTestProvider(t, f, Config{})
	err := p.ApplyChanges(context.Background(), &plan.Changes{
		UpdateOld: []*endpoint.Endpoint{endpoint.NewEndpoint("www.example.com", "A", "192.0.2.1")},
		UpdateNew: []*endpoint.Endpoint{endpoint.NewEndpoint("www.example.com", "A", "192.0.2.1")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := f.state(), []string{"www.example.com TYPE=A aux=0 192.0.2.1"}; !reflect.DeepEqual(got, want) {
		t.Errorf("state = %q, want %q", got, want)
	}
}

func TestApplyChangesTypeSwitch(t *testing.T) {
	f := newFakeKAS("example.com")
	f.add(fakeRecord{zone: "example.com", name: "app", typ: "A", data: "192.0.2.1"})
	p := newTestProvider(t, f, Config{})
	err := p.ApplyChanges(context.Background(), &plan.Changes{
		Create: []*endpoint.Endpoint{endpoint.NewEndpoint("app.example.com", "CNAME", "lb.example.net")},
		Delete: []*endpoint.Endpoint{endpoint.NewEndpoint("app.example.com", "A", "192.0.2.1")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := f.state(), []string{"app.example.com TYPE=CNAME aux=0 lb.example.net."}; !reflect.DeepEqual(got, want) {
		t.Errorf("state = %q, want %q", got, want)
	}
}

func TestApplyChangesDryRun(t *testing.T) {
	f := seeded()
	before := f.state()
	p := newTestProvider(t, f, Config{DryRun: true})
	err := p.ApplyChanges(context.Background(), &plan.Changes{
		Create: []*endpoint.Endpoint{endpoint.NewEndpoint("new.example.com", "A", "192.0.2.50")},
		Delete: []*endpoint.Endpoint{endpoint.NewEndpoint("www.example.com", "A", "192.0.2.10")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.state(), before) {
		t.Error("dry run changed records")
	}
}

func TestApplyChangesErrors(t *testing.T) {
	f := seeded()
	p := newTestProvider(t, f, Config{})
	err := p.ApplyChanges(context.Background(), &plan.Changes{
		Create: []*endpoint.Endpoint{
			endpoint.NewEndpoint("outside.invalid", "A", "192.0.2.1"),
			endpoint.NewEndpoint("example.com", "MX", "not-a-priority mail.example.com"),
			endpoint.NewEndpoint("ok.example.com", "A", "192.0.2.2"),
		},
	})
	if err == nil || !strings.Contains(err.Error(), "outside.invalid") || !strings.Contains(err.Error(), "MX target") {
		t.Errorf("want joined errors for both bad endpoints, got %v", err)
	}
	if !contains(f.state(), "ok.example.com TYPE=A aux=0 192.0.2.2") {
		t.Error("a bad endpoint must not block the valid ones")
	}

	f.fail["add_dns_settings"] = "record_already_exists"
	err = p.ApplyChanges(context.Background(), &plan.Changes{
		Create: []*endpoint.Endpoint{endpoint.NewEndpoint("fail.example.com", "A", "192.0.2.3")},
	})
	if _, ok := errors.AsType[*kasapi.APIError](err); !ok {
		t.Errorf("want the KAS fault, got %v", err)
	}

	f.fail = map[string]string{"get_dns_settings": "zone_not_found"}
	if err := p.ApplyChanges(context.Background(), &plan.Changes{
		Create: []*endpoint.Endpoint{endpoint.NewEndpoint("y.example.com", "A", "192.0.2.4")},
	}); err == nil {
		t.Error("want error when the zone cannot be read")
	}

	f.fail = map[string]string{"get_domains": "kas_login_incorrect"}
	p2 := newTestProvider(t, f, Config{})
	if err := p2.ApplyChanges(context.Background(), &plan.Changes{}); err == nil {
		t.Error("want error when get_domains fails")
	}
}

func TestApplyChangesDeleteAlreadyGone(t *testing.T) {
	f := seeded()
	p := newTestProvider(t, f, Config{})
	f.fail["delete_dns_settings"] = "record_id_not_found"
	err := p.ApplyChanges(context.Background(), &plan.Changes{
		Delete: []*endpoint.Endpoint{endpoint.NewEndpoint("www.example.com", "A", "192.0.2.10")},
	})
	if err != nil {
		t.Errorf("deleting a record that vanished meanwhile must succeed, got %v", err)
	}
}
