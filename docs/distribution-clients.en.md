# Distribution clients and authentication

[日本語](distribution-clients.md)

This guide registers the clients allowed to fetch certificates in `distribution.clients` of `server.yaml` and selects an authentication mode with `distribution.auth`. In every mode the distribution API is served over HTTPS only, and clients verify the distribution server's certificate with `server.ca_file`.

## Choose an authentication mode

| `auth` | What the client presents | What the server holds | Suited for |
| --- | --- | --- | --- |
| `token` (default) | Client ID and bearer token | SHA-256 of the token (`token_hash_file`) | Most setups |
| `mtls` | Client ID and client certificate | Client CA (`tls.client_ca`) and certificate fingerprints | Setups that should not distribute token files. See [mTLS](mtls.en.md) |
| `ip` | Nothing (the client ID is optional) | Nothing; the source IP decides | Closed networks where you want to skip credential management. In inventory mode, even registration in `clients` can be skipped |

- `distribution.auth` is the default for all clients. `distribution.clients[].auth` overrides it per client.
- `ip` cannot be combined with `tls.client_ca`. `mtls` requires `tls.client_ca`. `token` and `ip`, or `token` and `mtls`, can be mixed on the same server.
- With `token` and `tls.client_ca`, both the token and the client certificate are checked.

> [!WARNING]
> The `ip` mode cannot tell apart hosts that can spoof their source IP or that share an IP (behind NAT, other users on the same host, and so on). Use it only on networks where routes and addresses are trusted. A proxy in front of the distribution server makes every client appear as the proxy's IP.

## Client keys

Keys for each entry in `distribution.clients`:

