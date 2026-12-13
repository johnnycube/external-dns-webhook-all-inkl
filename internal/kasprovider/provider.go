// Copyright (c) 2026 Johannes Küber
// SPDX-License-Identifier: MIT

// Package kasprovider implements the external-dns provider interface on top of
// the all-inkl.com KAS API.
//
// external-dns thinks in endpoints: one name and type with a set of targets.
// KAS stores one record per value. Records groups KAS records into endpoints;
// ApplyChanges diffs the desired targets against a fresh read of the zone and
// issues the minimum number of add, update and delete calls — every KAS call
// costs a flood-protection delay, so fewer calls is the main design goal.
package kasprovider

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/johnnycube/kasapi"
	"github.com/prometheus/client_golang/prometheus"
	"sigs.k8s.io/external-dns/endpoint"
	"sigs.k8s.io/external-dns/plan"
	"sigs.k8s.io/external-dns/provider"
)

// Config tunes a Provider.
type Config struct {
	// DomainFilter limits which zones are read and which names are managed.
	// Nil or empty manages every domain of the KAS account.
	DomainFilter *endpoint.DomainFilter
	// ZoneCacheTTL is how long the domain list from get_domains is reused.
	// Domains change rarely, and caching saves one KAS call per sync.
	ZoneCacheTTL time.Duration
	// Timeout bounds one Records or ApplyChanges call. The webhook framework
	// passes no deadline of its own, and a large change set waits out many
	// flood delays.
	Timeout time.Duration
	// DryRun logs the KAS calls ApplyChanges would make without making them.
	DryRun bool
	Logger *slog.Logger
	// Registerer receives the provider's metrics. Nil keeps them unregistered.
	Registerer prometheus.Registerer
}

// Provider is an external-dns provider for KAS-hosted zones. It is safe for
// concurrent use; the KAS client serializes the calls themselves.
type Provider struct {
	provider.BaseProvider

	kas    *kasapi.Client
	filter *endpoint.DomainFilter
	cfg    Config
	log    *slog.Logger
	now    func() time.Time
	m      *metrics

	mu      sync.Mutex
	zones   []string
	zonesAt time.Time
}

