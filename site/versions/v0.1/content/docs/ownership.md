---
title: Ownership TXT records in an all-inkl.com zone
linkTitle: Ownership
weight: 60
description: What the a- and cname- TXT records of external-dns mean, how to handle the domain itself and wildcards with txtPrefix, and what happens when one is missing.
---

external-dns keeps no database. For each record it creates, it has external-dns-webhook-all-inkl write a second one, a
TXT record that names the owner. With `txtOwnerId: my-cluster`, a zone looks like this:

```console
$ kascli get dns --zone example.org
ID     NAME         TYPE    DATA                                                                                             AUX
1001   app          A       192.0.2.80                                                                                       0
1002   a-app        TXT     heritage=external-dns,external-dns/owner=my-cluster,external-dns/resource=ingress/default/app    0
1003   shop         CNAME   example.org.                                                                                     0
1004   cname-shop   TXT     heritage=external-dns,external-dns/owner=my-cluster,external-dns/resource=service/default/shop   0
```

The name of the TXT record is the type and the name of the record it belongs to. `resource` is the object in the
cluster, with its namespace. Anybody can query these records, so do not put a secret into a namespace or the name of an
Ingress.

external-dns changes and deletes a record only if the owner in its TXT record is its own `txtOwnerId`. If you delete
the TXT record, external-dns lets go of the name. Change `txtOwnerId`, and it lets go of all of them.

## Records for the domain itself

The name `a-` plus `example.org` is `a-example.org`. That is another domain, not a name in your zone, so the ownership
record of `example.org` itself cannot be written:

```text
Failed to apply changes: a-example.org is in none of the KAS zones [example.org]
```

The A record of `example.org` is created all the same. One run later external-dns finds it there without an owner and
reports `All records are already up to date`. From then on it does not touch the record any more.

A prefix that ends with a dot avoids that, because it puts the type into a label of its own:

```yaml {filename="values.yaml"}
txtPrefix: "edns-%{record_type}."
```

| Record | Ownership record by default | With the prefix |
|---|---|---|
| `example.org` | `a-example.org`, fails | `edns-a.example.org` |
| `app.example.org` | `a-app.example.org` | `edns-a.app.example.org` |

The same happens with a [filter on a subdomain](/docs/what-it-changes#the-domain-filter). With the filter
`lan.example.org` and a record for `lan.example.org`, the ownership record `a-lan.example.org` is written and then not
read, because it lies outside the filter. The prefix helps here too.

Set the prefix before external-dns writes its first record. If you add or change it later, external-dns does not find its
old ownership records, and all records it has made are without an owner. Put the old prefix back, and it finds them
again. To keep the new one, you have to write an [ownership record](/docs/existing-records#write-the-ownership-record) with
the new name for each record.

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

The webhook carries out a change set in one fixed order: it deletes, then updates, then creates. external-dns lists all
new records first and their ownership records after them. If the work stops in between, records without an owner are
left. This happens

- when the change set takes longer than [`REQUEST_TIMEOUT`](/docs/sync-interval#the-first-run-with-many-names),
- when the pod is stopped while the webhook writes,
- when KAS refuses the call for the TXT record.

external-dns does not repair that. In the next run the name is taken by a record that is not its own, and it reports
`All records are already up to date`. The record works until the target changes, and then it keeps the old value.

At the time of the failure, the webhook logs `KAS call failed` for each record it could not write. Later there is no
message, because the values are right. A comparison of the zone finds these records. With
[kascli](https://allinkl.johanneskueber.com/kasapi/docs/install/) and `jq`:

```sh
kascli get dns --zone example.org -o json | jq -r '
  [.[] | select(.type == "TXT") | .name] as $txt
  | .[] | select(.type | IN("A", "AAAA", "CNAME"))
  | select(IN("\(.type | ascii_downcase)-\(.name)"; $txt[]) | not)
  | "\(.type) \(.name) \(.data)"'
```

It prints every A, AAAA and CNAME record without an ownership record, those you entered by hand included. It works for
names without a `txtPrefix`.

To repair one, delete it in KAS, and external-dns creates both records in the next
run. If the name must not disappear for a moment,
[write the ownership record by hand](/docs/existing-records#write-the-ownership-record).
