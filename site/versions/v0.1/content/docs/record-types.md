---
title: Record types and TTL at all-inkl.com
linkTitle: Record types and TTL
weight: 40
description: A, AAAA, CNAME, MX, NS, SRV and TXT records at all-inkl.com through external-dns, DNSEndpoint examples, and why a TTL annotation has no effect.
---

external-dns-webhook-all-inkl reads and writes A, AAAA, CNAME, MX, NS, SRV and TXT records. Other types in a zone, CAA
for example, are invisible to external-dns and stay as they are.

| Type | Target in external-dns | In KAS |
|---|---|---|
| A, AAAA | `192.0.2.80`, `2001:db8::80` | the same |
| CNAME, NS | `example.org` | `example.org.`, with a dot at the end |
| MX | `10 mx1.example.net` | data `mx1.example.net.`, priority 10 in the field `record_aux` |
| SRV | `10 5 5269 xmpp.example.org.` | data `5 5269 xmpp.example.org.`, priority 10 in `record_aux` |
| TXT | `"site-verification=abc123"` | `site-verification=abc123`, without the quotes |

KAS stores one record per value. A name with two addresses is two records.

Three things in this table rest on the documentation of the API and not on a test with a live account: that KAS returns
the host of a CNAME, MX or NS record with the dot it was given, that the priority of an SRV record belongs into
`record_aux`, and that a TXT value comes back as it was written. If one of them is wrong, external-dns sees a difference
on every run and changes the record again and again. Watch the log of the webhook for the same `action=update` line in
every interval.

A TXT value of more than 255 characters, such as many DKIM keys, is refused with
[an error](/docs/troubleshooting#txt-value-of-300-characters-the-limit-is-255-one-dns-string). How KAS stores one is not
known. Enter such a record in the KAS panel.

If a TXT record that external-dns owns grows beyond 255 characters, an SPF record for example, the old value stays in the
zone and the error comes back in every run until the new value is short enough.

## MX, SRV, TXT and NS records

Services, Ingresses and routes only give A, AAAA and CNAME records. The other types come from the resource `DNSEndpoint`,
whose CRD the chart of external-dns installs. Add the source `crd`. The types have to be in `managedRecordTypes`, as they are in
the values of the [installation](/docs/getting-started#write-valuesyaml):

```yaml {filename="values.yaml"}
sources:
  - service
  - ingress
  - crd

managedRecordTypes: [A, AAAA, CNAME, MX, SRV, TXT, NS]
```

```yaml
apiVersion: externaldns.k8s.io/v1alpha1
kind: DNSEndpoint
metadata:
  name: mail
spec:
  endpoints:
    - dnsName: sub.example.org
      recordType: MX
      targets: ["10 mx1.example.net", "20 mx2.example.net"]
    - dnsName: _xmpp._tcp.example.org
      recordType: SRV
      targets: ["10 5 5269 xmpp.example.org."]
    - dnsName: verify.example.org
      recordType: TXT
      targets: ["site-verification=abc123"]
```

Without `managedRecordTypes`, external-dns handles A, AAAA and CNAME only. It then ignores the other types in a
`DNSEndpoint`, and also the MX and TXT records in your zone, with
[a risk for your mail](/docs/what-it-changes#a-cname-beside-mx-and-txt-records).

## Why there is no TTL

The KAS API has no field for a TTL, so there is nothing that the webhook could set. It drops the annotation
`external-dns.kubernetes.io/ttl` and `recordTTL` of a `DNSEndpoint` before external-dns compares the records. Both are
allowed and have no effect. If the webhook kept them, external-dns would find a difference on every run and try to
change the record each time.

Settings for other providers, such as `cloudflare-proxied`, are dropped in the same way.
