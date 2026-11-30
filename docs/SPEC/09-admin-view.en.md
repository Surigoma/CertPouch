# Admin domain list

[日本語](09-admin-view.md)

This chapter specifies a page for browsing, in a web browser, the names in the inventory, their DNS activation state, and the publication state of their certificates. It is a contract of the current implementation and is read-only. The keys are also listed in the [configuration specification](02-configuration.en.md#admin).

## Requirements

- Served by `certpouch server` on an HTTPS listener separate from the distribution API, only when `server.yaml` has an `admin` section.
- The distribution API's listener, authentication, and exposure do not change. The admin paths do not exist on the distribution API's listener.
- Read-only: only GET is accepted. Nothing is written to the inventory, DNS, or the publication store. Private keys, tokens, and the CA passphrase are never read.
- HTTPS only. Plain HTTP requests are rejected with 400.
- The admin and distribution listeners run in the same process. If either stops or exits with an error, the other stops too and the process exits.

## Configuration

| Key | Validation and role |
| --- | --- |
| `auth` | Required. One of `none`, `token`, or `ip`. It cannot be omitted once any `admin` key is written |
| `listen` | Optional. Default `127.0.0.1:8444`. Rejected if it uses the same port as `distribution.listen` with the same host, or if either is a wildcard |
| `token_hash_file` | Required only with `auth: token`. Absolute path of a file with the SHA-256 (lowercase hex) of the viewer token. Requires permissions equivalent to 0600 |
| `allowed_ips` | Required only with `auth: ip`. A list of source IPs or CIDRs |
| `expires_within` | Optional. Remaining validity at which a certificate is shown as "expiring". Default `720h`. Negative values are rejected |
| `tls.certificate_file`, `tls.private_key_file` | Optional. Only when both are set, the admin listener uses its own server certificate. Otherwise it uses the same certificate as `distribution.tls` |

Credentials that do not belong to the chosen `auth` (such as `token_hash_file` or `allowed_ips` with `none`) are rejected. `server --check-config` also checks the admin listener's TLS key pair.

```yaml
admin:
  auth: "token"
  listen: "127.0.0.1:8444"
  token_hash_file: "/etc/certpouch/tokens/admin.sha256"
```

## Authentication

| Mode | Check |
| --- | --- |
| `none` | No authentication. A warning is logged at startup. Assumes the listener is limited to loopback or an admin network |
| `token` | The SHA-256 of the Basic authentication password in `Authorization` (the user name is ignored) or of a `Bearer` token is compared in constant time. On failure, returns 401 with `WWW-Authenticate: Basic` |
| `ip` | The direct source address (IPv4-mapped IPv6 normalized) is checked against `allowed_ips`. Forwarding headers such as `X-Forwarded-For` are not used. On failure, returns 403 |

Rejections are logged, but credentials and source values are not included in the logs.

## Endpoints

| GET path | Contents |
| --- | --- |
| `/` | Redirects to `/ui/` with 302 |
| `/ui/` | The list page (HTML). Rendered on the server; shows every row even without JavaScript |
| `/ui/app.css`, `/ui/app.js` | Embedded static assets. JavaScript only handles filtering |
| `/ui/api/domains` | The same content as the list page, as JSON |

Other paths return 404, and methods other than GET return 405 (`Allow: GET`). Every response carries `Cache-Control: no-store`, a `Content-Security-Policy` that forbids loading anything but itself, `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`, and `X-Frame-Options: DENY`. No external CDNs or fonts are loaded.

## Displayed content

Each row of the list is one name. The page reuses the same result for 5 seconds and reloads on requests after that. If some reads fail, the rows that could be read are still shown, together with the state of the failed source.

| Column | Contents |
| --- | --- |
| Name | The inventory name (fully qualified). Names in `certificates.targets` that are not in the inventory are included |
| Kind | `host` (the inventory's server name column), `alias` (the alias column), or `target` (a separately configured certificate name not in the inventory) |
| IP | The A and AAAA values from the inventory |
| DNS | `applied`, `pending`, `unknown`, or `not_applicable` (see below) |
| Certificate | The state of the current generation in the publication store. Not shown for names that are not certificate targets |
| Expiry | `NotAfter` of the current generation's leaf certificate |

**DNS state:** The managed generation that `current` in `dns.nsd.zone_dir` points to is read, and the set of A and AAAA records for the name is compared with the inventory.

| State | Condition |
| --- | --- |
| `applied` | The addresses in the managed generation match the inventory |
| `pending` | They do not match, or the name is not in the managed generation. The addresses in the managed generation are shown too |
| `unknown` | `zone_dir` is not set, or the managed generation cannot be read |
| `not_applicable` | A separately configured certificate name not in the inventory |

The check reads the managed generation from disk. `dns apply` switches `current` before reloading NSD and confirming the served SOA serial. During activation or recovery, the view can show a generation that NSD has yet to confirm. Use the authoritative NSD listener to check live DNS.

**Certificate state:** Uses the same states as `cert status` (`valid`, `expiring`, `expired`, `not_yet_valid`, `invalid`, `missing`, `unreadable`) and reads only the published leaves. When issuing from the inventory (`certificates.targets` absent), every inventory name is a target; otherwise the names in `certificates.targets` are.

**Inventory state:** `ok`, `stale`, `unavailable`, or `not_configured`. If a fetch record exists for `cache_file`, the last fetch time is shown. A cache older than `max_age` is marked `stale` and its contents are still shown. The distribution side's expiry handling (stopping authorization) is unchanged.

## Tests

| Area | Tests |
| --- | --- |
| Configuration | Defaults, each authentication mode, omitted or invalid `auth`, invalid credential combinations, listener conflicts, TLS with only one file, relative paths, missing keys |
| Authentication and authorization | No token, wrong token, Basic, Bearer, allowed and denied IPs, IPv4-mapped addresses, ignored forwarding headers |
| Request restrictions | Plain HTTP, methods other than GET, undefined paths, distribution API paths, security headers |
| Display | Distinguishing aliases and separately configured names, unissued certificates, continuing when the inventory or managed generation cannot be read, short-lived caching |
| DNS state | Match and mismatch against a managed generation in a temporary directory (Linux only) |

## Current limitations

- Names removed from the inventory that remain only in the publication store are not shown.
- Per-client retrieval permissions are not shown.
- The admin listener's TLS certificate is reread on restart, as with the distribution server.