| Key | Required / condition | Meaning |
| --- | --- | --- |
| `id` | Required | Client ID. Must be non-empty and unique. The client sets the same value in `client.id`. With `distribution.auth: ip` in inventory mode, registration itself can be omitted (see [IP only](#ip-only-inventory-mode)) |
| `enabled` | Required (false when omitted) | Requests from a client with false are rejected. Use it to stop a client while keeping it registered |
| `auth` | Optional | `token`, `mtls`, or `ip`. Defaults to `distribution.auth` |
| `token_hash_file` | Required with `token`; not allowed with other modes | Absolute path of a file with the token's SHA-256 (64 lowercase hex characters) on one line. See [creating tokens](manual-distribution.en.md#3-create-client-credentials-manually) |
| `client_certificate_sha256` | Required when `tls.client_ca` is set | Array of client certificate SHA-256 values. List old and new during rotation |
| `inventory_access` | Inventory mode only | What the client can fetch (see below). Defaults to `ip` |
| `allowed_certificates` | In inventory mode, only with `names` or `ip_and_names`. Without an inventory, it defines what can be fetched (required in `ip` mode) | Array of certificate names allowed. Wildcards are not allowed |
| `certificate_access_overrides` | Optional; inventory mode with `ip` or `ip_and_names` only | Per certificate name, inventory host names that are additionally allowed to fetch it. See [exceptions](dns-inventory.en.md#server-configuration) |
| `allowed_ips` | Without an inventory (not allowed in inventory mode) | Allowed source IPs or CIDRs. Other sources are rejected. Single IPs only in `ip` mode |

`inventory_access` in inventory mode:

| Value | Certificates the client can fetch | Usable with `auth: ip` |
| --- | --- | --- |
| `ip` | Names whose inventory IP matches the source IP | Yes |
| `ip_and_names` | Names that meet `ip` and are listed in `allowed_certificates` | Yes |
| `names` | Names listed in `allowed_certificates`, from any source | No |
| `all` | Every inventory name | No |

## Examples

### Token (default)

```yaml
distribution:
  clients:
    - id: "web-server-01"
      enabled: true
      token_hash_file: "/etc/certpouch/tokens/web-server-01.sha256"
      inventory_access: "ip_and_names"
      allowed_certificates: ["web01.pvt.example.internal"]
```

Client side:

```yaml
client:
  id: "web-server-01"
  token_file: "/etc/certpouch/client.token"
```

### IP only (inventory mode)

When the whole server uses the IP mode, every host in the inventory can fetch the names that match its own IP, even without an entry in `clients`. By default, only names whose inventory IP matches the source IP are eligible.

```yaml
distribution:
  auth: ip
  clients: []
```

On the client, set `auth: ip` and omit `token_file`. `client.id` can be omitted too.

```yaml
client:
  auth: ip
```

- From `web01` in the inventory (`192.0.2.10`), the host can fetch `web01.pvt.example.internal` and the aliases in the same row (for example `web.example.internal`). Other IPs cannot.
- When you add a host to the inventory, it can fetch from the next inventory reread, without restarting the distribution server. Removing it from the inventory stops retrieval.
- Requests without an ID and requests with an ID not listed in `clients` follow this rule. Requests that carry a token are rejected.
- Use `distribution.certificate_access_overrides` to allow retrieval from additional hosts without a client ID. See the [configuration example](dns-inventory.en.md#server-configuration).
- Register clients in `clients` to configure individual restrictions such as name allowlists. Registered IDs are judged by their own settings.

```yaml
distribution:
  auth: ip
  clients:
    - id: "web-server-01"
      enabled: true
      inventory_access: "ip_and_names"
      allowed_certificates: ["web01.pvt.example.internal"]
```

> [!WARNING]
> With `distribution.auth: ip` in inventory mode, every host in the inventory can fetch the certificates and private keys that match its own IP. Anyone who can edit the inventory can therefore deliver certificates to an IP address. To control retrieval per host, keep `token` as the default and register only the IP-mode clients with `clients[].auth: ip`.

> [!NOTE]
> Setting a registered ID to `enabled: false` rejects requests that carry that ID. A request without an ID can still fetch by inventory IP match, though. To stop a specific host in the IP mode, remove it from the inventory.

### IP only (without an inventory)

Without an inventory, configure exactly one source IP per client (an address or its `/32` or `/128` host prefix), along with the allowed certificate names. The current implementation accepts multiple exact IP entries and rejects prefixes covering multiple addresses.

```yaml
distribution:
  clients:
    - id: "web-server-01"
      enabled: true
      auth: ip
      allowed_ips: ["192.0.2.10"]
      allowed_certificates: ["web.example.internal"]
```

### Mixing modes

You can keep the token default and switch only specific clients to the IP mode.

```yaml
distribution:
  auth: token
  clients:
    - id: "web-server-01"
      enabled: true
      token_hash_file: "/etc/certpouch/tokens/web-server-01.sha256"
    - id: "lab-printer"
      enabled: true
      auth: ip
      inventory_access: "ip_and_names"
      allowed_certificates: ["printer.pvt.example.internal"]
```

## Registering and applying changes

- Adding, changing, or removing clients and changing `auth` or `token_hash_file` take effect when the distribution server restarts. Inventory IP changes take effect every `distribution.refresh_interval` without a restart.
- Before a change, run `certpouch server --check-config --config <new server.yaml>` with the new configuration. If DNS and issuance use the same `server.yaml`, also run `certpouch pipeline --check`.
- Right after a restart, HTTPS takes a moment to respond. Do not treat one failed health check as a failure; retry for a few tens of seconds.
- The server starts even with no clients (`clients: []`). You can start it on a loopback listener first and switch to an address reachable by clients when you register them.

## Switching authentication modes

This example moves a client running in the token mode to the IP mode. Switching to mTLS follows the same order.

1. Upgrade the server and client binaries to a version that supports authentication modes (v2.1.0 or later). A configuration without `auth` keeps working in the token mode, so upgrading first does not interrupt retrieval.
2. On the server, set `auth: ip` and remove the client's `token_hash_file`. Check that `inventory_access` is `ip` or `ip_and_names`. With `distribution.auth: ip` in inventory mode, unregistered hosts can fetch from this point on.
3. Validate the new configuration, replace the old one, and restart the distribution server.
4. On the client, set `client.auth: ip`, remove `client.token_file`, check with `certpouch pull --dry-run`, and then replace the configuration.

> [!CAUTION]
> Between steps 3 and 4, the client keeps sending its token and retrieval fails. Avoid scheduled run times and do step 4 right after step 3.

After switching, check:

| Request | Expected response |
| --- | --- |
| No ID (when `auth: ip` is set per client) | 401 |
| An unregistered ID (same) | 401 |
| A registered ID from a source IP that differs from the inventory | 401 |
| With `distribution.auth: ip` in inventory mode, a request without an ID or with an unregistered ID from an IP not in the inventory | 401 |
| The same, from an IP in the inventory | 200 (only that IP's names) |
| Fetching a certificate name that is not allowed | 404 |
| `pull --dry-run` from the client | Only the allowed certificates are shown |

Delete token files (client side) and hash files (server side) that are no longer needed.

## Related

- [Source control with the DNS inventory](dns-inventory.en.md)
- [Mutual TLS for the distribution API](mtls.en.md)
- [Client revocation](client-revocation.en.md)
- [Distribution authentication in the configuration specification](SPEC/02-configuration.en.md#distribution-authentication)
