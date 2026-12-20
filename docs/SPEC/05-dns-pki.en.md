# DNS and private PKI specification

[日本語](05-dns-pki.md)

This document defines fetching the DNS inventory, generating and applying NSD candidates, and issuing and renewing certificates with an existing CA.

## DNS features

| Stage | Command | Behavior |
| --- | --- | --- |
| Fetch the inventory | `dns fetch` | Fetches the inventory with a read-only service account and updates the cache only if validation succeeds. See [Sheets fetch settings](../sheets-fetch.en.md) |
| Generate candidates | `dns sync --stage-dir` | Generates forward and IPv4 reverse zones from an existing snapshot or CSV and saves candidates that passed `nsd-checkzone` |
| Review differences | `dns diff` | Shows the differences and serials between a candidate and the current zones, or between candidates |
| Apply | `dns apply` | Switches the managed snapshot and confirms the serials actually served. On failure, rolls back to the old records with a newer serial |
| Stage manually | `pipeline` | Commits the fetched cache and generates a validated candidate. The cache stays even if candidate generation fails |
| Apply a staged candidate | `pipeline --apply CANDIDATE` | Applies the selected candidate to initialized NSD |
| Synchronize automatically | `pipeline --once` / `--watch` | Confirms NSD activation before committing the cache, then issues or renews certificates. Uses no threshold for removals or replacements |

- Fetching the inventory and generating zones can run as independent commands.
- Certificates are issued with `cert renew`, using the same configuration.
- Distribution authorization can also use the Google Sheets snapshot. See [inventory columns and settings for distribution authorization](../dns-inventory.en.md).
- For the steps, see [DNS candidate setup and activation](../dns-sync.en.md).

### Operational requirements

- Compare with the output of the existing Python implementation before switching.
- Never store the production spreadsheet ID, internal DNS records, or credentials in the public repository.

## Inventory and record generation

| Field | Meaning |
| --- | --- |
| zone | FQDN of the managed zone |
| owner | Owner of the record. Unintended records outside the zone are rejected |
| type | Explicitly supported RR types |
| ttl | A positive integer number of seconds applied to the zone |
| value | Validated per RR type |

**Generated records**

- Column interpretation follows the [DNS inventory column rules](../dns-inventory.en.md).
- A and IPv4 PTR records are generated from the inventory's IPv4 addresses. IPv6 reverse zones are not generated.
- SOA and NS records come from the zone settings.
- `dns.zones.static_records` adds fixed records outside the inventory. A, AAAA, CNAME, MX, TXT, and PTR are supported, and CNAME conflicts and loops are checked.

**Reverse zones**

- With `dns.zones.reverse_zones`, the listed IPv4 /24 reverse zones stay in the candidate even with zero PTR records.
- If a zone outside the list is needed, candidate generation fails.
- Zone registration in NSD is done separately.

**Failures and stability**

- If fetching or validating Sheets fails, the cache is not replaced.
- Standalone `dns fetch` rejects a completely empty inventory and keeps the previous cache. Standalone `dns sync` rejects an empty inventory during generation.
- `pipeline --once` and `pipeline --watch` can apply a completely empty inventory when `dns.zones.reverse_zones` is explicitly configured. They keep the configured zones and static records, and confirm DNS activation before committing the cache.
- Output order is stable. If nothing but the serial differs, activation and reload are skipped.

## Serial management

Serials are 32-bit integers, and RFC 1982 serial arithmetic decides which is newer. They are either set explicitly or advanced by one from the existing generation's serial.

| Situation | Option |
| --- | --- |
| First candidate | `dns sync --serial N` |
| After managed generations exist | `dns sync --serial-from` takes the SOA serials from the current managed generation |
| Before NSD registration, regenerating from a generated candidate as the baseline | `dns sync --serial-from-baseline` carries over each zone's serial from the old candidate |

- Before applying, confirm that the serials used for rollback on failure will also be newer than the old generation's.
- Before applying, `dns diff` shows the differences and serials against the candidate. Before NSD registration, `dns diff --baseline` compares generated snapshots.

