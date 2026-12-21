# Verification and operations

[日本語](06-verification-operations.md)

## Test requirements

- Provide unit and integration tests.
- Never use real production certificates, private keys, or credentials; use temporary directories and generated test CAs.
- Add tests for every security-relevant behavior.

| ID | Area | Acceptance criteria |
| --- | --- | --- |
| T01 | Configuration | Rejects unknown and duplicate keys, wrong types, empty required values, duplicate IDs, and dangerous paths and permissions |
| T02 | TLS | Succeeds with the right private CA; fails with an unknown CA, a host name mismatch, or expiry |
| T03 | Authentication | The token mode rejects missing, invalid, and disabled tokens; the mTLS mode confirms a verified certificate and matching fingerprint. The IP mode accepts only matching direct connections. Unknown IDs are rejected, except that with `distribution.auth: ip` in inventory mode, requests without an ID or with an unregistered ID are accepted if the source matches the inventory IP of the certificate name or an exception host in `distribution.certificate_access_overrides`. Registered disabled IDs and requests with tokens are rejected. Credentials never reach the logs |
| T04 | IP | Checks IP/CIDR boundaries, IPv4/IPv6, and mapped IPv6, and cannot be bypassed with forwarding headers |
| T05 | Authorization | Disallowed certificates cannot be obtained from list, metadata, or download. In DNS inventory mode, check all four `inventory_access` settings. For IP rules, check the matching record and exceptions. With fixed targets, reject invalid exceptions. With inventory-based issuance, ignore exceptions for removed names or hosts |
| T06 | Certificates | Rejects invalid PEM, key mismatches, not-yet-valid or expired certificates, SAN or issuer mismatches, and invalid chains or EKUs |
| T07 | Integrity | Rejects modified artifacts, mixed generations, oversized responses, unknown artifacts, and mismatched requested versions |
| T08 | Idempotency | A re-pull of the same generation does not repeat placement or reload, and broken local state is not overlooked |
| T09 | Differences | Detects leaf changes, chain-only changes, and generation updates |
| T10 | Placement | Keeps `current` even if temporary writes or permission settings fail, and serializes concurrent Pulls |
| T11 | Recovery | Reactivates the previous generation after reload failure, timeout, or is-active failure, and reports failed recovery |
| T12 | Interruption | Detects incomplete work after stops and restarts before and after the switch, and recovers or stops safely |
| T13 | dry-run/status | dry-run has no side effects. status contains no private keys and reflects the actual files |
| T13a | First placement | `--bootstrap` places only unplaced certificates and runs no service action or TLS comparison. It does not touch existing generations or incomplete deployments |
| T14 | Publication | Rejects invalid registered generations and references outside the storage root; concurrent retrieval never mixes generations |
| T15 | DNS | Forward and reverse zones, serial boundaries, no changes, fetch failure, checkzone failure, reload failure |
| T16 | Issuance | SANs, keys, validity, chain, serial, renewal threshold, reissuance for SAN mismatches, rejection of other validation errors, and keeping the old generation when issuance fails |

Commands:

| Command | Contents |
| --- | --- |
| `gofmt` | Run after changing Go code |
| `task test` | `go test ./...` |
| `task verify` | `go vet ./...` and `go test -race ./...`. Run the race tests where supported |

NSD and systemd integration is verified in isolated Linux environments. Mocks alone never count as support for the real environment.

## Certificate distribution acceptance scenario

1. Create HTTPS server and distribution certificates from a test CA.
2. Verify and save the distribution certificate and assign only it to a client.
3. Pull with the right CA, credentials, and allowed IP, and check the permissions and paths of the placement.
4. Confirm that a re-pull causes no service action.
5. Update to a new generation and confirm over TLS that the service serves the new certificate.
6. Confirm that invalid credentials, another certificate name, or a disallowed IP cannot fetch anything.
7. Inject an invalid certificate and a reload failure, and confirm that the old generation is kept or recovered and the exit is non-zero.
8. Confirm that dry-run, status, and logs contain no secrets.
9. On one Keycloak host, verify the reference layout, reload/restart, and recovery. Production changes happen only within the scope of a separate explicit work order.

