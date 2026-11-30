# CertPouch

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/logo-dark.svg">
  <img src="assets/logo-light.svg" width="300" alt="CertPouch">
</picture>

[日本語](README.ja.md)

**Private certificates, delivered simply.**

CertPouch is a self-hosted tool for private DNS, private PKI, and pull-based certificate distribution. It is a single Go binary that works with your existing private CA.

> **Project status:** Certificate distribution, NSD zone management, and renewal with an existing private CA are implemented. Deployment targets Linux with systemd. Before you switch an existing environment over, run the checks in the [release and acceptance guide](docs/release-and-acceptance.en.md).

## How it works

1. Register host names, IP addresses, and optional aliases in Google Sheets. `pipeline --watch` polls the sheet, confirms DNS activation in NSD, and updates the inventory cache. With an existing CA and no fixed targets, CertPouch issues and renews a separate certificate and private key for each host name and alias. You can also publish a certificate you already have.
2. The distribution server refreshes its publication catalog periodically. Receiving hosts pull their configured names over HTTPS. Authentication defaults to a token, with mutual TLS and direct source IP also available. In inventory mode, the default retrieval rule matches the direct source IP to the inventory IP for the requested name.
3. The pull client validates the bundle and switches to the new generation. If the service action fails, it rolls back when a previous generation is available.

See [automated DNS synchronization](docs/dns-sync.en.md#automated-operation-from-sheets) and [distribution authentication](docs/distribution-clients.en.md).

## Getting started

1. Install the binary. Linux releases include scripts that install or remove it while keeping operational data. Use `certpouch update --check` to check for a newer stable release. See [Linux installation and removal](docs/linux-installation.en.md).
2. Choose automated Sheets synchronization or manual distribution of an existing certificate. Follow the configuration steps for your chosen workflow in the [first deployment walkthrough](docs/quickstart.en.md).

### Configuration files

Use the configuration for the role you are setting up. The file names below are conventions. For commands that take `--config`, pass the path to the server or client configuration.

| File | Where and when it is used | Example |
| --- | --- | --- |
| `server.yaml` | On hosts that manage DNS, issue or publish certificates, or serve the distribution API. Include the sections needed for the tasks you run. The optional `admin` section enables a separate HTTPS domain list. | [server.example.yaml](configs/server.example.yaml) |
| `client.yaml` | On each host that pulls certificates. Configure the server URL, authentication, certificate validation, and local destinations. Both `pull` and `status` read this file. | [client.example.yaml](configs/client.example.yaml) |
| `revocations.yaml` | On the distribution server if you enable live revocation. Reference it with `distribution.revocation_file` in `server.yaml`. | [revocations.example.yaml](configs/revocations.example.yaml) |

Both `cert publish` and `cert renew` also validate the `distribution` settings, including the listen address, TLS key path and file, and configured client credentials. These commands can run while the distribution server is stopped.

For a DNS-only preview from Sheets, start with the `inventory` and `dns` sections of `server.yaml`. Pass that file to `dns fetch` and `dns sync --dry-run`. The standalone `dns diff` and `dns apply` commands take paths to the relevant snapshots and, when applying to NSD, its configuration.

Keep credentials, certificates, and private keys in separate files. The files you reference depend on the task and authentication mode. With token authentication, the receiving host reads the token and the distribution server reads its SHA-256 hash. See the [configuration guide](docs/configure.en.md) and [authentication options](docs/distribution-clients.en.md).

## Features

| Feature | Guides |
| --- | --- |
| Publish existing certificates and deploy them over HTTPS with per-client authentication, per-certificate source IP control, and rollback | [Server setup](docs/server-publication.en.md) · [Client deployment](docs/client-deployment.en.md) |
| Generate NSD forward and IPv4 reverse zones from the inventory, review the differences, and apply validated snapshots | [DNS deployment](docs/dns-sync.en.md) |
| Issue and renew certificates with an existing private CA, optionally on a systemd timer | [Certificate renewal](docs/certificate-renewal.en.md) |
| Require mutual TLS and reload client revocations at runtime | [Mutual TLS](docs/mtls.en.md) · [Client revocation](docs/client-revocation.en.md) |
| View inventory names, their DNS state against the managed generation, and certificate expiry on a read-only page | [Admin domain list](docs/SPEC/09-admin-view.en.md) |

## CLI

### Everyday commands

| Command | Purpose |
| --- | --- |
| `certpouch configure dns` | Generate DNS and Sheets-fetch configuration interactively or from flags |
| `certpouch configure server` / `certpouch configure client` | Generate the initial distribution configuration |
| `certpouch configure client-command` | Print a client setup command that fetches the CA by its SHA-256 pin |
| `certpouch pipeline --once` / `--watch` | Synchronize Sheets, NSD, and certificates once or periodically |
| `certpouch server` | Start the HTTPS distribution server |
| `certpouch pull` | Fetch and deploy certificate updates |
| `certpouch pull --dry-run` | Preview pending updates |
| `certpouch pull --bootstrap` | Place first certificates before a container or service starts |
| `certpouch status` | Inspect local certificates and deployment status |

### Manual operations and diagnostics

| Command | Purpose |
| --- | --- |
| `certpouch update [--check]` | Update a supported Linux installation or check for a newer stable release |
| `certpouch cert publish` | Register an existing certificate as a new distribution generation |
| `certpouch cert renew` | Issue or renew configured certificates with an existing private CA |
| `certpouch cert status` | Check the expiry and local state of published certificates |
| `certpouch dns fetch` | Refresh the inventory snapshot from Google Sheets |
| `certpouch dns sync --dry-run` | Preview NSD zone files from the inventory snapshot |
| `certpouch dns diff` | Compare a candidate with the active or baseline snapshot |
| `certpouch dns apply` | Activate a validated snapshot on a managed NSD server |

Configure server-side synchronization in `server.yaml` and certificate retrieval on each receiving host in `client.yaml`. See [DNS zone generation and activation](docs/dns-sync.en.md), [publishing certificates](docs/server-publication.en.md), and [certificate renewal](docs/certificate-renewal.en.md).

## Disclaimer

CertPouch is provided **as is, without warranty of any kind**, and you use it **at your own risk**. It manages DNS records, private keys, and certificates, and restarts services, so a misconfiguration or a bug can cause outages, certificate errors, or exposure of key material. The authors and contributors accept no liability for any damage, data loss, downtime, or security incident that results from using it, as stated in the [MIT License](LICENSE).

Before you use it in production, test it in an isolated environment, keep backups of your zones, keys, and service configuration, and follow the [release and acceptance guide](docs/release-and-acceptance.en.md).

## Documentation and license

- [Documentation site](https://surigoma.github.io/CertPouch/en/) (also available in [Japanese](https://surigoma.github.io/CertPouch/))
- [Current implementation specification](SPEC.md)
- [Detailed specifications](docs/SPEC/README.en.md)
- [Build, test, and package with Task](docs/release-and-acceptance.en.md#release-candidates)
- [DNS inventory example](docs/dns-inventory.en.md#inventory-example)
- [Mutual TLS configuration](docs/mtls.en.md)
- [MIT License](LICENSE)
