---
title: Troubleshooting external-dns with all-inkl.com
linkTitle: Troubleshooting
weight: 120
description: Messages of external-dns and the all-inkl.com webhook, such as "failed to connect to webhook", "is in none of the KAS zones" and flood_protection, with causes.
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
the name `nonroot` in the image. Give it the number, under `provider.webhook` in the values:

```yaml {filename="values.yaml"}
provider:
  webhook:
    securityContext:
      runAsUser: 65532
      runAsGroup: 65532
```

The file `deploy/external-dns-values.yaml` of the repository at v0.1.0 lacks these lines.

## failed to connect to webhook: connection refused

```text
level=fatal msg="failed to connect to webhook: Get \"http://localhost:8888\": dial tcp [::1]:8888: connect: connection refused"
```

The webhook does not run. external-dns tries five times in a few seconds and then exits. Right after the start of the
pod, one restart of external-dns is harmless. If it goes on, look at the log and the events of the container `webhook`.

## KAS_LOGIN is required

```text
2026/12/13 01:09:08 ERROR webhook exited error="KAS_LOGIN is required\nKAS_PASSWORD or KAS_PASSWORD_FILE is required"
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

## is in none of the KAS zones

```text
level=error msg="Failed to apply changes: a-example.org is in none of the KAS zones [example.org]"
level=error msg="Failed to apply changes: app.example.org is in none of the KAS zones []"
```

With `a-` or `cname-` before the domain, external-dns wanted to write the ownership record of the domain itself. That
needs a [`txtPrefix`](/docs/ownership#records-for-the-domain-itself).

With empty brackets, the KAS login has no domain that matches the filter. Perhaps the domain belongs to another account or
subaccount. The list of domains is kept for an hour: if you have just added the domain in KAS, restart the pod.

## Client.Timeout exceeded while awaiting headers

```text
level=fatal msg="failed to do run once: Get \"http://localhost:8888/records\": context deadline exceeded (Client.Timeout exceeded while awaiting headers)"
```

external-dns waited 15 seconds, its default, and KAS needs longer. Raise
[both timeouts of external-dns](/docs/sync-interval#the-three-timeouts).

## KAS call failed: context deadline exceeded

```text
level=ERROR msg="KAS call failed" action=create zone=example.org name=a-app type=TXT … error="creating DNS record TXT a-app.example.org: context deadline exceeded"
```

The change set took longer than `REQUEST_TIMEOUT`. If the line is about a TXT record, its name now has no owner, and
external-dns will not repair that. [Raise the timeout](/docs/sync-interval#the-first-run-with-many-names), then
[repair the names](/docs/ownership#when-an-ownership-record-is-missing) that the log lists.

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

At least one call of the change set failed, the others were carried out. The log of the webhook names each one. `failed
to get records with code 500` is the same for reading; nothing is changed in such a run.

## No changes to DNS records will be made

external-dns logs this with `--dry-run`, and the records are written all the same, because the flag does not reach a
webhook. Use [`DRY_RUN`](/docs/what-it-changes#dry-run) of the webhook.

## A CNAME and an A record with the same name

The target of a name has changed its type under `policy: upsert-only`, which
[does not delete the old record](/docs/what-it-changes#policies). Delete it by hand together with its ownership record.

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
