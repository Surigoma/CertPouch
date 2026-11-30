# Create the initial configuration with the CLI

[日本語](configure.md)

This guide explains how `certpouch configure` creates a validated initial configuration. For the flow from the first connection through routine DNS updates and certificate issuance and deployment, see [common scenarios](user-flows.en.md).

## Generated configuration

| Side | File | Format |
| --- | --- | --- |
| Server | A single `server.yaml` | The v2 format of the [server configuration example](../configs/server.example.yaml). `configure dns` and `configure server` also write this format |
| Client | `client.yaml` | [client.yaml example](../configs/client.example.yaml) |

The sections of `server.yaml`:

| Section | Contents |
| --- | --- |
| `inventory` | Where the inventory comes from |
| `dns` | Managed zones and NSD |
| `certificates` | The existing CA and the names to issue and distribute |
| `distribution` | HTTPS distribution and retrieval restrictions |
| `admin` | Optional read-only domain list on a separate HTTPS listener |

For every key, see the [configuration specification](SPEC/02-configuration.en.md).

Common behavior of `configure`:

- It writes the configuration to a new directory and never overwrites an existing directory or file.
- The generated YAML passes the strict decoder and each feature's validation. If that fails, the partially created directory is removed.
- Tokens are never printed.

Configurations that use the CertPouch v1 keys `server`, `storage`, `dns_inventory`, `google_sheets`, `zones`, `renewal`, `pipeline`, or `clients` are rejected. Rewrite them with the v2 keys named in the startup error.

## DNS and Sheets settings

At first you can review candidates with only the `inventory` and `dns` sections of `server.yaml`. Add sections from the [full example](../configs/server.example.yaml) as you reach each stage.

| Stage | Sections to edit | What to enter |
| --- | --- | --- |
| Fetch Sheets | `inventory` and `dns.zone` | Absolute cache path, forward zone name, default IPv4 prefix, sheet ID and ranges, absolute path of the read-only service account JSON |
| Review zone candidates | `dns.zones` | SOA, NS, and TTL of your current NSD. Do not write a serial |
| Activate in NSD | `dns.nsd` | Locations of candidates and managed generations, `nsd.conf`, the dedicated include, and the loopback address used to check the SOA |
| Issue and distribute certificates | `certificates` and `distribution` | Paths to the existing CA, shared validity and renewal timing, store location, HTTPS, and client authorization |

### Interactive mode

```sh
certpouch configure dns --interactive
```

1. Enter the output directory, cache, zone, default IPv4 prefix, and SOA primary in turn.
2. For the SOA mailbox and name servers, press Enter to accept the suggested defaults.
3. To fetch from Google Sheets, continue with the spreadsheet ID, the absolute path of the service account JSON, and the range.

You never type private keys or the contents of the service account JSON.

### Flags

For automation, everything can be given as flags.

```sh
certpouch configure dns \
  --out /etc/certpouch-dns \
  --cache /var/lib/dns-inventory/cache.json \
  --zone example.internal \
  --fallback-prefix 192.0.2 \
  --primary ns1.example.internal \
  --spreadsheet-id REPLACE_WITH_SPREADSHEET_ID \
  --service-account /etc/certpouch-sheets/service-account.json \
  --range "'Example inventory'!A2:G256"
```

| Flag | Default and notes |
| --- | --- |
| `--nameserver` | Repeatable. Defaults to the SOA primary |
| `--range` | Repeatable |
| `--mailbox` | Defaults to `hostmaster.<zone>` |
| `--ttl` | Defaults to 300 |

### Check the result

The only output is the server-side `server.yaml`. If you gave all three Sheets values, `inventory.sheets` is in the same file. The source, cache, and zone generation settings live in one file, so nothing has to be updated twice.

Create the cache's parent directory, make the service account JSON readable only by the fetching user, and pass the generated `server.yaml` to both commands. The flag example above writes it to `/etc/certpouch-dns/server.yaml`.

```sh
certpouch dns fetch --config /etc/certpouch-dns/server.yaml
certpouch dns sync --config /etc/certpouch-dns/server.yaml --dry-run
```

- `--dry-run` shows the forward and reverse candidates.
- After generation, separately compare the cache contents, static records, and existing SOA serials.
- Follow the [zone generation and activation guide](dns-sync.en.md) for the initial NSD registration and later updates.

### Serials

- Do not write the SOA serial in the configuration.
- A preview without a serial uses serial 1 and says so on standard error.
- Create the first candidate with `dns sync --serial N`.
- Once managed generations exist, `pipeline` continues from the serial of the generation being served.

## Distribution server and clients

The same entry point creates the initial configuration of a distribution server and one receiving host. `configure server` writes a `server.yaml` with a single name in `certificates.targets`. See [step 2 of manual distribution](manual-distribution.en.md#2-generate-the-initial-configuration-with-configure).

```sh
certpouch configure server --help
certpouch configure client --help
certpouch configure client-command --help
```

For an already running distribution server with `distribution.ca_endpoint: true`, `configure client-command` prints a client setup command with SHA-256 CA pins. The receiving host uses it to retrieve the trust bundle and configures issuer verification from the distributed chain. If the server's HTTPS certificate uses a different CA, supply that CA separately with `--server-ca`. For servers that require a client certificate via `distribution.tls.client_ca`, place the CA files locally and configure mTLS on the receiving host. See [adding a client with CA pins](manual-distribution.en.md#adding-a-client-with-ca-pins).

Names and issuers:

- To distribute a fixed name, write the DNS name in the server's `certificates.targets[].name` and the client's `certificates[].name`. That name becomes the expected DNS SAN.
- Set the shared direct issuer in the server's `certificates.issuer.certificate_file` and the client's `validation.issuer_certificate`.
- Configure aliases, IP SANs, or a different issuer only for the certificates that need them.
- Without `certificates.targets`, every name in the inventory is a target. See the [example](../configs/server.example.yaml).
