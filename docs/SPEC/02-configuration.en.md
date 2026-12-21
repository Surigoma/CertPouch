# Configuration specification

[日本語](02-configuration.md)

The workflow settings are split by role. The file names below are conventions.

| File | Location | Role |
| --- | --- | --- |
| `server.yaml` | Host performing server-side tasks | Settings for the enabled inventory, DNS, issuance, publication, distribution, or admin functions |
| `client.yaml` | Each host that pulls certificates | Where to fetch from, what to fetch, destinations, post-deployment actions |
| `revocations.yaml` | Distribution server, when enabled | Runtime deny list referenced by `distribution.revocation_file` |

Configuration references credential, certificate, and private key files by path. Which files are required depends on the task and authentication mode.

## Requirements

- Use YAML and validate it strictly.
- Distribution is HTTPS only, and TLS is verified with an appropriate CA bundle.
- Configuration that contains credentials and private keys defaults to 0600.
- Examples use only documentation domains and IP addresses.
- The server needs client IDs, credentials, a way to disable clients, and per-certificate-name source authorization. The only exception is `distribution.auth: ip` in inventory mode, which authorizes unregistered hosts by inventory IP match (see [distribution authentication](#distribution-authentication)).
- With a DNS inventory, the default authorization checks the address that corresponds to the certificate's logical name. The available restrictions are defined under `inventory_access`.
- In token mode the server stores the SHA-256 token hash and compares it in constant time. The receiving host reads the original token from its token file.

## server.yaml (v2 format)

`server.yaml` can contain the sections below. The sections a command needs depend on the task it performs. `server`, `pipeline`, `dns fetch`, `dns sync`, the `cert` subcommands, and `configure client-command` can read the same file. `cert publish` and `cert renew` validate `distribution` as part of loading the server configuration, including when the server is stopped. This also applies to `cert renew --dry-run`. `dns diff` and `dns apply` take explicit paths. For an example of every key, see the [server configuration example](../../configs/server.example.yaml).

| Section | Role |
| --- | --- |
| `inventory` | Where the inventory comes from: the cache of a Sheets fetch or CSV, the default IPv4 prefix, the fetch interval and expiry, and the Sheets fetch settings |
| `dns` | Forward zone name, SOA, NS, TTL, static records, and the paths of the managed NSD |
| `certificates` | Existing CA, trust CA, publication store, validity and renewal timing, names to issue and distribute |
| `distribution` | Listener, TLS, periodic rereads, revocation list, clients, and retrieval restrictions of the HTTPS distribution API |
| `admin` | Optional. Listener, authentication, and TLS of the read-only admin view (domain list) |

The following forms are not accepted. When detected, startup is refused with a message that names the v2 key to use:

- CertPouch v1 top-level keys: `server`, `storage`, `dns_inventory`, `google_sheets`, `zones`, `renewal`, `pipeline`, `clients`
- A top-level `certificates` in list form

### inventory

| Key | Validation and role |
| --- | --- |
| `cache_file` | Absolute path of the JSON cache that stores the Sheets fetch result. Mutually exclusive with `csv_files` |
| `csv_files` | Absolute paths of per-sheet CSV exports read instead of the cache. Not combined with Sheets fetching |
| `fallback_prefix` | The IPv4 prefix used in each range until column B sets one |
| `poll_interval` | Optional. Fetch interval of `pipeline --watch`. At least 1 second, default 3 minutes |
| `max_age` | Optional. How long the inventory may be used after the last successful cache refresh by `dns fetch` or the automated pipeline. Requires `cache_file` |
| `sheets.spreadsheet_id`, `sheets.ranges`, `sheets.credentials_file` | What to fetch from Sheets, and the absolute path of the read-only service account JSON |

If both `cache_file` and `csv_files` are omitted, no inventory is used. Distribution then relies on static assignments with `allowed_ips`, and DNS generation and issuance from the inventory are unavailable.

### dns

| Key | Validation and role |
| --- | --- |
| `zone` | Forward zone name. Makes relative inventory names fully qualified |
| `zones` | SOA (`primary`, `mailbox`, `refresh`, `retry`, `expire`, `negative_ttl`), `nameservers`, `ttl`, `reverse_zones`, `static_records` |
| `zones.serial`, `zones.previous_serials` | Optional. Written only for individual `dns sync` runs before managed generations exist (see below) |
| `nsd.config_file`, `nsd.include_file` | The NSD configuration and the CertPouch-specific include |
| `nsd.stage_dir`, `nsd.zone_dir` | Existing absolute directories for candidates and managed generations |
| `nsd.dns_address` | Loopback address used to check the SOA. Default `127.0.0.1:53` |

The serial is normally not written in the configuration.

- The first candidate takes `dns sync --serial N`.
- After that, it continues from the managed generation.
- `dns sync --dry-run` without a serial source shows serial 1.

### certificates

| Key | Validation and role |
| --- | --- |
| `store_dir` | Absolute path of the publication store. References outside the managed area are not allowed |
| `trust_ca_file` | The trust anchors that verify chains at issuance and publication. There is no implicit reliance on the OS defaults |
| `issuer.certificate_file` | The CA certificate expected as the direct issuer. The DN string alone is never enough |
| `issuer.private_key_file`, `issuer.chain_file`, `issuer.passphrase_file` | Needed only for issuance. Keep them only on the signing host. The passphrase is passed through a file |
| `validity`, `renew_before` | Validity of issued certificates and when renewal starts. `renew_before` must be shorter than `validity` |
| `targets` | Optional. A list that fixes the names to issue and distribute |

Whether `targets` is present decides what is issued and distributed:

| Setup | Targets | Requirements and constraints |
| --- | --- | --- |
| `targets` omitted, `issuer.certificate_file` set | Every inventory name and alias, each with its own certificate | Requires an inventory (`inventory.cache_file` or `csv_files`). `dns fetch` is unavailable; `pipeline --once` or `--watch` updates the cache after confirming NSD activation |
| `targets` set, with `issuer.private_key_file` | The listed names, all issued and renewed with `cert renew` | Per-entry `validity` and `renew_before` override the shared values |
| `targets` set, without a private key | The listed names, registered from the existing CA with `cert publish` | Per-entry `validity` and `renew_before` are not allowed |

Each entry of `targets` has `name` and optionally `expected_dns_sans`, `expected_ip_sans`, and `issuer_certificate` (defaults to `issuer.certificate_file`). Duplicate names are not allowed.

How the expected SANs are decided:

- If both `expected_dns_sans` and `expected_ip_sans` are omitted, `name` (a valid DNS host name containing a dot) is the only expected DNS SAN.
- If you need aliases or IP SANs, list the full expected SAN set.
- Per-entry values and defaults are not merged.

### distribution

| Key | Validation and role |
| --- | --- |
| `auth` | Default authentication mode for all clients. Defaults to `token` |
| `listen` | A valid host:port. Serving HTTP alongside or falling back to HTTP is not allowed |
| `tls.certificate_file`, `tls.private_key_file` | The distribution API's HTTPS certificate and key. They must be readable PEM and match. Kept separate from the distributed keys |
| `tls.client_ca` | Optional. When set, mTLS is required and every enabled client needs `client_certificate_sha256`. See [mTLS](../mtls.en.md) |
| `refresh_interval` | Interval for rereading the publication store and the inventory. At least 1 second, default 5 seconds |
| `revocation_file`, `revocation_refresh` | Optional. YAML listing revoked client IDs and mTLS certificate fingerprints, and its reread interval (at least 1 second, default 5 seconds) |
| `ca_endpoint` | Optional, default false. When true, the public certificates in `certificates.trust_ca_file` are returned from `/api/v1/ca`. See [CA retrieval](03-distribution-api.en.md#ca-retrieval-and-initial-setup) |
| `certificate_access_overrides` | Optional. Only in inventory mode with `auth: ip`. Maps certificate names to arrays of additional inventory host names allowed to fetch them without a registered client ID |
| `clients[].id` | Must be non-empty and unique |
| `clients[].auth` | Per-client override. Defaults to `distribution.auth` |
| `clients[].enabled` | Default false. Requests from disabled clients are rejected |
| `clients[].token_hash_file` | Required with `token`; not allowed with other modes. Contains the SHA-256 as 64 lowercase hex characters on one line |
| `clients[].allowed_ips` | Only without an inventory. Accepts single IPs and CIDRs; invalid syntax makes startup fail |
| `clients[].allowed_certificates` | An explicit list. Wildcards are not allowed |
| `clients[].inventory_access` | What can be fetched when an inventory is used (see below) |
| `clients[].certificate_access_overrides` | Optional. Maps certificate names to arrays of inventory host names additionally allowed to fetch them |

Values of `inventory_access`:

| Value | What can be fetched |
| --- | --- |
| `ip` (default) | Names whose inventory IP matches the source IP |
| `names` | Names listed in `allowed_certificates` |
| `ip_and_names` | Names that meet both conditions |
| `all` | No additional restriction |

`names` and `ip_and_names` require `allowed_certificates`.

Authorization with an inventory:

- The inventory record with the same name as the certificate's logical name is the basic source.
- Exception hosts can be added per certificate and client. Configure exceptions for unregistered hosts directly under `distribution`.
- `auth: ip` requires `inventory_access: ip` or `ip_and_names`.
- When `certificates.targets` fixes the issued and distributed names, the exception's certificate name must exist in `targets` and the exception host in the inventory.
- When the inventory decides what is issued, only exceptions whose certificate name and host both exist in the inventory take effect. Exceptions for certificate names or hosts removed from the inventory are dropped at the next reread, and other valid exceptions remain.

See [examples and operation](../dns-inventory.en.md).

A static assignment without an inventory:

```yaml
certificates:
  store_dir: "/var/lib/certpouch/certificates"
  trust_ca_file: "/etc/certpouch/ca/roots.pem"
  issuer:
    certificate_file: "/etc/certpouch/ca/issuer.pem"
  targets:
    - name: "web.example.internal"
distribution:
  listen: "192.0.2.53:8443"
  tls:
    certificate_file: "/etc/certpouch/tls/server.pem"
    private_key_file: "/etc/certpouch/tls/server.key"
  clients:
    - id: "web-server-01"
      enabled: true
      allowed_ips: ["192.0.2.10/32"]
      allowed_certificates: ["web.example.internal"]
      token_hash_file: "/etc/certpouch/tokens/web-server-01.sha256"
```

### admin

Optional. Serves an admin view for browsing the domain list on an HTTPS listener separate from the distribution API. Writing any of its keys enables it, and `auth` (`none`, `token`, or `ip`) must then be explicit. `listen` defaults to `127.0.0.1:8444`. The keys, authentication, and content are defined in the [admin domain list](09-admin-view.en.md).

## Distribution authentication

| `auth` | Server requirements | Client requirements |
| --- | --- | --- |
| `token` (default) | `token_hash_file` is required. With a TLS client CA, fingerprints are checked as well | `token_file` is required. If the server requires mTLS, a client certificate and key are needed too |
| `mtls` | A TLS client CA and client certificate fingerprints are required | A client certificate and key are required |
| `ip` | Inventory IP matching, or in a static setup both a single IP (including `/32` and `/128`) and explicit certificate names, are required. Cannot be combined with a TLS client CA | Sends the client ID if `client.id` is set. It can be omitted for a server with `distribution.auth: ip` in inventory mode. The server certificate is verified by CA and host name as usual |

For static IP authentication, configure exactly one source address per client. The current implementation requires at least one address and verifies that each entry is an exact IP. It accepts more than one entry.

The IP mode cannot tell apart hosts that share a source IP. Use it on closed networks where addresses are trusted. Examples and the switching procedure are in [distribution clients and authentication](../distribution-clients.en.md).

**Retrieval by unregistered hosts**

- In inventory mode (`inventory.cache_file` or `inventory.csv_files`) with `distribution.auth: ip`, hosts not registered in `clients` can fetch the certificate names whose inventory IP matches the source IP. IPs of additional inventory hosts listed in `distribution.certificate_access_overrides` are also allowed for the corresponding certificate names.
- Requests without a client ID and requests with an unregistered ID are handled this way. Registered IDs are judged by their client's settings, and IDs with `enabled: false` are rejected.
- Requests that carry an `Authorization` header are rejected.
- With `distribution.auth` set to `token` or `mtls`, or without an inventory, unregistered hosts cannot fetch anything. A per-client `auth: ip` applies only to that client.

- The server reads the SHA-256 hash from `token_hash_file`.
- The client reads the plain-text token from `token_file`.
- A token is at least 32 bytes from a cryptographic random source, encoded as base64url without padding. The SHA-256 of that string is stored.
- This is not a way to protect human-chosen passwords with a fast hash.
- Only a single trailing newline is removed. Embedded newlines and whitespace are rejected.

For the generation steps, see [step 3 of manual distribution](../manual-distribution.en.md#3-create-client-credentials-manually).

## Client configuration

```yaml
server:
  url: "https://cert-server.example.internal:8443"
  ca_file: "/etc/ssl/certpouch/server-ca.crt"
client:
  id: "web-server-01"
  auth: token
  token_file: "/etc/certpouch/client.token"
  state_dir: "/var/lib/certpouch/client"
validation:
  trust_ca_file: "/etc/ssl/certpouch/issuers.pem"
  issuer_certificate: "/etc/ssl/certpouch/intermediate.crt"
certificates:
  - name: "web.example.internal"
    destination: "/etc/certpouch/certificates/web.example.internal"
    expected_dns_sans: ["web.example.internal"]
    expected_ip_sans: []
    owner: "root"
    group: "root"
    certificate_mode: "0644"
    private_key_mode: "0600"
    service:
      unit: "nginx.service"
      action: "reload"
```

**Server and verification**

- `server.url` must be an HTTPS origin only. Userinfo, query, fragment, and extra paths are not allowed.
- The CA for transport TLS (`server.ca_file`) and the CA for verifying distributed certificates (`validation`) are separate trust settings.
- If the direct issuer is shared, write it once in `validation.issuer_certificate`. A per-certificate `issuer_certificate` takes precedence.
- To avoid pinning the issuer, set `validation.issuer_from_chain: true` explicitly instead of `validation.issuer_certificate`. The first certificate of the distributed `chain.pem` is then the direct issuer. If the chain is empty, only leaves signed directly by a trust CA are accepted. In both cases verification up to the trust CA is never skipped. Setting both, or neither, is rejected. A per-certificate `issuer_certificate` still takes precedence.
- The expected SANs are kept in the local configuration and are never replaced based only on server responses.
- For mTLS, set both `client.tls_certificate` and `client.tls_private_key`.

**Destinations and permissions**

- `destination` and `state_dir` are absolute paths. Destinations of different certificates must not be the same or nested.
- Modes are given as strings. Other permissions, group write, and execute bits on private keys are not allowed.
- If the service user cannot read a 0600 key, set a dedicated group and a mode such as 0640 explicitly. Also check access to the parent directories.

**Post-deployment actions**

- Post-deployment actions are optional. Each certificate can have either `service` or `command`. With neither, only placement happens. Both at once are not allowed.
- `service.action` is limited to `reload` or `restart`.
- `service.unit` rejects a leading hyphen that could be read as an option, whitespace, control characters, and path separators. It is never shell-expanded.
- `command.args` is a non-empty array of strings starting with the executable. Pull runs it with the locally configured arguments as they are.
- `command.timeout` is a positive duration, default 30 seconds.
- With `address` and `server_name` in `service.verify_tls` or `command.verify_tls`, the leaf certificate served at that address is compared after deployment. The TLS comparison `timeout` defaults to 15 seconds and accepts 1 second to 2 minutes.

## Common validation and updates

**YAML validation**

- Unknown keys, duplicate keys, type mismatches, empty required values, duplicate names, and invalid paths are errors.
- YAML errors show the line and column and the names of unknown or duplicate keys, never configuration values.
- Validation errors name the offending item by its v2 key (for example `distribution.tls.private_key_file`).
- Logical names and IDs are 1 to 128 characters of ASCII letters, digits, `.`, `_`, and `-`, starting with a letter or digit. `.` and `..` are not allowed.

**File permissions**

- On Linux, group or other write permission on configuration and input files is rejected.
- For secret files such as tokens and private keys, any group or other permission is rejected.
- Set owners and permissions so that the running user can read the files.
- Credentials are never embedded in error messages.

**Applying changes**

- Changes to YAML and credentials take effect on restart. When disabling or rotating, validate the configuration, restart, and confirm that the old credentials are rejected.
- Periodic inventory loading recomputes the authorization rules from the startup configuration.
- When the inventory decides what is issued, the publication policy is recomputed from the same inventory and exceptions for names removed from it are dropped.
- If loading the inventory or recomputing the authorization rules fails, inventory-mode authentication stops until it succeeds.
