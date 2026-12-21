# CertPouch implementation handoff

[日本語](HANDOFF.md)

## Before you start

- Check the current state with `git status --short`.
- If the work tree contains local migration material, keep it out of commits and logs. It may contain production information.

CertPouch currently supports publishing and issuing certificates, HTTPS distribution, Pull, placement, and rollback on Linux clients, and generating and applying NSD candidates from Sheets or CSV. To start operating it, see the [QuickStart](quickstart.en.md); to check behavior, see the [detailed specifications](SPEC/README.en.md).

## Implemented

### Installation and configuration

- `install.sh` and `uninstall.sh` in Linux releases place and remove only the binary. They keep configuration, credentials, certificates, state, and systemd units, and by default refuse to overwrite unmanaged files or delete a modified binary. See [Linux installation and removal](linux-installation.en.md).
- Server-side distribution, Sheets fetch, DNS generation, and certificate renewal are consolidated in `server.yaml`; retrieval and placement in `client.yaml`. See the [configuration command](configure.en.md) and the [configuration specification](SPEC/02-configuration.en.md).
  - `server.yaml` is read only in the v2 format, with `inventory`, `dns`, `certificates`, `distribution`, and optional `admin` sections. v1 top-level keys are rejected with an error that names the replacement.
  - YAML errors show the line, column, and unknown or duplicate key names, never values.
  - `configure dns` and `configure server` also write the v2 format.
- `configure client` and `configure server` create a validated initial configuration, destination, and publication store in a new directory. The credential handed to the distribution server is the client token's hash. See [initialization](manual-distribution.en.md#2-generate-the-initial-configuration-with-configure).
- `distribution.ca_endpoint`, `configure client-command`, `configure client --ca-sha256`, and `validation.issuer_from_chain` allow a new client to fetch the pinned trust bundle from a running server. If the server's HTTPS connection uses a different CA, the client needs that CA separately. See [CA retrieval](SPEC/03-distribution-api.en.md#ca-retrieval-and-initial-setup).
  - Pin matching and the after-the-fact verification of the TLS certificate with the pinned CA were checked by unit tests on Windows.
  - The end-to-end test from `configure client` onward is Linux-only and has not been run.
- Requires Go 1.26.11 or later. The distribution API uses Gin v1.12.0 for routing and shared handling.

### PKI and publication

