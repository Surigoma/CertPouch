# Certificate distribution API specification

[日本語](03-distribution-api.md)

## Requirements

- A versioned HTTPS API with authentication and configurable per-certificate authorization.
- Tokens are the default; mTLS only and direct source IP only are selected explicitly. In the IP mode, hosts that share an IP cannot be told apart.
- Retrieval is limited by the configured inventory or static authorization rules.
- The CA private key is never distributed.
- Metadata includes the name, SHA-256 fingerprint, NotBefore/NotAfter, Subject, SANs, Issuer, and version.
- Downloads clearly separate the chain from the private key.

## Common HTTP contract

**TLS and authentication**

- The minimum TLS version is 1.2. Clients verify the host name and CA and never disable verification.
- `X-CertPouch-Client-ID` identifies the client. `Authorization: Bearer <token>` is required in the token mode and rejected in the other modes. Credentials are never passed in URLs.
- Every API except health and, when enabled, CA retrieval (`/api/v1/ca`) requires client authentication and applies the configured retrieval rules. Metadata is not public either.
- The client ID determines the mode and the enabled state. Token hashes are compared in constant time. In the IP mode, 401 is returned if no certificate is allowed for the source IP.
- With `distribution.auth: ip` in inventory mode, requests without an ID header and requests with an unregistered ID are authorized when their source IP matches the inventory IP of the certificate name or an exception host specified in `distribution.certificate_access_overrides`. Requests with more than one ID header are rejected. The client ID in logs is `ip:<source IP>`. See [retrieval by unregistered hosts](02-configuration.en.md#distribution-authentication).
- Redirects are not followed and count as failures. Credentials are never forwarded to another origin.

**Source IP and authorization**

- The IP comes from the TCP connection, with IPv4-mapped IPv6 normalized.
- `Forwarded` and `X-Forwarded-For` are not trusted. Direct connections to the distribution server are assumed.
- In DNS inventory mode, `inventory_access: ip` checks the IP of the certificate's logical name and any configured exception hosts. Token and mTLS clients can also use `names`, `ip_and_names`, or `all`. See [inventory access settings](02-configuration.en.md#distribution).
- In static mode, the client's allowed IPs and certificate assignments are used.

**Format and limits**

- JSON is UTF-8, times are RFC 3339 in UTC, and fingerprints and SHA-256 values are 64 lowercase hex characters.
- Every response carries `Cache-Control: no-store` so that private keys are not cached.
- Timeouts: 60 seconds for the whole client request, 5 seconds for the server's ReadHeaderTimeout, and 60 seconds for its WriteTimeout.
- A single download response is limited to 4 MiB (after JSON encoding). Clients also limit how much they read from the stream.
- If an HTTP request fails, Pull exits non-zero. Scheduled runs retry at the next timer.

## Endpoints

| GET path | Success | Contents |
| --- | --- | --- |
| `/api/v1/health` | 200 | Only `{"status":"ok"}`. No secrets or inventory |
| `/api/v1/ca` | 200 | Only with `distribution.ca_endpoint: true`. The public certificates of the trust CA. See [CA retrieval](#ca-retrieval-and-initial-setup) |
| `/api/v1/certificates` | 200 | Metadata of the authorized certificates as a `certificates` array |
| `/api/v1/certificates/{name}/metadata` | 200 | Metadata of the currently published generation |
| `/api/v1/certificates/{name}/download?version={version}` | 200 | The full set of the requested immutable generation |

**Parameters**

- `version` is required for downloads.
- URLs contain only non-secret identifiers.
- name and version are validated after decoding; path separators, double decoding, and directory traversal are rejected.

**List**

- Sorted by name in ascending order.
- Unpublished certificates are not included, even with permission.
- An empty list is a normal 200.
- Every authorized certificate is returned. The client processes only the targets listed in its local configuration.
- If a configured target is missing from the list, Pull fails.

### Metadata example

`<...>` are placeholders that describe the type, not real values.

```json
{
  "name": "web.example.internal",
  "version": "<opaque-version-id>",
  "fingerprint": "<64-lowercase-hex>",
  "not_before": "2026-11-01T00:00:00Z",
  "not_after": "2027-02-01T00:00:00Z",
  "subject": "CN=web.example.internal",
  "dns_sans": ["web.example.internal"],
  "ip_sans": [],
  "issuer": "CN=Example Intermediate CA",
  "artifact_sha256": {
    "certificate.pem": "<64-lowercase-hex>",
    "chain.pem": "<64-lowercase-hex>",
    "private-key.pem": "<64-lowercase-hex>"
  }
}
```

| Artifact | Contents |
| --- | --- |
| `certificate.pem` | The leaf certificate only |
| `chain.pem` | From the intermediate CA that issued the leaf up through higher intermediates. No root. May be empty when the root signed directly |
| `private-key.pem` | The private key of the leaf |

### Download format

A download returns the metadata and the PEM strings as JSON. The `metadata` in a real response contains every field of the previous section.

```json
{
  "metadata": { "name": "web.example.internal", "version": "<opaque-version-id>" },
  "artifacts": {
    "certificate.pem": "<PEM string>",
    "chain.pem": "<PEM string>",
    "private-key.pem": "<PEM string>"
  }
}
```

**Client checks**

- Artifact hashes are computed over the UTF-8 bytes of the PEM strings after JSON decoding. Line endings are compared without normalization.
- Keys other than the three expected ones are rejected.
- The name and version in the response are compared with the request. If they disagree with the metadata or hashes already fetched, nothing is deployed.

**Server consistency**

- Each request reads one immutable generation. Even if the published generation changes meanwhile, keys and certificates from different generations are never mixed.
- If the requested generation was deleted, the request ends with 409. The client fetches the metadata again at its next Pull.

The hashes are integrity checks, not an independent signature that protects against a compromised distribution server. Use them together with TLS and local verification of the CA, SANs, and issuer.

### CA retrieval and initial setup

To save the effort of copying CA files to receiving hosts, the distribution server can return the public certificates of the trust CA. Trust rests on a SHA-256 pin that the administrator passes through a separate channel.

- Disabled by default. `distribution.ca_endpoint: true` enables it and returns `certificates.trust_ca_file`. PEM blocks other than CERTIFICATE, non-CA certificates, or unparsable certificates make startup fail. Private keys are never returned.
- The response has the single key `{"artifacts":{"trust-ca.pem":"<PEM string>"}}`. There is no authentication or IP restriction. Enable it on the premise that the CA's Subject is visible to unauthenticated sources.
- The pin is the SHA-256 of the certificate DER (64 lowercase hex characters). Running `certpouch configure client-command` on the distribution server prints a `configure client` command with the pin of each CA. No credentials are printed.
- The receiving host fetches with `configure client --ca-sha256` and saves only the certificates that match the pins as `trust-ca.pem`. If any pin fails to match, it fails and creates no configuration directory.
- With `--server-ca`, the fetch verifies TLS as usual. Without it, TLS cannot be verified until the CA is fetched. The request therefore carries no credentials, and after the response the distribution server's TLS certificate is verified with the pinned CA against the URL's host name. A response that fails this check is not used. On success, the same CA is also used as `server.ca_file`.
- If a different CA issued the distribution server's TLS certificate, specify `--server-ca`. On a server that requires mTLS through `tls.client_ca`, an initial fetch without a client certificate is rejected during the TLS handshake.

## Error contract

| HTTP | Condition | code |
| --- | --- | --- |
| 400 | Invalid name, version, or input format | `invalid_request` |
| 400 | A non-HTTPS request reached a handler | `https_required` |
| 401 | Missing authentication, invalid token, disabled or unknown ID, source IP rejected in static mode | `unauthorized` |
| 404 | The certificate does not exist, or the source is not allowed to fetch it | `not_found` |
| 405 | A method other than GET | `method_not_allowed` |
| 409 | The requested generation is unavailable | `version_unavailable` |
| 503 | Health detected a failed periodic load of the publication store, a failed inventory load, or an exceeded inventory expiry | `unavailable` |

- Responses take the form `{"error":{"code":"...","message":"..."}}` and contain no paths, secrets, or internal stacks.
- No response reveals whether a certificate exists before authorization.

### Loading the publication store

- The publication store is loaded at startup.
- If verification fails during a periodic load, health returns 503 and the distribution API keeps the last verified inventory. It returns to 200 after the next successful verification.
- Expired generations are checked for key, issuer, chain, SANs, and EKU as of the last moment of their validity. Generations that pass are removed from distribution with a warning, and loading continues with the others.
- Verification errors other than expiry are treated as the load failure above.
- Newly registered generations are verified against the current time.

### Authorization in DNS inventory mode

- If a source with a valid token is allowed no certificate, the list returns 200 with an empty array. Individual metadata and downloads return 404.
- Authorization from a new inventory takes effect every `distribution.refresh_interval` (default 5 seconds).
- If reloading the inventory fails, authentication stops and returns 401 until a valid inventory is loaded.
- With `inventory.max_age`, every new request checks the inventory's expiry based on the fetch record, and expired inventories give 401.

### Credential changes and revocation

- Credential changes apply to new requests after a restart with the new configuration.
- With a revocation list, the periodic reread can reject client IDs and mTLS certificates. If the list cannot be read, distribution authentication stops until a valid list is loaded. See [revocation](../client-revocation.en.md).
- Private keys already fetched cannot be recalled. Replace keys and certificates as needed.
- With mTLS enabled, every HTTPS connection requires a verified client certificate. For distribution operations, the leaf fingerprint is bound to the client ID. IP checks still use the direct TCP source. See [mTLS](../mtls.en.md).
