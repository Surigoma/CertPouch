# Scope and architecture

[日本語](01-scope-architecture.md)

## Scope

CertPouch is a single Go binary that provides:

- Self-hosted DNS management (generating, validating, and applying candidates for NSD)
- Issuance and renewal of certificates with an existing private CA
- Pull-based certificate distribution over HTTPS, and deployment on Linux with systemd

The license is MIT. There are no mandatory cloud dependencies. CertPouch does not depend on external ACME providers and does not implement a full ACME client.

The Linux installer in release archives places only the executable and its management metadata. The uninstaller removes only an executable that matches the metadata, and keeps configuration, credentials, certificates, state, systemd units, and service accounts. See [Linux installation and removal](../linux-installation.en.md).

For examples, see the [QuickStart](../quickstart.en.md) and [manual distribution](../manual-distribution.en.md).

## Architecture

- The DNS inventory drives zone generation. In inventory mode it also drives source authorization for distribution.
- Certificates signed by the existing CA are verified and then saved in the publication store.
- Each host fetches certificates from the publication store over HTTPS.

```mermaid
flowchart LR
    Sheets["Google Sheets"] --> Fetch["dns fetch"]
    Fetch --> Cache["Verified inventory cache"]
    Cache --> Sync["dns sync"]
    CSV["CSV"] --> Sync
    Sync --> Apply["dns apply"]
    Apply --> NSD["NSD"]

    CA["Existing private CA"] --> Renew["cert renew (sign and verify)"]
    Renew --> Store["Certificate publication store"]
    Publish["cert publish (verify existing certificate)"] --> Store
    Store --> Server["HTTPS distribution server"]
    Cache -.->|source IP match in inventory mode| Server
    Server -->|"authenticated and authorized distribution"| Pull["certpouch pull on each host"]
    Pull --> Active["current at the destination"]
    Active --> Service["Consuming service (Keycloak and others)"]
```

## Package responsibilities

| Path | Responsibility |
| --- | --- |
| `cmd/certpouch` | CLI arguments, use case invocation, output and exit codes |
| `internal/config` | YAML loading and strict validation |
| `internal/server` | HTTPS startup, shutdown, routing |
| `internal/distribution` | Distribution contract, authentication and authorization |
| `internal/admin` | Read-only admin view (domain list) and viewer authentication |
| `internal/client` | Communication, inventory retrieval, synchronization control |
| `internal/pki` | Certificate validation, issuance and renewal decisions |
| `internal/storage` | Immutable generations and switching what is published |
| `internal/deployment` | Local placement, systemd actions, recovery |
| `internal/dns` | Inventory adapters, zone generation and activation |
| `internal/sheets` | Inventory retrieval through the Google Sheets API with service account authentication |
| `internal/update` | Checking GitHub Releases, verifying release archives, switching standalone Linux binaries and binaries and metadata managed by `install.sh` |
| `configs`, `docs`, `assets` | Configuration and systemd unit examples, documentation, brand assets |

Design principles:

- Prefer the standard library.
- Do not add a database, Kubernetes, a message broker, or an external orchestrator without a requirement.
- Keep packages small, cancel through context, and exit cleanly on SIGTERM/SIGINT.
- Avoid mutable global state and unnecessary goroutines.

## CLI contract

### Initial setup and updates

| Command | Behavior |
| --- | --- |
| `configure dns` | Generates DNS settings and optional Sheets fetch settings in a new directory from flags or prompts |
| `configure server` / `configure client` | Generates the initial server or client configuration in a new directory. `configure client --ca-sha256` fetches the trust CA from the distribution server by pin |
| `configure client-command` | On the distribution server, prints a `configure client` command that carries the CA pins |
| `update [--check]` | Checks the stable GitHub Release and, after verification, updates a standalone Linux binary or a binary installed with `install.sh`. For a managed installation it also updates the metadata SHA-256 and the uninstaller. `--check` only compares versions |

### Distribution and deployment

| Command | Behavior |
| --- | --- |
| `server --config PATH` | Validates the configuration and storage and starts HTTPS distribution. With an `admin` section, also starts the admin view on a separate listener |
| `server --check-config --config PATH` | Checks the configuration, TLS key pair, and publication store without listening |
| `pull --config PATH` | Authentication, retrieval of changes, validation, placement, reload, recovery on failure |
| `pull --dry-run --config PATH` | Shows planned updates |
| `pull --bootstrap --config PATH` | Places initial generations without running service actions |
| `status --config PATH` | Shows certificates, SANs, issuers, expiry, fingerprints, last synchronization, and deployment state |

### Certificates

| Command | Behavior |
| --- | --- |
| `cert publish --config PATH` | Verifies and publishes an issued certificate and private key |
| `cert renew --config PATH` | Issues, verifies, and publishes certificates with the renewal settings in `server.yaml` |
| `cert status --config PATH` | Checks the expiry and state of certificates in the publication store |

### DNS and synchronization

| Command | Behavior |
| --- | --- |
| `dns fetch --config PATH` | Fetches and validates the inventory from Sheets and updates the cache |
| `dns fetch --status --config PATH` | Checks the cache and the last success time offline |
| `dns sync --config PATH` | Generates zones from the inventory and prints a preview or a validated candidate |
| `dns diff --candidate PATH` | Compares with the current zones in `--zone-dir` or a `--baseline` candidate |
| `dns apply --candidate PATH --zone-dir PATH --nsd-config PATH` | Applies a validated candidate to NSD and confirms the served serials. Use `--initialize` in place of `--nsd-config` for the first managed snapshot |
| `pipeline --config PATH` | Fetches Sheets, updates the cache, and generates a validated DNS candidate |
| `pipeline --config PATH --apply CANDIDATE` | Applies an existing candidate to NSD |
| `pipeline --check --config PATH` | Checks the local Sheets fetch settings, directories, and NSD configuration and commands |
| `pipeline --once` / `pipeline --watch` | Runs the Sheets fetch, NSD activation, inventory commit, and certificate renewal, once or periodically |

### Runtime behavior

**Arguments and exit codes**

- Commands that read YAML take `--config PATH`. There is no implicit path search.
- Success returns 0, processing failures 1, and invalid arguments 2. Configuration errors return 1 or 2 depending on the command.
- Help requested with `--help`, `-h`, or `certpouch help [command]` goes to standard output and returns 0.
- Usage shown for missing or unknown commands or invalid arguments goes to standard error and returns 2.

**Pull and status**

- `status` looks only at local state. Corrupted or missing deployments give a non-zero exit.
- `pull --dry-run` authenticates and compares metadata. It does not download private keys, update files, run service actions, or update the synchronization time. It does not guarantee that a real deployment will succeed.
- Pull handles only the certificates listed in the configuration. Server-side assignments alone never create new destinations.
- Updates of several certificates for the same service are still processed per certificate. There is no transaction across all certificates.
- Concurrent Pulls are prevented by a local lock. If the lock cannot be taken, Pull exits non-zero.
- After a termination request, no new operation starts and Pull exits at a safe boundary. Recovery responsibilities after a switch follow the [deployment specification](04-certificate-deployment.en.md).

## Out of scope

The following are never allowed:

- Automatic generation of a root CA
- Distribution of the CA private key to clients
- Running arbitrary commands based on server responses

See `go.mod` for the minimum Go version, the module path, and the YAML library. Service deployment targets Linux/systemd. For the scope verified in isolated environments, see [verification and operations](06-verification-operations.en.md).