- `pki.Validate` takes the certificate, chain, and private key and verifies them against the trust CA, issuer, expected SANs, and verification time that the caller sets. On success it returns the leaf and the SHA-256 fingerprint of its DER.
- With test CAs, a valid intermediate chain is accepted, and key mismatches, SAN mismatches, wrong issuers, unknown CAs, missing intermediates, missing EKUs, extra PEM data, and expired certificates are rejected.
- `cert publish` verifies a certificate issued by the existing CA and registers it as a new generation in the publication store. See [publishing](server-publication.en.md).
- `cert renew` uses the existing RSA CA for first issuance, renewal, and publication of the configured certificates. The dry run does not read the CA private key. Encrypted PEM is decrypted in memory with OpenSSL. See [certificate renewal settings and operation](certificate-renewal.en.md).
- Even when signing runs as an administrator, new generations are saved with the store's owner. A systemd timer example for renewal is included.
- `cert status` monitors the expiry of the certificates in the publication store locally. It does not contact the distribution server and reads only the published leaves. See [the monitoring command](certificate-renewal.en.md#monitoring-published-certificate-expiry).

### Distribution server

- `internal/distribution` holds the in-memory catalog of verified generations and the distribution API. It checks HTTPS, token hashes, source IPs, and certificate assignments.
- `internal/server` starts with TLS 1.2 or later and stops when the context ends.
- Gin's proxy trust and automatic redirects are disabled, and IP authorization uses the connection's source address.
- `internal/storage` resolves the managed `current` links and reads the certificate generations that the distribution API verifies.
- `certpouch server --config PATH` validates the YAML and the existing publication store and starts the HTTPS distribution server. See [server.example.yaml](../configs/server.example.yaml).
- `server --check-config` validates the configuration, the TLS key pair, and the published generations without starting the listener.
- A unit example runs the distribution server as a dedicated user. See [server setup](server-publication.en.md).
- Every `distribution.refresh_interval`, the distribution server rereads the publication store and the IP authorization from the cache or CSV without a restart. If an invalid inventory is loaded, inventory-mode authentication stops until it recovers.
- The distribution API records the results of list, metadata, and download requests in structured logs. If the periodic store verification fails, health returns 503. See the [distribution API specification](SPEC/03-distribution-api.en.md).
- With an `admin` section, `internal/admin` serves a read-only domain list on a separate HTTPS listener (default `127.0.0.1:8444`). It shows the inventory names and kinds (host or alias), DNS agreement with the managed generation, and the state and expiry of the published certificates. Viewer authentication is explicitly one of `none`, `token`, or `ip`. See the [admin view specification](SPEC/09-admin-view.en.md).

### Authorization and revocation

- In DNS inventory mode, the default retrieval rule matches the source IP to the certificate name's address in the inventory cache or CSV. Permissions for other hosts can be added with per-client, per-certificate exceptions. With `distribution.auth: ip` in inventory mode, `distribution.certificate_access_overrides` adds exceptions for requests without a registered ID. See [DNS inventory setup](dns-inventory.en.md).
- `dns fetch` saves a last-success record that can be checked against the cache. `dns fetch --status` shows that state locally. `inventory.max_age` rejects new distribution requests based on an expired inventory. See [cache expiry](dns-inventory.en.md).
- The distribution authentication mode is selected from `token`, `mtls`, and `ip` with `distribution.auth` and `distribution.clients[].auth`. With `distribution.auth: ip` in inventory mode, hosts not registered in `clients` can fetch by inventory IP match. See [distribution clients and authentication](distribution-clients.en.md).
- The distribution API can optionally use mTLS. It verifies client certificates against the CA and matches fingerprints to client IDs, while keeping token and IP authorization. See [mTLS](mtls.en.md).
- An optional revocation list rejects client IDs or mTLS leaves without restarting the distribution server. See [revocation](client-revocation.en.md).

### Client

- `internal/client` fetches the inventory over HTTPS, pins the download to the selected generation, and verifies the checksums, the fingerprint, and the local certificate policy.
- `certpouch pull --dry-run --config PATH` compares the authorized inventory with the configured destinations and prints `install`, `update`, or `unchanged`. See the [client configuration example](../configs/client.example.yaml).
- A normal `pull` on Linux switches to the verified generation and goes back to the previous one if the systemd activation fails. See [deployment and manual recovery](client-deployment.en.md).
- `pull --bootstrap` places only certificates that are not placed yet, without service actions. It is for the first setup of consumers that cannot start without a certificate, such as Docker. Behavior on Linux was checked with test commands and a test server. The combination with real Docker and Compose has not been checked. See [first placement for containers](client-deployment.en.md#first-placement-for-containers).
- After an abnormal exit, the next Pull reactivates the previous generation before contacting the server, if the previous generation and the recovery record can be confirmed. Without a previous generation, manual recovery is required.
- `status --config PATH` shows locally the published certificate details, the deployment state, and the last synchronization time recorded by a successful Pull.
- With the client's `service.verify_tls`, Pull confirms after deployment and during recovery that the service returns the active generation's certificate. See the [Keycloak example](client-deployment.en.md).
- There are systemd timer examples and an [installation guide](client-deployment.en.md).
- A [guide](proxmox-deployment.en.md) applies certificates to `pveproxy` on Proxmox VE with `pvenode cert set`. It has not been tested on real Proxmox VE.

### DNS

- `dns sync` generates NSD zone candidates from an existing cache or CSV. `dns apply` validates candidates and rollback generations in a dedicated management directory and confirms activation in NSD by the SOA serial. See [DNS zone generation and activation](dns-sync.en.md).
- Static records can be added in the DNS configuration. `dns diff` shows the differences before applying.
- Serials:
  - `dns sync --serial-from` computes the next serial from the managed `current`.
  - The first candidate takes `--serial N`.
  - `configure dns` writes no serial. A `--dry-run` without a serial shows serial 1.
- `dns fetch` authenticates the service account with Go's OAuth2 library and fetches the inventory with the official Sheets client. The cache is replaced only if all ranges and the contents pass validation. See [fetch settings and scheduling](sheets-fetch.en.md).

### Releases and documentation

- Release Please manages the release PR. After merging, it creates the tag and the draft and attaches the verified Linux amd64 and arm64 packages. See [releases](release-and-acceptance.en.md).
- The documentation is maintained in Japanese and English (`*.en.md`) and published to GitHub Pages with MkDocs by the `Docs` workflow. See [documentation site](release-and-acceptance.en.md#documentation-site).

## Verified scope

| Area | What was checked |
| --- | --- |
| HTTPS distribution and Pull | On WSL loopback with real systemd: first placement, timer updates, re-pulling the same generation, and local status. An unprivileged reload could read the 0640 private key and certificate and could not write to the key or generation directories. When the old certificate kept being served, the mismatch was reported, the old generation was reactivated, and the update was retried |
| Distribution server unit | On WSL, the bundled unit with its user and paths replaced for testing started as an unprivileged user and answered HTTPS health checks |
| Keycloak | With Keycloak 26.8.2 on WSL and a temporary systemd unit: the first Pull from the HTTPS distribution API, redelivery of the old certificate after a failed restart, and the retried update. Keycloak tests are enabled explicitly with an environment variable |
| Authorization and revocation | WSL end-to-end tests covered DNS inventory IP changes and expiry, matching of mTLS certificates and tokens, revocation of IDs and certificates, and recovery from an invalid revocation list |
| CA renewal | With a generated intermediate CA: issuing new keys, encrypted PEM, refusing generation conflicts, and the renewal timer. Renewal of an expired certificate from a temporary systemd timer on WSL |
| DNS | With a temporary NSD 4.8 on WSL: `nsd-checkzone`, applying forward and reverse candidates, carrying over SOA serials, and rollback. The provided CSV was checked up to candidate generation |
| DNS migration checks | `dns diff --baseline` compares candidates before registration. `dns sync --serial-from-baseline` carries over the baseline's SOA serials. After registration, `dns apply --max-removed-records` limits the number of removed or replaced records |
| DNS comparison with the old Python tool | From the 22 valid rows of the provided CSV, one forward and two reverse zones were generated and passed `nsd-checkzone` 4.8.0. Excluding one empty label from the old Python output, all 40 A and 40 PTR records matched. The old templates, static records, and live zones are checked during migration |
| Google Sheets | With simulated HTTPS: OAuth, range fetching, and rejection of incomplete responses. Fetching with a real service account was confirmed during the introduction into an existing environment |
| Admin view | Unit tests cover configuration validation, authentication (token and IP), request restrictions, and the displayed content. DNS agreement was checked in Linux tests on WSL. The page and filtering were checked in a local browser with sample data. Display against a real inventory, NSD managed generation, and publication store, and `go test -race`, have not been checked |
| Introduction into an existing environment | v2.0 to v2.1 were introduced into an environment with an existing NSD (with secondaries), an encrypted intermediate CA key, and a Sheets inventory. Confirmed: NSD activation by the pipeline and about 200 initial issuances, distribution and Pull in the IP mode, and activation in nginx. Reloads on renewal and renewal of the distribution server's own certificate have not been confirmed. The caveats found were added as warnings to each guide |

### Reproducing the checks

| What | Command and conditions |
| --- | --- |
| Routine checks | `go test ./...` and `go vet ./...`. The HTTPS tests need loopback connections |
| Linux-specific tests | Not part of a normal run on Windows |
| Distribution and Pull with real systemd | On isolated Linux, with administrative privileges: `CERTPOUCH_TEST_SYSTEMD=1 go test -run TestLinuxPublicationAndPullWorkflow ./cmd/certpouch`. The temporary test unit is stopped at the end. Without the variable, service actions are verified with a substitute test command |
| CA renewal with real systemd | `CERTPOUCH_TEST_SYSTEMD=1 go test -run TestRenewWithPrivateCA ./cmd/certpouch` |
| NSD end to end | Requires `nsd`, `nsd-control`, and `nsd-checkzone` |

## Next tasks

1. Rerun the end-to-end test on an isolated host with the same Keycloak systemd unit and service user as in production, and check key access permissions and restarts. See [deployment](client-deployment.en.md) and [acceptance criteria](SPEC/06-verification-operations.en.md).
2. Design the procedure for adding and removing managed zones. In the existing environment, the existing zone definitions were kept and only `zonefile` was pointed at the managed generation. See the [DNS specification](SPEC/05-dns-pki.en.md) and [preparing zones at startup](dns-sync.en.md#preparing-zones-at-startup).
3. During a real renewal, check the consumer's reload and TLS comparison. Also check the restart procedure when the distribution server's own TLS certificate is renewed.
4. Consider the issues found during the introduction into the existing environment:
   - `fullchain.pem` in published generations, so that the concatenated certificate of the old layout no longer has to be generated for compatibility
   - The distribution server rereading its own TLS certificate without a restart
   - Setting `notify` and `provide-xfr` in the generated NSD include

## Operational notes

- With periodic loading enabled, changes to published generations and the DNS inventory take effect without a restart.
- Changes to configuration files, tokens, TLS keys, and similar take effect on restart.
- Check integration with production DNS and the existing CA separately. Caveats found during the introduction into the existing environment were added to these guides:
  - systemd protection settings: [publishing certificates on the server](server-publication.en.md#running-the-distribution-server-with-systemd)
  - CA passphrase and SANs: [certificate renewal](certificate-renewal.en.md#ca-key-and-chain)
  - NSD migration: [DNS zone generation and activation](dns-sync.en.md#preparing-zones-at-startup)
  - Switching existing services: [deployment on the client](client-deployment.en.md#switching-an-existing-service)
  - Client registration and authentication modes: [distribution clients and authentication](distribution-clients.en.md)

For building release candidates, restoring backups, and checks in the operating environment, see [releases and operational acceptance](release-and-acceptance.en.md).
