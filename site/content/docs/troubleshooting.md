---
title: Troubleshooting external-dns with all-inkl.com
linkTitle: Troubleshooting
weight: 120
description: Messages of external-dns and the all-inkl.com webhook, such as "failed to connect to webhook", "outside the domain filter" and flood_protection, with causes.
---

When a run fails, external-dns only logs a status code. The reason is in the log of the other container,
external-dns-webhook-all-inkl. Read both:

```sh
kubectl -n external-dns logs deploy/external-dns -c external-dns
kubectl -n external-dns logs deploy/external-dns -c webhook
```

## container has runAsNonRoot and image has non-numeric user

```text
Error: container has runAsNonRoot and image has non-numeric user (nonroot), cannot verify user is non-root
```

The pod shows `CreateContainerConfigError`. The chart demands a user other than root, and Kubernetes cannot tell that from
the name `nonroot` in the image of version 0.1.0. Newer images name their user by its number. If you have to stay on 0.1.0,
give the number under `provider.webhook` in the values:

```yaml {filename="values.yaml"}
provider:
  webhook:
    securityContext:
      runAsUser: 65532
      runAsGroup: 65532
```

## failed to connect to webhook: connection refused

```text
level=fatal msg="failed to connect to webhook: Get \"http://localhost:8888\": dial tcp [::1]:8888: connect: connection refused"
```

The webhook does not run. external-dns tries five times in a few seconds and then exits. Right after the start of the
pod, one restart of external-dns is harmless. If it goes on, look at the log and the events of the container `webhook`.

## DOMAIN_FILTER is required

```text
2026/12/13 19:34:10 ERROR webhook exited error="DOMAIN_FILTER is required: the comma-separated domains to manage"
```

