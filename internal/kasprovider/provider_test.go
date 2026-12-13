// Copyright (c) 2026 Johannes Küber
// SPDX-License-Identifier: MIT

package kasprovider

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/johnnycube/kasapi"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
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

// owned returns the endpoints in the order in which the TXT registry of
// external-dns sends them: the records, then one ownership record for each.
func owned(eps ...*endpoint.Endpoint) []*endpoint.Endpoint {
	out := slices.Clone(eps)
	for _, ep := range eps {
		txt := endpoint.NewEndpoint(strings.ToLower(ep.RecordType)+"-"+ep.DNSName, "TXT",
			`"heritage=external-dns,external-dns/owner=default"`)
		txt.Labels[endpoint.OwnedRecordLabelKey] = ep.DNSName
		out = append(out, txt)
	}
	return out
}

// checkOwned fails for every record without an ownership record. external-dns
// takes such a record for somebody else's and never touches it again.
func checkOwned(t *testing.T, f *fakeKAS, when string) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	marks := map[string]bool{}
	for _, r := range f.records {
		marks[r.typ+" "+fqdn(r.name, r.zone)] = true
	}
	for _, r := range f.records {
		name := fqdn(r.name, r.zone)
		if strings.Contains(r.data, "heritage=external-dns") || marks["TXT "+strings.ToLower(r.typ)+"-"+name] {
			continue
		}
		t.Errorf("%s: %s %s has no ownership record", when, r.typ, name)
	}
}

func ownedSet() []*endpoint.Endpoint {
	return owned(
		endpoint.NewEndpoint("one.example.org", "A", "192.0.2.1"),
		endpoint.NewEndpoint("two.example.org", "A", "192.0.2.1", "192.0.2.2"),
		endpoint.NewEndpoint("two.example.org", "AAAA", "2001:db8::1"),
		endpoint.NewEndpoint("Three.example.org", "A", "192.0.2.3"),
		endpoint.NewEndpoint("note.example.org", "TXT", `"hello"`), // a TXT that is no ownership record
	)
}

func TestApplyChangesKeepsOwnershipWhenCutOff(t *testing.T) {
	ctx := context.Background()
	cname := owned(endpoint.NewEndpoint("one.example.org", "CNAME", "host.example.org"))
	for cut := range 14 {
		f := newFakeKAS("example.org")
		p := newTestProvider(t, f, Config{})
		step := func(name string, changes *plan.Changes) {
			t.Helper()
			f.cutOff, f.maxWrites, f.writes = true, cut, 0
			_ = p.ApplyChanges(ctx, changes)
			checkOwned(t, f, fmt.Sprintf("%s cut off after %d calls", name, cut))
			f.cutOff = false
			if err := p.ApplyChanges(ctx, changes); err != nil {
				t.Fatalf("%s, retry: %v", name, err)
			}
			checkOwned(t, f, name+", retry")
		}
		step("create", &plan.Changes{Create: ownedSet()})
		if got := len(f.state()); got != 11 {
			t.Fatalf("%d records after the retry, want 11: %v", got, f.state())
		}
		step("switch A to CNAME", &plan.Changes{Delete: owned(endpoint.NewEndpoint("one.example.org", "A", "192.0.2.1")), Create: cname})
		step("delete", &plan.Changes{Delete: append(ownedSet(), cname...)})
		if got := f.state(); len(got) != 0 {
			t.Fatalf("left after the delete: %v", got)
		}
	}
}

// One call that fails must not separate a record from its ownership record
// either, and must not stop the others.
func TestApplyChangesKeepsOwnershipWhenOneCallFails(t *testing.T) {
	ctx := context.Background()
	f := newFakeKAS("example.org")
	p := newTestProvider(t, f, Config{})

	f.failRecord = map[string]bool{"TXT a-one": true, "TXT a-three": true}
	if err := p.ApplyChanges(ctx, &plan.Changes{Create: ownedSet()}); err == nil {
		t.Fatal("want the error of the ownership record")
	}
	checkOwned(t, f, "create")
	if contains(f.state(), "one.example.org TYPE=A aux=0 192.0.2.1") || contains(f.state(), "three.example.org TYPE=A aux=0 192.0.2.3") || !contains(f.state(), "two.example.org TYPE=A aux=0 192.0.2.1") {
		t.Errorf("want two.example.org without one and three.example.org, got %v", f.state())
	}

	f.failRecord = nil
	if err := p.ApplyChanges(ctx, &plan.Changes{Create: ownedSet()}); err != nil {
		t.Fatal(err)
	}
	f.failRecord = map[string]bool{"A one": true}
	if err := p.ApplyChanges(ctx, &plan.Changes{Delete: ownedSet()}); err == nil {
		t.Fatal("want the error of the record")
	}
	checkOwned(t, f, "delete")
	if got := len(f.state()); got != 2 {
		t.Errorf("want only one.example.org and its ownership record, got %v", f.state())
	}
}

