---
title: Ownership TXT records in an all-inkl.com zone
linkTitle: Ownership
weight: 60
description: What TXT records of external-dns such as edns-a.app or a-app mean, how txtPrefix helps with the domain itself, and what happens when one is missing.
---

external-dns keeps no database. For each record it creates, it has external-dns-webhook-all-inkl write a second one, a
TXT record that names the owner. With `txtOwnerId: my-cluster` and the `txtPrefix` of the
[installation](/docs/getting-started#write-valuesyaml), a zone looks like this:

```console
$ kascli get dns --zone example.org
ID     NAME              TYPE    DATA                                                                                             AUX
1000   edns-a.app        TXT     heritage=external-dns,external-dns/owner=my-cluster,external-dns/resource=ingress/default/app    0
1001   edns-cname.shop   TXT     heritage=external-dns,external-dns/owner=my-cluster,external-dns/resource=service/default/shop   0
1002   app               A       192.0.2.80                                                                                       0
1003   shop              CNAME   example.org.                                                                                     0
```

The name of the TXT record is made of the prefix, the type and the name of the record it belongs to. Without a
`txtPrefix` it is `a-app` and `cname-shop`. `resource` is the object in the cluster, with its namespace. Anybody can query
these records, so do not put a secret into a namespace or the name of an Ingress.

external-dns changes and deletes a record only if the owner in its TXT record is its own `txtOwnerId`. If you delete
the TXT record, external-dns lets go of the name. Change `txtOwnerId`, and it lets go of all of them.

## Records for the domain itself

Without a `txtPrefix`, external-dns cannot manage `example.org` itself. The name `a-` plus `example.org` is
`a-example.org`. That is another domain, not a name in your zone. The webhook refuses this ownership record, does not write
the A record either, and reports the error in every run:

```text
level=WARN msg="skipped: its ownership record could not be written" action=create zone=example.org name="" type=A
level=error msg="Failed to apply changes: a-example.org: outside the domain filter"
```

The prefix of the installation ends with a dot. It puts the type into a label of its own, and the name stays in the zone:

```yaml {filename="values.yaml"}
txtPrefix: "edns-%{record_type}."
```

| Record | Ownership record by default | With the prefix |
|---|---|---|
| `example.org` | `a-example.org`, refused | `edns-a.example.org` |
| `app.example.org` | `a-app.example.org` | `edns-a.app.example.org` |

The same happens with a [filter on a subdomain](/docs/what-it-changes#the-domain-filter). With the filter
`lan.example.org` and a record for `lan.example.org`, the ownership record `a-lan.example.org` lies outside the filter and is
refused. The prefix helps here too.

Set the prefix before external-dns writes its first record. If you add or change it later, external-dns does not find its
old ownership records, and all records it has made are without an owner. Do not take the prefix over into an external-dns
that has run without one. Put the old prefix back, and it finds them again. To keep the new one, you have to write an
[ownership record](/docs/existing-records#write-the-ownership-record) with the new name for each record.

## Wildcards

The ownership record of `*.example.org` is called `a-*.example.org`, or `edns-a.*.example.org` with the prefix above. Whether
KAS accepts an asterisk in the middle of a name has not been tested. external-dns can write a word in its place:

```yaml {filename="values.yaml"}
extraArgs:
  txt-wildcard-replacement: wildcard-record
```

With the prefix, the name becomes `edns-a.wildcard-record.example.org`.

{{< callout type="warning" >}}
The zone must not have a record with the name of this word, and never get one. external-dns takes the ownership record of
the wildcard for that of `wildcard-record.example.org` as well. In a test with the word `any` and `policy: sync`, it
deleted a record `any.example.org` that had been made by hand.
{{< /callout >}}

Like the prefix, the word has to be set from the beginning.

## When an ownership record is missing

The webhook leaves no record without its ownership record. When it creates, the ownership record comes first, and when it
deletes, it goes last. If the first call of the two fails, the webhook does not make the second one and says so:

```text
level=WARN msg="skipped: its ownership record could not be written" action=create zone=example.org name=app type=A
level=WARN msg="skipped: the record it marks could not be deleted" action=delete zone=example.org name=edns-a.app type=TXT
```

The next run tries again. The same holds when a change set takes longer than
[`REQUEST_TIMEOUT`](/docs/sync-interval#the-first-run-with-many-names) or when the pod is stopped while the webhook writes.

An ownership record can be left alone in the zone that way. If the cluster asks for its name, the next run adds the record.
If a name had an A and an AAAA record and only one of them could be deleted, the ownership record of the other one
stays for good. It does no harm as long as you do not create that record by hand. external-dns would take yours for its
own, and delete it under `policy: sync`.

Records without an owner can still be in your zone:

- Version 0.1.0 wrote the ownership records last, so a failed call or a restart could leave a record without one. The
  update does not repair those.
- Somebody deleted the ownership record.
- `txtPrefix` or `txtOwnerId` was changed.

external-dns does not touch such a record and reports `All records are already up to date`. The record works until the
target changes, and then it keeps the old value. A comparison of the zone finds it, with
[kascli](https://allinkl.johanneskueber.com/kasapi/docs/install/) and `jq`:

```sh
kascli get dns --zone example.org -o json | jq -r --arg prefix 'edns-%{record_type}.' '
  [.[] | select(.type == "TXT") | .name] as $txt
  | .[] | select(.type | IN("A", "AAAA", "CNAME"))
  | (.type | ascii_downcase) as $type
  | ($prefix | split("%{record_type}") | join($type)) as $start
  | select(IN($start + .name | rtrimstr("."); $txt[]) | not)
  | "\(.type) \(.name) \(.data)"'
```

`prefix` is your `txtPrefix`. If you have none, write `'%{record_type}-'`. The command prints every A, AAAA and CNAME record
without an ownership record, those you entered by hand included.

To repair one, delete it in KAS, and external-dns creates both records in the next run. If the name must not disappear for
a moment, [write the ownership record by hand](/docs/existing-records#write-the-ownership-record).
