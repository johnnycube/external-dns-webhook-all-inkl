---
title: Take over DNS records that already exist
linkTitle: Existing records
weight: 70
description: Use external-dns on an all-inkl.com zone that has records already. What happens to them, and how to hand one over with a TXT record without an outage.
---

You can point external-dns-webhook-all-inkl at a zone that is in use. external-dns does not change or delete records it did
not create. If an Ingress asks for `mail.example.org` and the zone has an A, AAAA or CNAME record of that name, the old
record stays, and the log says `All records are already up to date`.

For names that have only records of other types, MX and TXT above all, that depends on your settings. Without
`managedRecordTypes`, external-dns writes a CNAME beside them if the target is a host name. Read
[A CNAME beside MX and TXT records](/docs/what-it-changes#a-cname-beside-mx-and-txt-records) before you use it on a zone with
mail.

To let external-dns manage such a name, write the ownership record for it yourself. The record itself is not deleted or
created again on the way.

## Before you start

Keep a copy of the zone. With [kascli](https://allinkl.johanneskueber.com/kasapi/docs/install/):

```sh
kascli get dns --zone example.org -o yaml > example.org.yaml
```

Set `policy: upsert-only` and `DRY_RUN` to `"true"`, so that nothing is deleted and you see the effect first.

## Find the names that are taken

With `logLevel: debug`, external-dns names the records that are in its way:

```text
Skipping endpoint mail.example.org 0 IN A  192.0.2.25 [] because of missing owner label (required: "my-cluster")
Skipping endpoint mail.example.org 0 IN A  192.0.2.80 [] because owner id does not match (found: "", required: "my-cluster")
Skipping endpoint www.example.org 0 IN CNAME  example.org [] because owner id does not match for one or more items to create, found: "", required: "my-cluster"
```

The first two lines belong together: the zone has 192.0.2.25, the cluster asks for 192.0.2.80. The third one is a name
whose type differs. A record that already has the right type and value is not mentioned; the
[comparison with jq](/docs/ownership#when-an-ownership-record-is-missing) finds those too.

## Compare the types

Ownership belongs to a name and a type. Look up what is in the zone and what the cluster asks for.

If both have the same type, go on below. A different value is fine: external-dns will change it.

If the types differ, for example a CNAME in the zone and an A record from the cluster, there is nothing to hand over.
Delete the old record shortly before the next run and let external-dns create the new one. The name does not resolve in
between. Do not write an ownership record for the old CNAME: under `upsert-only` external-dns would then create the A
record
[beside it](/docs/what-it-changes#policies).

## Write the ownership record

With the `txtPrefix` of the [installation](/docs/getting-started#write-valuesyaml), the name is `edns-`, the type in lower
case, a dot, and the name of the record. For the A record `mail`:

```console
$ kascli create dnsrecord --zone example.org --name edns-a.mail \
> --type TXT --data 'heritage=external-dns,external-dns/owner=my-cluster'
dnsrecord/1003 created
```

`my-cluster` is your `txtOwnerId`. You can also enter the record in the KAS panel. Write the value without quotation
marks. If your external-dns runs without a [`txtPrefix`](/docs/ownership#records-for-the-domain-itself), the name is the
type, a hyphen and the name of the record: `a-mail`.

A name with an A and an AAAA record needs two, `edns-a.mail` and `edns-aaaa.mail`.

## Hand over the domain itself

The ownership record of the A record of `example.org` itself is named `edns-a`, without anything after it. This needs the
`txtPrefix`, because without one the record
[would lie outside the zone](/docs/ownership#records-for-the-domain-itself):

```console
$ kascli create dnsrecord --zone example.org --name edns-a \
> --type TXT --data 'heritage=external-dns,external-dns/owner=my-cluster'
dnsrecord/1004 created
```

An AAAA record needs `edns-aaaa`. The MX and TXT records of the domain stay without an owner and are not touched. The target
in the cluster has to be an address, [never a host name](/docs/what-it-changes#a-cname-beside-mx-and-txt-records).

If external-dns already runs without a prefix, setting one now takes
[all its other records](/docs/ownership#records-for-the-domain-itself) out of its hands.

## Check, then switch over

In the next dry run the webhook logs what it would do with the name. If the old value differs, that is an update of the
record you had:

```text
level=INFO msg="dry run: skipping KAS call" action=update zone=example.org name=mail type=A data=192.0.2.80 id=1006
```

If nothing is logged for the name, the value is right already. Set `DRY_RUN` to `"false"` when the list is what you want.

From now on the record follows the cluster. Under `policy: sync` that includes its deletion.

## Give a name back

Delete the ownership record, `edns-a.mail`. external-dns stops managing the name, and the record stays as it is. Remove the
Ingress or its host as well. If the record is deleted later while the Ingress is still there, external-dns creates it
again.
