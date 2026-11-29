# Certificate storage, validation, and deployment specification

[日本語](04-certificate-deployment.md)

## Requirements

**Validation**

- Before publication and before deployment, verify the PEM, the key match, the validity period, the expected SANs, the expected issuer, the chain, and the Server Authentication EKU.
- Use Go's `crypto/x509`, `crypto/rsa`, and `crypto/tls`.
- Treat the existing CA as the trust setting and never generate a new root CA automatically.

**Pull**

- Pull is idempotent and runs service actions only after a placement completes successfully.
- It downloads, verifies checksums, sets owners and permissions, switches the active generation atomically, confirms the reload, and recovers on failure.
- It never runs commands received from the server.

## Storage model

```text
<certificate_dir>/<name>/
  versions/<version>/
    certificate.pem
    chain.pem
    private-key.pem
  current -> versions/<version>
```

**Generations and switching**

- A version is an opaque ID: 128 random bits as 32 lowercase hex characters. The contents of a published generation never change.
- All artifacts are written to a temporary directory on the same file system, verified and fsynced, committed as a generation, and then `current` is switched by rename.
- Publication is serialized per certificate. Readers read only from a pinned generation.
- Generations are never deleted automatically. When an operator deletes them, `current` and the previous generation needed for recovery must stay.

**Publication and loading**

- `cert publish` and `cert renew` register verified certificates in this format.
- Metadata is generated when the distribution inventory is assembled.
- The distribution server loads and re-verifies the published generations at startup. With periodic loading, it switches to a new inventory only when the whole inventory passes verification. See [publishing and pickup](../server-publication.en.md).

**Protection**

- The server's storage is accessible only to its owner, and distributed private keys are 0600. CA signing keys are never stored.
- Unknown symlinks, references outside the storage root, and artifacts that are not regular files are rejected. `current` must be the only symlink, and it must point to a managed generation.

## Validation policy

| Target | Rule |
| --- | --- |
| PEM | The expected block types and counts. Extra private keys and non-empty unknown data are rejected |
| Private key | Unencrypted RSA PKCS#1/PKCS#8 PEM, at least 2048 bits |
| Key match | The certificate's public key matches the public part of the private key |
| Leaf | Not a CA certificate. RSA server certificates are in scope |
| Time | NotBefore ≤ now < NotAfter in UTC. No grace period for expiry |
| SAN | Matches the configured DNS/IP SAN set. Duplicates and order are ignored; DNS names are normalized for case and trailing dots |
| Host name | No fallback to the CN. IP addresses are verified against IP SANs |
| Issuer | The signature is verified with the locally configured issuer certificate. The Issuer DN alone is never trusted. With an explicit `issuer_from_chain`, the first certificate of the distributed chain (or the root, if the chain is empty) is the issuer, and trust is established by chain verification |
| Chain | `x509.Verify` with the explicit trust anchors and the distributed intermediates |
| EKU | Must explicitly include ServerAuth. A missing EKU is never accepted implicitly |

- Wildcards and SANs not in the configuration are rejected.
- Certificate CRLs and OCSP are not consulted. For revoking distribution clients, see [revocation](../client-revocation.en.md).

## Change detection

- The fingerprint is the SHA-256 of the leaf DER.
- To detect chain-only updates as well, the version and each artifact hash are compared in addition to the fingerprint.
- "No update needed" is never decided from the local state file alone; the actual files in `current` are verified.
- If the generation is the same, every hash matches, and verification passes, the file switch and reload are skipped.
- Broken files, permission mismatches, and incomplete states are never treated as a successful synchronization.

## Pull state transitions

```mermaid
flowchart TD
    Start["Check configuration and incomplete deployments"] --> Check["Compare the source list with local files"]
    Check -->|comparison or validation error| Stop["Exit with error"]
    Check -->|same generation, verified| Record["Record the successful generation and sync time"]
    Check -->|new or updated| Fetch["Fetch the pinned generation and verify certificate and key"]
    Fetch -->|verification failed| Stop
    Fetch -->|verification passed| Stage["Save the generation and create a recovery record"]
    Stage --> Switch["Switch current atomically"]
    Switch --> Apply["systemd action or local command<br/>TLS comparison if configured"]
    Apply -->|success| Record
    Apply -->|failure| Prior{"Previous generation?"}
    Prior -->|yes| Rollback["Roll back and reactivate"]
    Prior -->|no| Manual["Remove current, manual recovery"]
    Rollback -->|recovered| Stop
    Rollback -->|recovery failed| Inspect["Keep the recovery record for manual inspection"]
```

