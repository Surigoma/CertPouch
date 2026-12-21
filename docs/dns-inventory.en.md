# Source control with the DNS inventory

[日本語](dns-inventory.md)

This guide uses the DNS inventory to control which sources can fetch certificates.

With the default inventory access rule, an authenticated client can list, inspect, and download a certificate when its source IP matches the inventory IP of the certificate's logical name.

## Inventory sources

| Source | Setting |
| --- | --- |
| A JSON cache of a Google Sheets fetch (including the `cache.json` saved by an existing zone generator) | `inventory.cache_file` |
| A cache that `dns fetch` or the automated pipeline updates from Google Sheets | `inventory.cache_file`. See [fetch settings and steps](sheets-fetch.en.md) |
| CSV exports | `inventory.csv_files: ["/var/lib/certpouch/export.csv"]`. With several files, the IPv4 prefix resets for each sheet and the same column rules apply |

The server loads an inventory snapshot at startup.

## Server configuration

Add the following to `server.yaml`.

- In inventory mode, do not write per-client `allowed_ips`.
- The example uses the token mode. For mTLS, the IP-only mode, and choosing `inventory_access`, see [distribution clients and authentication](distribution-clients.en.md).
- Either fix the distributed names with `certificates.targets`, or omit it to target every inventory name.
- `configure server` can also generate an inventory-mode configuration. See [manual distribution](manual-distribution.en.md).

```yaml
inventory:
  cache_file: "/var/lib/certpouch/inventory.json"
  fallback_prefix: "192.0.2"
dns:
  zone: "example.internal"
distribution:
  clients:
    - id: "web-server-01"
      enabled: true
      token_hash_file: "/etc/certpouch/tokens/web-server-01.sha256"
      # Optional. Also allow the listed inventory hosts besides the usual source.
      certificate_access_overrides:
        web.example.internal: ["backup.pvt.example.internal"]
```

- Access to a certificate without a matching inventory record is denied by default.
- An invalid inventory file makes startup fail.
- When `certificates.targets` fixes the distributed names, register the exception's certificate name in `targets` and the exception host in the inventory. If either is missing at startup, it is a configuration error.
- When the inventory decides what is issued, only exceptions whose certificate name and host both exist in the inventory take effect. An exception for a name removed from the inventory is dropped at the next reread; other valid exceptions remain.

### Retrieval exceptions without a client ID

In inventory mode with `distribution.auth: ip`, configure exceptions directly under `distribution`.

```yaml
distribution:
  auth: ip
  certificate_access_overrides:
    web.example.internal: ["backup.pvt.example.internal"]
```

Set `client.auth: ip` in the receiving host's `client.yaml`. Both `client.id` and `token_file` can be omitted. In addition to the normal inventory IP match, the inventory IP of the listed host can fetch the specified certificate. Requests with a registered ID use that client's settings in `clients`. Inventory mode and default IP authentication are required.

## Inventory example

An example with `zone: example.internal`. The first row is the header, and the range fetched from Google Sheets is `A2:G4`. Empty cells in the table are empty cells in the sheet too.

| A Exclude mark | B IPv4 prefix | C IPv4 last octet | D Device name | E Free | F Free | G Aliases |
| --- | --- | --- | --- | --- | --- | --- |
|  | 192.0.2 | 10 | web01 |  |  | web, portal |
|  |  | 11 | backup |  |  |  |
| x |  | 12 | retired |  |  | old |

This inventory produces:

| Row | Generated names | IP |
| --- | --- | --- |
| `web01` | `web01.pvt.example.internal`, `web.example.internal`, `portal.example.internal` | `192.0.2.10` |
| `backup` | `backup.pvt.example.internal` (inherits the prefix of the previous row) | `192.0.2.11` |
| `retired` | None (the exclude mark keeps it out of the inventory) | — |

For a certificate named `web.example.internal`, retrieval normally works from `192.0.2.10`. With the exception in the configuration above, the IP of `backup` can fetch it too.

### Column rules

- The device name (column D) becomes `<device>.pvt.<zone>`, and each alias (column G) becomes `<alias>.<zone>`. Separate multiple aliases with commas.
- Rows before any prefix is set use `fallback_prefix` from the configuration.
- Prefix inheritance resets for each fetched range or CSV file.
- Rows with an empty last octet or device name generate no address.
- Columns E and F are ignored.
- Enter host names in ASCII.

### CSV

Quote cells whose aliases contain commas.

```csv
Exclude mark,IPv4 prefix,IPv4 last octet,Device name,Free,Free,Aliases
,192.0.2,10,web01,,,"web, portal"
,,11,backup,,,
x,,12,retired,,,old
```

## Inventory rereads

The distribution server rereads the inventory every `distribution.refresh_interval` (default 5 seconds) and replaces the IP-based retrieval permissions.

- If loading the inventory or resolving the exceptions fails, inventory-mode authentication pauses and resumes once a valid inventory is read.
- This runs independently of publication store updates, so permissions for an old IP can be revoked even if a new certificate is invalid.
- Changes to tokens, the configuration file, or exception host names require a server restart.

## Rejecting a stale inventory

To keep a cache whose fetching has stopped from being used for authorization, manage the cache with `dns fetch` or `pipeline` and set `inventory.max_age`. For example, with a 15-minute fetch interval, `max_age: "45m"` leaves room for delays.

- The inventory is used for authorization only if the SHA-256 of the cache matches the last success record and the record is younger than `max_age`.
- Once the limit is reached, new requests are rejected without waiting for the next inventory load.
- After a successful fetch, authorization resumes at the next scheduled load.
- CSV files and caches from the old Python tool can be used as before without `max_age`.
