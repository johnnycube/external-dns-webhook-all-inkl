// Copyright (c) 2026 Johannes Küber
// SPDX-License-Identifier: MIT

package kasprovider

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/johnnycube/kasapi"
)

// supportedTypes are the record types the provider reports and writes. They
// are the intersection of what KAS stores and what external-dns plans for;
// everything else in a zone (CAA, system records) is left alone.
var supportedTypes = map[string]bool{
	"A": true, "AAAA": true, "CNAME": true, "MX": true, "NS": true, "SRV": true, "TXT": true,
}

// canonicalTarget renders a KAS record as an external-dns target. Records and
// AdjustEndpoints both produce this form, so the plan compares like with like
// and does not churn on cosmetic differences such as a trailing dot or quotes.
//
//   - A, AAAA — the address as stored.
//   - CNAME, NS — the host without a trailing dot, lower-cased.
//   - MX — "<priority> <host>", priority from record_aux.
//   - SRV — "<priority> <weight> <port> <host>.", priority from record_aux;
//     external-dns requires the trailing dot on SRV hosts.
//   - TXT — the payload in double quotes, the form the TXT registry writes.
func canonicalTarget(r kasapi.DNSRecord) string {
	switch strings.ToUpper(r.Type) {
	case "CNAME", "NS":
		return hostname(r.Data)
	case "MX":
		return strconv.Itoa(r.Aux) + " " + hostname(r.Data)
	case "SRV":
		return strconv.Itoa(r.Aux) + " " + srvRest(r.Data)
	case "TXT":
		return `"` + unquote(r.Data) + `"`
	default:
		return strings.TrimSpace(r.Data)
	}
}

// kasValue converts an external-dns target into the record_data and
// record_aux KAS stores. Host names are written absolute (trailing dot)
// because KAS, like a zone file, reads a name without one as relative to the
// zone.
func kasValue(recordType, target string) (data string, aux int, err error) {
	target = strings.TrimSpace(target)
	switch strings.ToUpper(recordType) {
	case "CNAME", "NS":
		return hostname(target) + ".", 0, nil
	case "MX":
		f := strings.Fields(target)
		if len(f) != 2 {
			return "", 0, fmt.Errorf("MX target %q: want \"<priority> <host>\"", target)
		}
		prio, err := priority(f[0])
		if err != nil {
			return "", 0, fmt.Errorf("MX target %q: %w", target, err)
		}
		return hostname(f[1]) + ".", prio, nil
	case "SRV":
		f := strings.Fields(target)
		if len(f) != 4 {
			return "", 0, fmt.Errorf("SRV target %q: want \"<priority> <weight> <port> <host>\"", target)
		}
		prio, err := priority(f[0])
		if err != nil {
			return "", 0, fmt.Errorf("SRV target %q: %w", target, err)
		}
		return srvRest(strings.Join(f[1:], " ")), prio, nil
	case "TXT":
		return unquote(target), 0, nil
	default:
		return target, 0, nil
	}
}

// maxTXTLength is the longest TXT value the provider writes: one DNS
// character-string. A longer value has to be split into several strings, and
// how KAS stores and reports such a record is unverified — a value that reads
// back in another form would be rewritten on every sync.
const maxTXTLength = 255

// validTarget reports whether target can be written as a KAS record of
// recordType.
func validTarget(recordType, target string) error {
	data, _, err := kasValue(recordType, target)
	if err != nil {
		return err
	}
	if strings.EqualFold(recordType, "TXT") && len(data) > maxTXTLength {
		return fmt.Errorf("TXT value of %d characters: the limit is %d, one DNS string", len(data), maxTXTLength)
	}
	return nil
}

// normalizeTarget brings a desired target into canonical form. A target that
// does not parse is returned unchanged so ApplyChanges reports the error
// instead of AdjustEndpoints hiding it.
func normalizeTarget(recordType, target string) string {
	data, aux, err := kasValue(recordType, target)
	if err != nil {
		return target
	}
	return canonicalTarget(kasapi.DNSRecord{Type: recordType, Data: data, Aux: aux})
}

func priority(s string) (int, error) {
	p, err := strconv.ParseUint(s, 10, 16)
	if err != nil {
		return 0, fmt.Errorf("priority %q is not a number between 0 and 65535", s)
	}
	return int(p), nil
}

func hostname(s string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(s), "."))
}

// srvRest normalizes "<weight> <port> <host>" to a single-spaced form with an
// absolute host.
func srvRest(s string) string {
	f := strings.Fields(s)
	if len(f) == 0 {
		return ""
	}
	f[len(f)-1] = hostname(f[len(f)-1]) + "."
	return strings.Join(f, " ")
}

// unquote strips one pair of surrounding double quotes.
func unquote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return s[1 : len(s)-1]
	}
	return s
}

// fqdn joins a KAS record name and its zone; "" is the apex.
func fqdn(name, zone string) string {
	zone = hostname(zone)
	name = strings.TrimSuffix(strings.TrimSpace(name), ".")
	if name == "" || name == "@" {
		return zone
	}
	return strings.ToLower(name) + "." + zone
}

// splitName finds the zone that holds dnsName and returns the record name
// relative to it. KAS has one zone per registered domain — a subdomain has no
// zone of its own — so the longest matching zone wins and deeper labels go
// into a dotted record name.
func splitName(dnsName string, zones []string) (zone, name string, err error) {
	n := hostname(dnsName)
	best := ""
	for _, z := range zones {
		if (n == z || strings.HasSuffix(n, "."+z)) && len(z) > len(best) {
			best = z
		}
	}
	if best == "" {
		return "", "", fmt.Errorf("%s is in none of the KAS zones %v", dnsName, zones)
	}
	if n == best {
		return best, "", nil
	}
	return best, strings.TrimSuffix(n, "."+best), nil
}