| State | Work | On failure |
| --- | --- | --- |
| Prepare | Configuration, locking, check for an incomplete previous state | Exit without touching the current generation |
| Compare | Authentication, list and metadata retrieval, local comparison | Also exit non-zero if a configured target is missing from the list |
| Fetch | Download the pinned version to a temporary area | Exit with `current` kept |
| Verify | Hashes, PEM, key, SANs, issuer, chain, validity | `current` is not changed |
| Ready | Owners and permissions, commit the generation, persist the previous generation and the action state | `current` is not changed |
| Switch | Create a temporary symlink and rename it to `current` | Exit with the old `current` kept |
| Activate | The configured systemd action or local command, and the TLS comparison if configured | Proceed to recovery |
| Complete | Persist the successful generation, sync time, and state | A failure to save the state is also a non-zero exit that needs checking |
| Recover | Roll back to the old `current`, reactivate and check the old setup | Report the recovery failure explicitly and exit non-zero |

### Destination layout

- The destination uses the same `versions` and `current` layout as the server.
- In each generation, the client writes `fullchain.pem`, the leaf followed by the intermediates, in addition to the three distributed artifacts.
- Services normally use `current/fullchain.pem` and `current/private-key.pem`. Services that need only the leaf use `current/certificate.pem`.
- The temporary area and the committed generations are on the same file system. Files and parent directories are synced; check the guarantees on power loss.
- An atomic pointer switch alone does not guarantee that a service opening several files at different times sees the same generation. It is a condition of introduction to serialize service starts and reloads during updates in operation, and to confirm how files are referenced in the first Keycloak test.

### Activation and confirmation

| Method | Success condition |
| --- | --- |
| `service` | The systemd action and `is-active` succeed within 30 seconds |
| `command` | Runs with the configured argument array, without shell expansion, and exits 0 within the timeout |

- Both methods repeat the same action on rollback.
- With `service.verify_tls` or `command.verify_tls`, a direct TLS connection is made after the action, and the trust CA, server name, and SHA-256 of the active generation's leaf are compared.
- The whole TLS comparison is limited to 15 seconds by default, configurable from 1 second to 2 minutes. If nothing matches within the limit, the activation fails, and the same check applies when reactivating the previous generation. See [examples](../client-deployment.en.md).

### First placement (bootstrap)

`pull --bootstrap` places only the first certificates in an environment where the consuming service does not exist yet. It is meant for services, such as containers, that can start only once the certificate is mounted.

- For certificates without `current`, it performs the same fetch, verification, saving, and switch as a normal Pull. It runs no `service` or `command` and no TLS comparison.
- Certificates with `current` are not changed. If the generation is the same and verified, it records the synchronization as `unchanged`; if a different generation exists, it verifies the current generation locally and shows `present`. A verification failure is a failure of that certificate.
- If `.pull-lock` exists, recovery that reactivates the service is needed, so it places nothing and reports a failure for that certificate. Recovery is done by a normal Pull.
- It can be combined with `--dry-run` and shows `install`, `unchanged`, or `present`.
- Updates are done by a normal Pull after the service starts. Running bootstrap alone on a schedule never updates certificates.

### Failure and recovery

- On a first placement without a previous generation, a failed activation removes `current`, and the failed generation is not treated as active. Restoring the original service configuration follows the migration steps prepared in advance; complete automatic recovery is not guaranteed.
- The state before and after switching `current` is recorded in a local journal.
- At the next start, incomplete work is detected and, if a previous generation exists, recovered and checked.
- Without a previous generation, or with a corrupted state, automatic updates stop and manual inspection is requested.
- A successful rollback deletes the recovery record. If manual inspection is needed, the recovery record is kept.

### Multiple certificates

- Certificates are processed one by one in name order, and one failure does not stop the rest.
- These failures are reported by name on standard error as failures of that certificate only:
  - A name missing from the server's inventory
  - A failed local verification
  - A failed download, placement, or activation
  - A failed recovery after an abnormal exit
- Except with `--dry-run`, a failure after taking the destination lock also records that certificate's `last_error_category`.
- Lines for successful certificates go to standard output.
- If anything fails, the number of failures is printed at the end and the exit code is 1. `--dry-run` likewise evaluates everything.
- If retrieving the inventory itself fails, or on interruption by SIGTERM or SIGINT, the remaining certificates are not processed.
- The successful synchronization time is kept per certificate.