// New returns a Provider that talks to KAS through client.
func New(client *kasapi.Client, cfg Config) *Provider {
	if cfg.DomainFilter == nil {
		cfg.DomainFilter = &endpoint.DomainFilter{}
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 5 * time.Minute
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Provider{
		kas: client, filter: cfg.DomainFilter, cfg: cfg, log: cfg.Logger, now: time.Now,
		m: newMetrics(cfg.Registerer),
	}
}

// GetDomainFilter is what the webhook reports to external-dns on negotiation.
func (p *Provider) GetDomainFilter() endpoint.DomainFilterInterface { return p.filter }

// Records returns the managed records of every zone in scope. One zone that
// cannot be read fails the whole call: external-dns then skips the sync and
// retries on the next one, instead of planning against a partial view in
// which that zone's records — ownership records included — are missing.
func (p *Provider) Records(ctx context.Context) (_ []*endpoint.Endpoint, err error) {
	ctx, cancel := context.WithTimeout(ctx, p.cfg.Timeout)
	defer cancel()
	defer func() { p.m.operation(opRecords, err) }()

	zones, err := p.Zones(ctx)
	if err != nil {
		return nil, err
	}
	var out []*endpoint.Endpoint
	for _, zone := range zones {
		recs, err := p.listZone(ctx, zone)
		if err != nil {
			return nil, err
		}
		out = append(out, p.endpoints(zone, recs)...)
	}
	return out, nil
}

// listZone reads the records of one zone with get_dns_settings.
func (p *Provider) listZone(ctx context.Context, zone string) (recs []kasapi.DNSRecord, err error) {
	err = p.m.kas(actionGetDNS, func() error {
		recs, err = p.kas.DNS.List(ctx, zone)
		return err
	})
	return recs, err
}

// endpoints groups the records of one zone into endpoints.
func (p *Provider) endpoints(zone string, recs []kasapi.DNSRecord) []*endpoint.Endpoint {
	byKey := map[string]*endpoint.Endpoint{}
	var order []string
	for _, r := range recs {
		if !managed(r) {
			continue
		}
		name := fqdn(r.Name, zone)
		if !p.filter.Match(name) {
			continue
		}
		typ := strings.ToUpper(r.Type)
		key := name + " " + typ
		ep, ok := byKey[key]
		if !ok {
			ep = endpoint.NewEndpoint(name, typ)
			byKey[key] = ep
			order = append(order, key)
		}
		ep.Targets = append(ep.Targets, canonicalTarget(r))
	}
	out := make([]*endpoint.Endpoint, 0, len(order))
	for _, k := range order {
		out = append(out, byKey[k])
	}
	return out
}

// managed reports whether the provider may report and change r. Read-only
// records are KAS system records such as the default NS set; reporting them
// would invite external-dns to plan changes KAS refuses.
func managed(r kasapi.DNSRecord) bool {
	return supportedTypes[strings.ToUpper(r.Type)] && r.Changeable && r.Deletable
}

// AdjustEndpoints rewrites desired endpoints into the form Records reports.
// KAS has no per-record TTL and no provider-specific settings, so both are
// dropped — otherwise every sync would plan an update that can never stick.
func (p *Provider) AdjustEndpoints(eps []*endpoint.Endpoint) ([]*endpoint.Endpoint, error) {
	for _, ep := range eps {
		ep.RecordTTL = 0
		ep.ProviderSpecific = nil
		for i, t := range ep.Targets {
			ep.Targets[i] = normalizeTarget(ep.RecordType, t)
		}
	}
	return eps, nil
}

// Zones returns the KAS domains in scope, from cache while it is fresh. A
// domain is in scope when the filter matches it or one of its subdomains,
// since names under a subdomain live in the parent's zone.
func (p *Provider) Zones(ctx context.Context) ([]string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.zones != nil && p.now().Sub(p.zonesAt) < p.cfg.ZoneCacheTTL {
		return p.zones, nil
	}
	var domains []kasapi.Domain
	err := p.m.kas(actionGetDomains, func() (err error) {
		domains, err = p.kas.Domains.List(ctx)
		return err
	})
	if err != nil {
		return nil, err
	}
	zones := []string{}
	for _, d := range domains {
		z := hostname(d.Name)
		if z != "" && (p.filter.Match(z) || p.filter.MatchParent(z)) {
			zones = append(zones, z)
		}
	}
	sort.Strings(zones)
	p.zones, p.zonesAt = zones, p.now()
	p.log.Debug("loaded KAS zones", "zones", zones)
	return zones, nil
}

// rrset is the desired change for one name and type.
type rrset struct {
	zone, name, typ string
	remove          []string // canonical targets to delete
	want            []string // canonical targets that must exist
	owns            string   // for an ownership record: the name of the record it marks
	exact           bool     // delete every other target of the rrset (updates)
}

// ApplyChanges brings the zones in line with changes. It reads each affected
// zone once and works from that state rather than from UpdateOld, so a record
// changed by hand since the last sync is corrected rather than tripped over.
// Deletions run before additions, which lets a name switch from A to CNAME.
// It carries on past a failed call and returns all errors joined;
// external-dns retries on the next sync.
func (p *Provider) ApplyChanges(ctx context.Context, changes *plan.Changes) (err error) {
	ctx, cancel := context.WithTimeout(ctx, p.cfg.Timeout)
	defer cancel()
	defer func() { p.m.operation(opApplyChanges, err) }()

	zones, err := p.Zones(ctx)
	if err != nil {
		return err
	}
	c := collect(changes, zones, p.filter)
	sets, errs := c.sets(), c.errs

	current := map[string][]kasapi.DNSRecord{}
	for _, s := range sets {
		if _, ok := current[s.zone]; ok {
			continue
		}
		recs, err := p.listZone(ctx, s.zone)
		if err != nil {
			return errors.Join(append(errs, err)...)
		}
		current[s.zone] = recs
	}

	ops := operations{unowned: c.unowned}
	for _, s := range sets {
		ops.plan(s, current[s.zone])
	}
	errs = append(errs, p.run(ctx, ops)...)
	return errors.Join(errs...)
}

// collect turns a change set into rrsets keyed by zone, name and type. Names
// outside filter are errors.
func collect(changes *plan.Changes, zones []string, filter *endpoint.DomainFilter) *collector {
	c := &collector{zones: zones, filter: filter, byKey: map[string]*rrset{}, unowned: map[string]bool{}}
	for _, ep := range changes.Delete {
		if s, t := c.add(ep); s != nil {
			s.remove = append(s.remove, t...)
		}
	}
	for _, ep := range changes.UpdateNew {
		if s, t := c.add(ep); s != nil {
			s.want = append(s.want, t...)
			// With a refused target, nothing may go: the old value would be
			// deleted and the new one not written.
			s.exact = len(t) == len(ep.Targets)
		}
	}
	for _, ep := range changes.Create {
		if s, t := c.add(ep); s != nil {
			s.want = append(s.want, t...)
		}
	}
	return c
}

// ownedName is the name of the record ep marks as owned, or "" when ep is no
// ownership record. The TXT registry of external-dns labels its records so.
func ownedName(ep *endpoint.Endpoint) string {
	return hostname(ep.Labels[endpoint.OwnedRecordLabelKey])
}

// collector accumulates rrsets in first-seen order, plus the errors of
// endpoints that cannot be placed or parsed.
type collector struct {
	zones  []string
	filter *endpoint.DomainFilter
	byKey  map[string]*rrset
	order  []string
	errs   []error
	// unowned names the records whose ownership record was refused.
	unowned map[string]bool
}

// sets returns the rrsets in first-seen order.
func (c *collector) sets() []*rrset {
	out := make([]*rrset, 0, len(c.order))
	for _, k := range c.order {
		out = append(out, c.byKey[k])
	}
	return out
}

// refuse records why ep is left out.
func (c *collector) refuse(ep *endpoint.Endpoint, err error) {
	c.errs = append(c.errs, err)
	if owned := ownedName(ep); owned != "" {
		c.unowned[owned] = true
	}
}

// add returns the rrset for ep and its canonical targets. Targets that do not
// parse are recorded as errors and left out; an endpoint outside the domain
// filter or outside every zone yields a nil rrset. external-dns applies the
// filter as well, but Records never reports a name outside it, so a change to
// one would hit records external-dns has not seen.
func (c *collector) add(ep *endpoint.Endpoint) (*rrset, []string) {
	if !c.filter.Match(ep.DNSName) {
		c.refuse(ep, fmt.Errorf("%s: outside the domain filter", ep.DNSName))
		return nil, nil
	}
	zone, name, err := splitName(ep.DNSName, c.zones)
	if err != nil {
		c.refuse(ep, err)
		return nil, nil
	}
	typ := strings.ToUpper(ep.RecordType)
	key := zone + "|" + name + "|" + typ
	s, ok := c.byKey[key]
	if !ok {
		s = &rrset{zone: zone, name: name, typ: typ, owns: ownedName(ep)}
		c.byKey[key] = s
		c.order = append(c.order, key)
	}
	targets := make([]string, 0, len(ep.Targets))
	for _, t := range ep.Targets {
		if err := validTarget(typ, t); err != nil {
			c.refuse(ep, fmt.Errorf("%s: %w", ep.DNSName, err))
			continue
		}
		targets = append(targets, normalizeTarget(typ, t))
	}
	return s, targets
}

// operations are the KAS calls for one ApplyChanges, in execution order.
type operations struct {
	deletes []operation
	updates []operation
	creates []operation
	unowned map[string]bool // names that must not be created: they would have no owner
}

// operation is one KAS call for a record.
type operation struct {
	kasapi.DNSRecord
	owns string // see rrset
}

// plan adds the calls that turn the current records of s into the desired
// state. A record that has to go and a target that has to appear are paired
// into one update_dns_settings — one call instead of two.
func (o *operations) plan(s *rrset, current []kasapi.DNSRecord) {
	want := set(s.want)
	remove := set(s.remove)

	var stale []operation
	present := map[string]bool{}
	for _, r := range current {
		if !managed(r) || fqdn(r.Name, s.zone) != fqdn(s.name, s.zone) || !strings.EqualFold(r.Type, s.typ) {
			continue
		}
		t := canonicalTarget(r)
		switch {
		case want[t] && !present[t]:
			present[t] = true
		case remove[t], s.exact, want[t]: // want[t] here: a duplicate of a kept record
			stale = append(stale, operation{r, s.owns})
		}
	}

	var missing []operation
	for _, t := range s.want {
		if present[t] {
			continue
		}
		present[t] = true
		data, aux, _ := kasValue(s.typ, t) // collect drops targets that do not parse
		missing = append(missing, operation{kasapi.DNSRecord{Zone: s.zone, Name: s.name, Type: s.typ, Data: data, Aux: aux}, s.owns})
	}

	for len(stale) > 0 && len(missing) > 0 {
		r := missing[0]
		r.ID = stale[0].ID
		o.updates = append(o.updates, r)
		stale, missing = stale[1:], missing[1:]
	}
	o.deletes = append(o.deletes, stale...)
	o.creates = append(o.creates, missing...)
}

func set(items []string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, i := range items {
		m[i] = true
	}
	return m
}

// ownershipFirst sorts ownership records before all others. external-dns marks
// its records with them and takes a record without one for somebody else's, for
// good. An ownership record alone does less harm: the next sync adds its record.
func ownershipFirst(a, b operation) int {
	rank := func(o operation) int {
		if o.owns != "" {
			return 0
		}
		return 1
	}
	return rank(a) - rank(b)
}

// run executes ops: deletes, then updates, then creates. A record never ends
// up without its ownership record, also when a call fails or the rest is cut
// off: ownership records are created first and deleted last, the order in
// which external-dns lists deletions, and the second half of such a pair is
// skipped when the first one failed.
func (p *Provider) run(ctx context.Context, ops operations) []error {
	errs := p.runDeletes(ctx, ops.deletes)
	for _, r := range ops.updates {
		if err := p.call("update", r, func() error {
			return p.m.kas(actionUpdateDNS, func() error { return p.kas.DNS.Update(ctx, r.DNSRecord) })
		}); err != nil {
			errs = append(errs, err)
		}
	}
	return append(errs, p.runCreates(ctx, ops.creates, ops.unowned)...)
}

func (p *Provider) runDeletes(ctx context.Context, deletes []operation) (errs []error) {
	kept := map[string]bool{} // names with a record that could not be deleted
	for _, r := range deletes {
		if kept[r.owns] {
			p.skip("delete", r, "the record it marks could not be deleted")
			continue
		}
		err := p.call("delete", r, func() error {
			err := p.m.kas(actionDeleteDNS, func() error { return p.kas.DNS.Delete(ctx, r.ID) })
			if errors.Is(err, kasapi.ErrNotFound) {
				return nil // already gone; the desired state holds
			}
			return err
		})
		if err != nil {
			errs = append(errs, err)
			if r.owns == "" {
				kept[fqdn(r.Name, r.Zone)] = true
			}
		}
	}
	return errs
}

// runCreates adds the names whose ownership record fails to unowned.
func (p *Provider) runCreates(ctx context.Context, creates []operation, unowned map[string]bool) (errs []error) {
	slices.SortStableFunc(creates, ownershipFirst)
	for _, r := range creates {
		if r.owns == "" && unowned[fqdn(r.Name, r.Zone)] {
			p.skip("create", r, "its ownership record could not be written")
			continue
		}
		err := p.call("create", r, func() error {
			return p.m.kas(actionAddDNS, func() error {
				_, err := p.kas.DNS.Create(ctx, r.DNSRecord)
				return err
			})
		})
		if err != nil {
			errs = append(errs, err)
			if r.owns != "" {
				unowned[r.owns] = true
			}
		}
	}
	return errs
}

// call makes one KAS call for r and logs its result, or only logs it in a dry
// run.
func (p *Provider) call(action string, r operation, do func() error) error {
	log := p.log.With("action", action, "zone", r.Zone, "name", r.Name, "type", r.Type, "data", r.Data, "id", r.ID)
	if p.cfg.DryRun {
		log.Info("dry run: skipping KAS call")
		return nil
	}
	if err := do(); err != nil {
		log.Error("KAS call failed", "error", err)
		return fmt.Errorf("%s %s %s.%s: %w", action, r.Type, r.Name, r.Zone, err)
	}
	log.Info("applied")
	return nil
}

func (p *Provider) skip(action string, r operation, why string) {
	p.log.Warn("skipped: "+why, "action", action, "zone", r.Zone, "name", r.Name, "type", r.Type)
}