The webhook has no domains to manage, and external-dns reports `failed to connect to webhook`. Name them in
[`DOMAIN_FILTER`](/docs/what-it-changes#the-domain-filter), in the environment of the webhook. The `domainFilters` of
external-dns do not replace it. Version 0.1.0 started without it.

## KAS_LOGIN is required

```text
2026/12/13 19:34:10 ERROR webhook exited error="KAS_LOGIN is required\nDOMAIN_FILTER is required: the comma-separated domains to manage\nKAS_PASSWORD or KAS_PASSWORD_FILE is required"
```

The webhook lists everything that is wrong with its [variables](/docs/configuration) in one message, separated by `\n`.
`want a non-negative duration such as 30s or 1h` means that a unit is missing. The line has this form also with
`LOG_FORMAT=json`.

## authentication failed: kas_login_incorrect

```text
level=error msg="Failed to get Records: listing domains: kasapi: authentication failed: kas_login_incorrect"
```

The login or the password is wrong. The login is the one of the customer panel, `w` and digits. If you have changed the
password, [restart the pod](/docs/security#the-password-from-a-file): the webhook reads it only once. It tries again in
every interval, with the same wrong password.

`kas_auth_type_disabled` in the same place means that the account refuses `sha1`. Remove `KAS_AUTH_TYPE`.

## All records are already up to date, but the record is missing

external-dns logs this whenever it has nothing to do, also when it does not consider your object. Go through this list:

1. The annotation has the old prefix `external-dns.alpha.kubernetes.io/`. external-dns
   [ignores it](/docs/sources#the-annotation-prefix) since 0.22.
2. `DOMAIN_FILTER` and `domainFilters` are not the same, or one has a typo. A name has to
   [match both](/docs/what-it-changes#the-domain-filter). The webhook logs its filter in the first line.
3. The name is taken by a record that external-dns [does not own](/docs/existing-records). With all types in
   `managedRecordTypes`, an MX or TXT record is enough; see [the limits](/docs/what-it-changes#a-cname-beside-mx-and-txt-records).
4. The kind of object is not in [`sources`](/docs/sources), or the type of the record not in
   [`managedRecordTypes`](/docs/record-types#mx-srv-txt-and-ns-records).
5. The Service or Ingress has no address yet. `kubectl get ingress` shows it in the column `ADDRESS`.

`logLevel: debug` in the values shows what external-dns finds and what it skips.

## outside the domain filter

```text
level=error msg="Failed to apply changes: a-example.org: outside the domain filter"
```

The webhook refuses a change to a name that does not match [`DOMAIN_FILTER`](/docs/what-it-changes#the-domain-filter). With
`a-`, `aaaa-` or `cname-` before the domain, external-dns wanted to write the ownership record of the domain itself. That
needs a [`txtPrefix`](/docs/ownership#records-for-the-domain-itself). If external-dns already manages other records without
one, leave the domain itself out instead, and enter its record in the KAS panel.

## skipped: its ownership record could not be written

```text
level=WARN msg="skipped: its ownership record could not be written" action=create zone=example.org name=app type=A
```

The webhook does not write a record without its [ownership record](/docs/ownership#when-an-ownership-record-is-missing).
Another line names the cause, either a `KAS call failed` for the TXT record or `outside the domain filter`. The next run
tries both again. `the record it marks could not be deleted` is the same for a deletion.

## is in none of the KAS zones

```text
level=error msg="Failed to apply changes: app.example.org is in none of the KAS zones []\nedns-a.app.example.org is in none of the KAS zones []"
```

The KAS login has no domain that matches the filter. Perhaps the domain belongs to another account or subaccount. The list
of domains is kept for an hour: if you have just added the domain in KAS, restart the pod.

## Client.Timeout exceeded while awaiting headers

```text
level=fatal msg="failed to do run once: Get \"http://localhost:8888/records\": context deadline exceeded (Client.Timeout exceeded while awaiting headers)"
```

external-dns waited 15 seconds, its default, and KAS needs longer. Raise
[both timeouts of external-dns](/docs/sync-interval#the-three-timeouts).

## KAS call failed: context deadline exceeded

```text
level=ERROR msg="KAS call failed" action=create zone=example.org name=app type=A data=192.0.2.80 id="" error="creating DNS record A app.example.org: context deadline exceeded"
```

The change set took longer than `REQUEST_TIMEOUT`. The next run writes what is missing. If it happens in every run,
[raise the timeout](/docs/sync-interval#the-first-run-with-many-names).

## kasapi: flood_protection

```text
level=error msg="Failed to get Records: listing DNS records for \"example.org\": kasapi: flood_protection"
```

KAS refused the call four times in a row, because another program is using the same login. See
[other programs on the same account](/docs/sync-interval#other-programs-on-the-same-account).

## failed to apply changes with code 500

```text
level=error msg="Failed to do run once: soft error\nfailed to apply changes with code 500 (consecutive soft errors: 1)"
```

At least one call of the change set failed or one record was refused, the others were carried out. The log of the webhook
names each one, and the next run tries again. `failed to get records with code 500` is the same for reading; nothing is
changed in such a run.

## No changes to DNS records will be made

external-dns logs this with `--dry-run`, and the records are written all the same, because the flag does not reach a
webhook. Use [`DRY_RUN`](/docs/what-it-changes#dry-run) of the webhook.

## A CNAME and an A record with the same name

The target of a name has changed its type under `policy: upsert-only`, which
[does not delete the old record](/docs/what-it-changes#policies). Delete it by hand together with its ownership record.

## TXT value of 300 characters: the limit is 255, one DNS string

```text
level=error msg="Failed to apply changes: k._domainkey.example.org: TXT value of 300 characters: the limit is 255, one DNS string"
```

The webhook [writes no longer TXT value](/docs/record-types). Enter the record in the KAS panel and take it out of the
`DNSEndpoint`. The error comes back in every run until then. Delete the ownership record too if external-dns has written one,
`edns-txt.k._domainkey` in this example.

## Skipping endpoint due to invalid configuration

```text
level=warning msg="Skipping endpoint [:example.org] due to invalid configuration [MX:mailhost]"
level=warning msg="Skipping endpoint [:_xmpp._tcp.example.org] due to invalid configuration [SRV:10 5 5269 xmpp.example.org]"
```

external-dns drops the record before the webhook sees it. The target of an MX record needs its priority,
`10 mail.example.org`. An SRV target needs four parts and a dot at the end of the host, `10 5 5269 xmpp.example.org.`;
see [record types](/docs/record-types).

## The same update in every run

The webhook logs the same `action=update` line in each interval. KAS returns the record in another form than it was
written. This is one of the [points that no live account has confirmed](/docs/record-types). Set `DRY_RUN` to `"true"`
and [open an issue](https://github.com/johnnycube/external-dns-webhook-all-inkl/issues) with the line and the record as
kascli shows it.
