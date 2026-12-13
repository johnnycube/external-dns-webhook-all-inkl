---
title: What external-dns can change and delete
linkTitle: What it can change
weight: 50
description: Which records external-dns can create, overwrite and delete in an all-inkl.com zone, the policies, the domain filter, and the one dry run that writes nothing.
---

external-dns decides what happens to a record, and external-dns-webhook-all-inkl carries it out. With the settings from
the [installation](/docs/getting-started), external-dns creates records for names that are free and changes those it
has marked as its own. It deletes no name, but removes extra values of a name it owns.

## What it leaves alone

With the TXT registry (`registry: txt`), none of these are changed or deleted:

- every record without an [ownership record](/docs/ownership) of this external-dns, whatever its type;
- CAA and all other types the webhook does not know;
- records that KAS marks as not changeable or not deletable, such as its default NS records;
- every name outside the [domain filter](#the-domain-filter).

If the cluster wants a name that has an A, AAAA or CNAME record which external-dns does not own, nothing is written. With
`logLevel: debug`, external-dns [says which](/docs/existing-records#find-the-names-that-are-taken). For the other types
that is only so with the setting in the next section.

## A CNAME beside MX and TXT records

{{< callout type="warning" >}}
Never use a host name as the target of the domain itself, or of a name that has MX or TXT records. The target becomes a
CNAME, and DNS allows no other record beside a CNAME. Mail to that name may stop arriving.
{{< /callout >}}

external-dns plans only with the types in `managedRecordTypes`. By default these are A, AAAA and CNAME, so it does not
notice an MX or TXT record and takes the name for free. In a test, an Ingress with a host name as target got its CNAME
beside MX and TXT records made by hand, at the domain itself too. The values of the
[installation](/docs/getting-started#write-valuesyaml) therefore name all types the webhook knows:

```yaml {filename="values.yaml"}
managedRecordTypes: [A, AAAA, CNAME, MX, SRV, TXT, NS]
```

With that, a name that has one of these records counts as taken. Your MX and TXT records have no owner, so external-dns
neither changes nor deletes them. The setting has limits:

- CAA records, other types the webhook does not know, and records that KAS marks as read-only stay invisible. A CNAME can
  still be written beside them.
- A name with only an MX or TXT record gets no A record either, though DNS would allow it, and only the debug log of
  external-dns says so. Create the A record by hand and [hand it over](/docs/existing-records#write-the-ownership-record).
- It protects a name, not its address. If external-dns owns the A record of a name with an MX record, and the target
  becomes a host name under `sync`, it deletes the A record and writes no CNAME.

## What it overwrites

Once external-dns owns a name, it owns all values of that name and type. If you add a second A record to `app` by hand,
the next run deletes it:

```text
level=INFO msg=applied action=delete zone=example.org name=app type=A data=192.0.2.99 id=1020
```

The policy does not prevent that. To external-dns this is a change of `app`, not a deletion, and it happens under
`upsert-only` too. A record of another type at the same name, a TXT record for instance, stays.

Two records with the same name, type and value are one value to external-dns. The next change to that name deletes the
second copy.

Before every change the webhook reads the zone again and compares. It updates a record in place where it can, so that one
KAS call does the work of two.

## Policies

`policy` in the values of the chart is the most important setting on this page.

| Policy | Creates | Changes its own records | Deletes its own records |
|---|---|---|---|
| `create-only` | yes | no | no |
| `upsert-only` | yes | yes | no, only extra values |
| `sync` | yes | yes | yes |

With `sync`, a record disappears when the Service, Ingress or route does. That includes a namespace deleted by mistake
and a `labelFilter` that suddenly matches nothing. Begin with `upsert-only`, and change to `sync` when the log has shown for a
while that external-dns plans what you expect.

Under `upsert-only` a name cannot change its type. If the target of `www` changes from a host name to an address,
external-dns asks for the A record and leaves the CNAME, and DNS allows nothing else beside a CNAME. Delete the CNAME and
its ownership record `edns-cname.www` by hand, or use `sync`, which deletes the old record.

## Never without a registry

{{< callout type="warning" >}}
`registry: noop` switches the ownership check off. external-dns then overwrites every record whose name and type the
cluster wants, under `upsert-only` too. With `policy: sync` it also deletes every record of the managed types that no
object in the cluster asks for. In a test, that removed the A record of the domain itself.
{{< /callout >}}

## Two clusters in one zone

Give each cluster its own `txtOwnerId`. Then a name belongs to the cluster that wrote it first, and the other one leaves it
alone.

With the same id, both take all records for their own. Under `upsert-only` they overwrite a name that both want in turn, in
every run. Under `sync` each also deletes what only the other one wants.

## Dry run

Set `DRY_RUN` to `"true"` in the environment of the webhook. It then reads the zone, logs every call that a change would
need, and sends none of them:

```text
level=INFO msg="dry run: skipping KAS call" action=update zone=example.org name=mail type=A data=192.0.2.26 id=1006
```

The calls appear again in every run, because nothing has changed in the zone.

{{< callout type="warning" >}}
Do not use `--dry-run` of external-dns with this webhook. external-dns 0.24 logs
`running in dry-run mode. No changes to DNS records will be made.` and still sends the changes to a webhook provider, and
the webhook writes them.
{{< /callout >}}

## The domain filter

`DOMAIN_FILTER` in the environment of the webhook names the domains, separated by commas. The webhook does not start
without it, so a forgotten setting cannot put every domain of the KAS login under external-dns.

The filter matches a domain and everything below it. `lan.example.org` limits external-dns to names such as
`nas.lan.example.org`, and the webhook still reads the whole zone `example.org`, because KAS has no smaller unit. With
`EXCLUDE_DOMAIN_FILTER` you take a part out again.

external-dns asks the webhook for this filter when it starts, and combines it with its own `domainFilters`: a name has to
match both. After a change of one of them, restart the pod.

The webhook keeps to the filter itself. It does not show external-dns a record outside it, and a change to such a name
is refused with [`outside the domain filter`](/docs/troubleshooting#outside-the-domain-filter), while the rest of the
change set is carried out. The filter does not limit the KAS login, which can
[still reach everything else](/docs/security#the-kas-login) in its account.