With an isolated Keycloak 26.8.2, PEM references, restarts through systemd, and rollback were confirmed.

- The service user, unit, and key access of the operating environment are checked separately.
- Setups with keystores and activation by reload have not been verified.

## Logs and state

**Structured logs**

- Include timestamp, client_id, certificate_name, operation, result, and error_category.
- Never record private keys, tokens, passphrases, authentication headers, or bodies that contain credentials.

**Distribution API logs**

- Gin uses release mode by default. To inspect startup warnings or route registration debug logs, set `GIN_MODE=debug` before starting.
- The results of list, metadata, and download requests are recorded as JSON logs.
- `time` is the event time.
- The client ID is the authenticated ID or `ip:<source IP>` for an unregistered inventory IP client. The certificate name is the value registered in the publication store. If authentication fails, the client ID is empty.
- Failures while sending are recorded as `transport`.

**Pull logs**

- Structured logs report where a failure occurred: inventory retrieval, planning, fetching, placement, saving state, and so on.

**Synchronization files**

- Save the successful generation, fingerprint, and last synchronization time in UTC per certificate.
- Also save the most recent error category recorded after taking the destination lock.
- The deployment state is decided by `status`, which checks the actual files.
- Never duplicate tokens or private keys into state.
- State files are updated atomically. `status` never hides inconsistencies with the actual files.

## Operations

**Permissions**

- The HTTPS server runs as a dedicated user with only the minimum permissions on its storage and TLS key.
- Pull runs with local privileges that can change owners and run systemd actions. Unprivileged users must not be able to modify its configuration.

**Scheduled runs and backups**

- Use systemd oneshot services and timers for scheduled runs. Based on each timer example, set the interval and the spread across hosts for your environment.
- Back up destinations, state, configuration, and trust CAs, and test recovery. Keys in backups are secrets too.
- Before the first introduction, back up the existing service configuration and certificates and prepare a way back to the old path.

**Leaks and CAs**

- If credentials leak, disable the client and confirm that the distribution API rejects it. A revocation list with periodic loading can also reject it. If the key may have leaked as well, replace the certificate and key. See [revocation](../client-revocation.en.md).
- Plan CA trust updates separately from distribution certificate updates. Revocation and CA switches are never assumed to be solvable by a normal Pull alone.

**Monitoring**

- Monitor disk space, approaching certificate expiry, synchronization failures, and recovery failures.
- Monitoring tools, notification targets, and thresholds are configured in each environment.

## Remaining checks at introduction

| ID | Implemented and verified | To check at introduction |
| --- | --- | --- |
| D01 | Build requirements and dependency versions are in [go.mod](../../go.mod). Deployment targets Linux/systemd | Behavior on the distribution and setup you operate |
| D02 | Distribution API, configuration, token hashes, and publication steps are implemented | How tokens are delivered and rotated in operation, and their permissions |
| D03 | Publication, distribution, and placement of existing certificates were confirmed with a generated test CA | Format, SANs, issuer, and trust CA of the certificates used in operation |
| D04 | PEM placement, systemd restarts, and rollback were confirmed with an isolated Keycloak | Key access and first recovery with the real unit and user |
| D05 | systemd timer examples and TLS comparison timeouts are provided | Synchronization intervals, monitoring thresholds for disk, expiry, and sync failures, and notification targets |
| D06 | Syntax validation of candidates generated from the provided CSV and comparison of A and PTR records were done | Real Sheets connection, comparison of static records, SOA, NS, and TTL, and replacement of managed zones |
| D07 | Issuance with a test intermediate CA, encrypted PEM, and the renewal timer were verified | Issuance and distribution with the same key protection as in operation, the renewal threshold, and recovery |
| D08 | Mutual TLS and the client revocation list are implemented | Rotating and revoking credentials in operation. Trusted IPs through a proxy are designed only if that setup is adopted |

For the scope confirmed in isolated environments, see the [handoff notes](../HANDOFF.en.md). For the checks used in an actual migration, see [releases and operational acceptance](../release-and-acceptance.en.md).