## Activation steps

In the current CLI, generating candidates and applying them to NSD are separate commands. The diagram shows an update after the initial NSD registration.

```mermaid
flowchart TD
    Input["Verified inventory cache, or CSV"] --> Sync["dns sync --stage-dir<br/>generate forward and IPv4 reverse candidates"]
    Sync --> Check["nsd-checkzone"]
    Check -->|failure| Stop["Exit with the current zones"]
    Check -->|success| Diff["Review with dns diff as needed"]
    Diff --> Apply["dns apply<br/>take the lock and revalidate candidate and current"]
    Apply -->|refused, or no differences| Stop
    Apply -->|applicable changes| Reload["Switch the generation and reload changed zones"]
    Reload --> Confirm{"Served SOA serial matches"}
    Reload -->|reload failed| Rollback
    Confirm -->|success| Done["Update complete"]
    Confirm -->|failure| Rollback["Reapply old records with a newer serial"]
    Rollback -->|recovered| Failed["Report the failed update"]
    Rollback -->|recovery failed| Manual["Keep the recovery record for manual inspection"]
```

1. `dns sync --stage-dir` generates forward and reverse zones from the inventory and validates every candidate with `nsd-checkzone`.
2. `dns apply` takes the apply lock and compares the candidate with the current zones. It confirms that the set of zones is the same and that NSD serves the current serials.
3. It revalidates and saves the candidate generation and the rollback generation, writes the recovery record, and then switches `current`.
4. It reloads the changed zones and confirms the new serials from SOA answers over loopback TCP.
5. If activation fails, it reapplies the old records with a newer serial. If recovery is impossible, it keeps the record and refuses further activations.

- The file pointer switches at once. NSD reloads multiple zones one after another, so there is no guarantee that they switch at the same moment.
- `dns apply --max-removed-records` limits the total number of removed or replaced record lines. The check uses the current generation and candidate read after taking the apply lock. The SOA and the zone-wide TTL are not counted.

## Private PKI

The existing private CA is the signer, and certificates are issued with Go's `crypto/x509`. No new root CA is ever generated.

- `cert renew` issues and renews with an existing RSA CA. See [settings and operation](../certificate-renewal.en.md).
- Encrypted PEM can be decrypted in memory with OpenSSL.
- External signers are not supported.

| Profile item | Requirement |
| --- | --- |
| Key | RSA 2048 initially |
| SAN | DNS SANs and IP SANs can be set |
| EKU | Server Authentication |
| Validity | Configurable |
| Chain | Includes the existing intermediate CAs |
| Publication | Only after every check of the new generation passes. An existing valid generation is never overwritten first |

### Renewal flow

1. Load the current certificates and the renewal policy.
2. Select unpublished targets, targets whose remaining validity is at or below the renewal threshold, or targets whose current certificate fails only the SAN policy. Report other validation errors as failures for the affected target.
3. Generate a new RSA leaf key and have the existing CA issue the leaf certificate directly.
4. Combine the configured intermediates into the chain for distribution.
5. Verify with the [common validation](04-certificate-deployment.en.md) and the required profile.
6. Take the publication lock, confirm that the current generation did not change during issuance, and switch to the new generation atomically.
7. Print the results. Clients fetch generations that reached the distribution inventory at their next Pull.

### Issuance constraints

- The renewal threshold and leaf validity are set in the renewal configuration.
- Every issuance uses a new key.
- Validity beyond the CA certificate's remaining validity is not allowed. If the CA is expired or the key does not match, issuance stops.
- Certificate serials are positive values from a cryptographic random source.
- The passphrase of an encrypted CA key is passed to OpenSSL through a dedicated file descriptor and never appears in process arguments or logs.
- Success is never judged only by the issuing process's exit code; the artifacts are verified. On failure, the existing published generation stays.
- The CA private key is isolated where only the issuance process can reach it, never reachable from the distribution API.
