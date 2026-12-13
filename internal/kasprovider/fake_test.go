// Copyright (c) 2026 Johannes Küber
// SPDX-License-Identifier: MIT

package kasprovider

import (
	"encoding/xml"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/johnnycube/kasapi"
	"github.com/johnnycube/kasapi/kasapitest"
)

// fakeRecord is a record in the fake account.
type fakeRecord struct {
	zone, name, typ, data string
	aux                   int
	readOnly              bool
}

// fakeKAS is a stateful KAS account behind kasapitest: get_domains and the
// four DNS actions, with call counting.
type fakeKAS struct {
	mu      sync.Mutex
	domains []string
	records map[string]*fakeRecord
	nextID  int
	calls   map[string]int
	fail    map[string]string // action -> fault code
	// failRecord fails every write to these records, named as "TYPE name".
	failRecord map[string]bool
	// cutOff makes every write after maxWrites fail, like a change set that
	// is cut off.
	cutOff    bool
	maxWrites int
	writes    int
}

func newFakeKAS(domains ...string) *fakeKAS {
	return &fakeKAS{domains: domains, records: map[string]*fakeRecord{}, nextID: 1, calls: map[string]int{}, fail: map[string]string{}}
}

func (f *fakeKAS) add(r fakeRecord) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.records[strconv.Itoa(f.nextID)] = &r
	f.nextID++
}

// state lists the records as "name.zone TYPE aux data", sorted.
func (f *fakeKAS) state() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, r := range f.records {
		out = append(out, fmt.Sprintf("%s TYPE=%s aux=%d %s", fqdn(r.name, r.zone), r.typ, r.aux, r.data))
	}
	sort.Strings(out)
	return out
}

func (f *fakeKAS) count(action string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[action]
}

func item(kv ...string) string {
	var b strings.Builder
	b.WriteString("<item>")
	for i := 0; i+1 < len(kv); i += 2 {
		var v strings.Builder
		_ = xml.EscapeText(&v, []byte(kv[i+1]))
		b.WriteString(kasapitest.MapItem(kv[i], v.String()))
	}
	b.WriteString("</item>")
	return b.String()
}

func str(p map[string]any, k string) string {
	switch v := p[k].(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return ""
}

func (f *fakeKAS) handle(action string, p map[string]any) (string, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[action]++
	if code := f.fail[action]; code != "" {
		return "", code
	}
	if action == "add_dns_settings" || action == "update_dns_settings" || action == "delete_dns_settings" {
		typ, name := str(p, "record_type"), str(p, "record_name")
		if r, ok := f.records[str(p, "record_id")]; ok {
			typ, name = r.typ, r.name
		}
		if f.failRecord[typ+" "+name] {
			return "", "refused"
		}
		if f.cutOff && f.writes >= f.maxWrites {
			return "", "cut_off"
		}
		f.writes++
	}
	switch action {
	case "get_domains":
		out := ""
		for _, d := range f.domains {
			out += item("domain_name", d, "is_active", "Y")
		}
		return out, ""
	case "get_dns_settings":
		zone := strings.TrimSuffix(str(p, "zone_host"), ".")
		ids := make([]string, 0, len(f.records))
		for id := range f.records {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		out := ""
		for _, id := range ids {
			r := f.records[id]
			if r.zone != zone {
				continue
			}
			yn := "Y"
			if r.readOnly {
				yn = "N"
			}
			out += item("record_id", id, "record_name", r.name, "record_type", r.typ, "record_data", r.data,
				"record_aux", strconv.Itoa(r.aux), "record_changeable", yn, "record_deleteable", yn)
		}
		return out, ""
	case "add_dns_settings":
		id := strconv.Itoa(f.nextID)
		f.nextID++
		aux, _ := strconv.Atoi(str(p, "record_aux"))
		f.records[id] = &fakeRecord{
			zone: strings.TrimSuffix(str(p, "zone_host"), "."), name: str(p, "record_name"),
			typ: str(p, "record_type"), data: str(p, "record_data"), aux: aux,
		}
		return id, ""
	case "update_dns_settings":
		r, ok := f.records[str(p, "record_id")]
		if !ok {
			return "", "record_id_not_found"
		}
		r.name, r.data = str(p, "record_name"), str(p, "record_data")
		r.aux, _ = strconv.Atoi(str(p, "record_aux"))
		return "TRUE", ""
	case "delete_dns_settings":
		if _, ok := f.records[str(p, "record_id")]; !ok {
			return "", "record_id_not_found"
		}
		delete(f.records, str(p, "record_id"))
		return "TRUE", ""
	}
	return "", "unknown_action_" + action
}

// newTestProvider wires a Provider to a fake account.
func newTestProvider(t *testing.T, f *fakeKAS, cfg Config) *Provider {
	t.Helper()
	srv := kasapitest.New(t, f.handle)
	client, err := kasapi.New(kasapi.Config{
		Login: "w0123456", Password: srv.Password, AuthType: kasapi.AuthPlain,
		APIEndpoint: srv.APIURL(), AuthEndpoint: srv.AuthURL(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return New(client, cfg)
}