// With the filter lan.example.org and no prefix, the ownership record of that
// name itself lies outside the filter. The record is then refused as well.
func TestApplyChangesRefusesRecordWithRefusedOwnership(t *testing.T) {
	f := newFakeKAS("example.org")
	p := newTestProvider(t, f, Config{DomainFilter: endpoint.NewDomainFilter([]string{"lan.example.org"})})
	err := p.ApplyChanges(context.Background(), &plan.Changes{Create: owned(
		endpoint.NewEndpoint("lan.example.org", "A", "192.0.2.1"),
		endpoint.NewEndpoint("app.lan.example.org", "A", "192.0.2.2"),
	)})
	if err == nil || !strings.Contains(err.Error(), "a-lan.example.org: outside the domain filter") {
		t.Errorf("want an error that names the ownership record, got %v", err)
	}
	checkOwned(t, f, "create")
	if got := len(f.state()); got != 2 {
		t.Errorf("want only app.lan.example.org and its ownership record, got %v", f.state())
	}
}

// The filter limits what is written too, not only what is read: a request
// for another name of the same zone must change nothing.
func TestApplyChangesRefusesNamesOutsideFilter(t *testing.T) {
	f := seeded()
	before := f.state()
	p := newTestProvider(t, f, Config{DomainFilter: endpoint.NewDomainFilterWithExclusions(
		[]string{"lan.example.com"}, []string{"secret.lan.example.com"})})
	err := p.ApplyChanges(context.Background(), &plan.Changes{
		Delete:    []*endpoint.Endpoint{endpoint.NewEndpoint("example.com", "MX", "10 mail.example.com")},
		UpdateNew: []*endpoint.Endpoint{endpoint.NewEndpoint("www.example.com", "A", "192.0.2.99")},
		Create:    []*endpoint.Endpoint{endpoint.NewEndpoint("x.secret.lan.example.com", "A", "192.0.2.5")},
	})
	if err == nil {
		t.Fatal("want an error")
	}
	for _, name := range []string{"example.com:", "www.example.com:", "x.secret.lan.example.com:"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error does not name %s %v", name, err)
		}
	}
	if got := f.state(); !reflect.DeepEqual(got, before) {
		t.Errorf("records changed:\n got %v\nwant %v", got, before)
	}
	if err := p.ApplyChanges(context.Background(), &plan.Changes{
		Create: []*endpoint.Endpoint{endpoint.NewEndpoint("app.lan.example.com", "A", "192.0.2.5")},
	}); err != nil || !contains(f.state(), "app.lan.example.com TYPE=A aux=0 192.0.2.5") {
		t.Errorf("a name inside the filter must be written, err = %v", err)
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

// TestApplyChangesRejectsLongTXT checks the 255-character guard: the long
// value is reported and not written, the rest of the change set still runs.
func TestApplyChangesRejectsLongTXT(t *testing.T) {
	f := seeded()
	p := newTestProvider(t, f, Config{})
	long := strings.Repeat("x", maxTXTLength+1)
	limit := strings.Repeat("y", maxTXTLength)
	err := p.ApplyChanges(context.Background(), &plan.Changes{
		Create: []*endpoint.Endpoint{
			endpoint.NewEndpoint("long.example.com", "TXT", `"`+long+`"`),
			endpoint.NewEndpoint("limit.example.com", "TXT", `"`+limit+`"`),
		},
	})
	if err == nil || !strings.Contains(err.Error(), "long.example.com: TXT value of 256 characters") {
		t.Errorf("want the long TXT rejected, got %v", err)
	}
	state := f.state()
	if contains(state, "long.example.com TYPE=TXT aux=0 "+long) {
		t.Error("the long TXT value was written")
	}
	if !contains(state, "limit.example.com TYPE=TXT aux=0 "+limit) {
		t.Error("a TXT value of exactly 255 characters must be written")
	}
}

// TestApplyChangesKeepsWhatARefusedUpdateWouldReplace checks that an update
// with a refused target deletes nothing: the old value stays until the new one
// can be written, and accepted targets of the same record are added.
func TestApplyChangesKeepsWhatARefusedUpdateWouldReplace(t *testing.T) {
	f := seeded()
	p := newTestProvider(t, f, Config{})
	ctx := context.Background()
	if err := p.ApplyChanges(ctx, &plan.Changes{
		Create: []*endpoint.Endpoint{endpoint.NewEndpoint("grows.example.com", "TXT", `"old"`)},
	}); err != nil {
		t.Fatal(err)
	}

	long := `"` + strings.Repeat("x", maxTXTLength+1) + `"`
	for _, targets := range [][]string{{long}, {`"new"`, long}} {
		err := p.ApplyChanges(ctx, &plan.Changes{
			UpdateNew: []*endpoint.Endpoint{endpoint.NewEndpoint("grows.example.com", "TXT", targets...)},
		})
		if err == nil || !strings.Contains(err.Error(), "grows.example.com: TXT value of 256 characters") {
			t.Errorf("want the long TXT rejected, got %v", err)
		}
		if !contains(f.state(), "grows.example.com TYPE=TXT aux=0 old") {
			t.Errorf("targets %.20q: the old value is gone: %v", targets, f.state())
		}
	}
	if !contains(f.state(), "grows.example.com TYPE=TXT aux=0 new") {
		t.Error("the accepted target was not written")
	}

	if err := p.ApplyChanges(ctx, &plan.Changes{
		UpdateNew: []*endpoint.Endpoint{endpoint.NewEndpoint("grows.example.com", "TXT", `"new"`)},
	}); err != nil {
		t.Fatal(err)
	}
	if contains(f.state(), "grows.example.com TYPE=TXT aux=0 old") {
		t.Error("an update without a refused target must replace the old value")
	}
}

func TestMetrics(t *testing.T) {
	f := seeded()
	reg := prometheus.NewRegistry()
	p := newTestProvider(t, f, Config{Registerer: reg, ZoneCacheTTL: time.Hour})
	ctx := context.Background()

	if _, err := p.Records(ctx); err != nil {
		t.Fatal(err)
	}
	if err := p.ApplyChanges(ctx, &plan.Changes{
		Create: []*endpoint.Endpoint{endpoint.NewEndpoint("new.example.com", "A", "192.0.2.5")},
		Delete: []*endpoint.Endpoint{endpoint.NewEndpoint("x.other.net", "A", "198.51.100.1")},
		UpdateNew: []*endpoint.Endpoint{
			endpoint.NewEndpoint("www.example.com", "A", "192.0.2.12"),
		},
	}); err != nil {
		t.Fatal(err)
	}
	f.fail[actionGetDNS] = "zone_not_found"
	if _, err := p.Records(ctx); err == nil {
		t.Fatal("want error")
	}
	if err := p.ApplyChanges(ctx, &plan.Changes{
		Create: []*endpoint.Endpoint{endpoint.NewEndpoint("y.example.com", "A", "192.0.2.6")},
	}); err == nil {
		t.Fatal("want error")
	}

	m := p.m
	for _, c := range []struct {
		name string
		c    prometheus.Collector
		want float64
	}{
		{"get_domains ok", m.kasRequests.WithLabelValues(actionGetDomains, "success"), 1},
		// Records reads 3 zones, ApplyChanges 2.
		{"get_dns_settings ok", m.kasRequests.WithLabelValues(actionGetDNS, "success"), 5},
		{"get_dns_settings error", m.kasRequests.WithLabelValues(actionGetDNS, "error"), 2},
		{"add ok", m.kasRequests.WithLabelValues(actionAddDNS, "success"), 1},
		{"update ok", m.kasRequests.WithLabelValues(actionUpdateDNS, "success"), 1},
		{"delete ok", m.kasRequests.WithLabelValues(actionDeleteDNS, "success"), 2},
		{"records ok", m.operations.WithLabelValues(opRecords, "success"), 1},
		{"records error", m.operations.WithLabelValues(opRecords, "error"), 1},
		{"apply ok", m.operations.WithLabelValues(opApplyChanges, "success"), 1},
		{"apply error", m.operations.WithLabelValues(opApplyChanges, "error"), 1},
	} {
		if got := testutil.ToFloat64(c.c); got != c.want {
			t.Errorf("%s = %v, want %v", c.name, got, c.want)
		}
	}
	// Every label combination exists from the start: 5 actions × 2 results,
	// 5 histograms, 2 operations × 2 results.
	if n := testutil.CollectAndCount(reg); n != 19 {
		t.Errorf("registered %d series, want 19", n)
	}
}
