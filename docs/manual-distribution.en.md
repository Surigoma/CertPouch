# Distribute an existing certificate manually

[日本語](manual-distribution.md)

This guide delivers a certificate already issued by your existing CA to one Linux host, using an existing DNS inventory.

- Use separate machines for the distribution server and the receiving host. The server holds `server.yaml` and the receiving host holds `client.yaml`. See the [configuration command](configure.en.md).
- To start automated operation from Sheets, see the [QuickStart](quickstart.en.md).
- To install the binary on Linux, see the [installation guide](linux-installation.en.md).
- All domains, IP addresses, service names, and paths below are examples.

## 1. What you need

| Item | Source and location |
| --- | --- |
| CertPouch Linux binary | `/usr/local/bin/certpouch` on both hosts |
| TLS certificate and private key for the distribution server | On the distribution server. The SAN must match the name the receiving host connects to (for example `cert-server.example.internal`). Put a CA that trusts this certificate on the receiving host |
| Leaf certificate, private key, and any intermediates to distribute | From your existing issuance process. Store them where only the distribution server administrator can read them |
| Issuer certificate and trust CA of the distributed certificate | The issuer is the CA that signed the leaf directly. Put them on both hosts |
| Existing DNS inventory | A JSON cache of a Google Sheets fetch, or a CSV, on the distribution server. Make sure it has a record that matches the certificate's logical name |
| The service on the receiving host | The systemd unit that uses the certificate (for example `nginx.service`) |

The CA for the distribution server's own TLS and the CA that verifies the distributed certificates serve different purposes. If your environment uses the same CA for both, you can point both at the same bundle.

## 2. Generate the initial configuration with `configure`

`configure` replaces the token creation of step 3 and the YAML writing of steps 4 and 5. To configure everything by hand, go to step 3.

Prepare the CA files, the server's HTTPS certificate and key, and the inventory first. Give `--out` a new directory whose parent already exists.

1. On the receiving host, create the token and the client configuration.

   ```sh
   sudo certpouch configure client --out /etc/certpouch/client-init \
     --id web-server-01 --name web.example.internal \
     --url https://cert-server.example.internal:8443 \
     --server-ca /etc/ssl/certpouch/server-ca.crt \
     --trust-ca /etc/ssl/certpouch/issuers.pem \
     --issuer /etc/ssl/certpouch/intermediate.crt --unit nginx.service
   ```

   To add a client to an already running server using pinned CA retrieval, see [adding a client with CA pins](#adding-a-client-with-ca-pins).

2. Hand only the generated `client.token.sha256` to the distribution server administrator, over a secure channel.
3. On the distribution server, generate the configuration from the received hash and the inventory. For a JSON inventory cache, use `--cache` instead of `--csv`.

   ```sh
   sudo certpouch configure server --out /etc/certpouch/server-init \
     --id web-server-01 --name web.example.internal \
     --listen 192.0.2.20:8443 \
     --tls-cert /etc/certpouch/server.crt --tls-key /etc/certpouch/server.key \
     --trust-ca /etc/certpouch/issuers.pem --issuer /etc/certpouch/intermediate.crt \
     --token-hash /secure/drop/client.token.sha256 \
     --csv /var/lib/dns-inventory/export.csv \
     --zone example.internal --fallback-prefix 192.0.2
   ```

Results:

- The publication store is `/etc/certpouch/server-init/publications` and the destination is `/etc/certpouch/client-init/deployment`.
- In the examples below, read `/etc/certpouch/server.yaml` and `/etc/certpouch/client.yaml` as `server-init/server.yaml` and `client-init/client.yaml`. Use the same paths for `--config` in the systemd units.
- The DNS SAN defaults to the certificate name. If it differs, pass `--dns-san` to both commands.
- Generated directories are 0700, and the configuration and credentials are 0600. Existing output locations are never overwritten.
- The server's TLS private key, the CAs, and the inventory are not copied, so check the permissions of the files they point to.

Continue with [Prepare the service user and permissions](#prepare-the-service-user-and-permissions) in step 4. That section fixes the permissions of the generated files and installs the systemd unit.

## 3. Create client credentials manually

In Bash on a trusted administration machine, create a separate token for each client. The token is never printed.

```bash
set -euo pipefail
umask 077
credentials_dir=$(mktemp -d)
openssl rand 32 | openssl base64 -A | tr '/+' '_-' | tr -d '=' > "$credentials_dir/client.token"
sha256sum "$credentials_dir/client.token" | awk '{print $1}' > "$credentials_dir/web-server-01.sha256"
```

| File | Location | Readable by |
| --- | --- | --- |
| `client.token` | `/etc/certpouch/client.token` on the receiving host | The user that runs Pull |
| `web-server-01.sha256` | `/etc/certpouch/credentials/web-server-01.sha256` on the distribution server | The user that runs the distribution server |

Transfer both over a secure channel and set them to 0600. The distribution server holds only the hash.

## 4. Configure and start the distribution server

### Write server.yaml

For a server that only distributes, create `/etc/certpouch/server.yaml` with these four sections. For every key, see the [server configuration example](../configs/server.example.yaml).

```yaml
inventory:
  cache_file: "/var/lib/certpouch/inventory.json"
  fallback_prefix: "192.0.2"
dns:
  zone: "example.internal"
certificates:
  store_dir: "/var/lib/certpouch/certificates"
  trust_ca_file: "/etc/certpouch/issuers.pem"
  issuer:
    certificate_file: "/etc/certpouch/intermediate.crt"
  targets:
    - name: "web.example.internal"
distribution:
  listen: "192.0.2.20:8443"
  tls:
    certificate_file: "/etc/certpouch/tls/server.crt"
    private_key_file: "/etc/certpouch/tls/server.key"
  clients:
    - id: "web-server-01"
      enabled: true
      token_hash_file: "/etc/certpouch/credentials/web-server-01.sha256"
```

| YAML key | Value |
| --- | --- |
| `inventory.cache_file` | Absolute path of the inventory's JSON cache. For CSV, use `csv_files: ["/path/to/inventory.csv"]` instead |
| `inventory.fallback_prefix`, `dns.zone` | The IPv4 prefix used until the inventory sets one, and the zone name appended to inventory names. See the [inventory example](dns-inventory.en.md#inventory-example) |
| `certificates.store_dir`, `trust_ca_file` | Where published generations are stored, and the CA bundle that verifies the distributed certificates |
| `certificates.issuer.certificate_file` | The certificate of the issuer that signed the leaf directly. Do not set the CA private key |
| `certificates.targets[0].name` | The fully qualified inventory name (for example `web.example.internal`). Add `expected_dns_sans` only when the SANs differ from the name |
| `distribution.listen` | The server IP address and port reachable from the receiving host |
| `distribution.tls.certificate_file`, `private_key_file` | Absolute paths of the distribution server's own HTTPS certificate and private key |
| `distribution.clients[0].id`, `enabled`, `token_hash_file` | The client ID (for example `web-server-01`), `true`, and the absolute path of the hash placed in step 3 |

In inventory mode, the server compares the receiving host's source IP, as the server sees it, with the inventory IP of the certificate's logical name. To let another host fetch the certificate, register that host in the inventory and add it to `certificate_access_overrides`. See [exceptions](dns-inventory.en.md).

### Prepare the service user and permissions

Whichever way you configured the server, prepare the user that runs the distribution service. On Debian-based systems without a `certpouch` user, run:

```sh
sudo useradd --system --user-group --no-create-home --shell /usr/sbin/nologin certpouch
```

**If you configured the server by hand**, create the publication store at the path set as `certificates.store_dir`.

```sh
sudo install -d -m 0700 -o certpouch -g certpouch /var/lib/certpouch/certificates
```

**If you ran `configure server` as root**, use the generated publication store and set its owner and permissions:

```sh
sudo chgrp certpouch /etc/certpouch/server-init /etc/certpouch/server-init/server.yaml
sudo chmod 0750 /etc/certpouch/server-init
sudo chmod 0640 /etc/certpouch/server-init/server.yaml
sudo chown certpouch:certpouch /etc/certpouch/server-init/client.token.sha256 \
  /etc/certpouch/server-init/publications
```

In either case, check the following:

- Make `server.yaml` `root:certpouch` with mode 0640.
- Make the server's TLS private key and the token hash 0600 and readable by `certpouch`.
- Let only the administrator or synchronization user write the inventory. The distribution service needs read access.
- Check traverse permissions on the parent directories, not only the files.
- Copy the [distribution server unit](../configs/systemd/certpouch-server.service) to `/etc/systemd/system/`. If you used `configure server`, change `--config` in the unit's `ExecStart` to `/etc/certpouch/server-init/server.yaml`.

### Publish the certificate and start the server

```sh
sudo certpouch cert publish --config /etc/certpouch/server.yaml \
  --name web.example.internal \
  --certificate /secure/drop/leaf.pem \
  --chain /secure/drop/intermediates.pem \
  --private-key /secure/drop/private-key.pem
sudo -u certpouch certpouch server --check-config --config /etc/certpouch/server.yaml
sudo systemctl daemon-reload
sudo systemctl enable --now certpouch-server.service
```

On success, the certificate name and the generation ID are printed. Omit `--chain` if a trusted root CA issued the leaf directly.

## 5. Run the first Pull on the receiving host

If you used `configure client`, use the generated configuration and destination and continue with step 1 below. To configure by hand, copy the [client configuration example](../configs/client.example.yaml) to `/etc/certpouch/client.yaml` and set these values:

| YAML key | Value |
| --- | --- |
| `server.url`, `server.ca_file` | The distribution server's HTTPS URL and the CA that trusts its TLS certificate. The URL host name must match a SAN of the server certificate |
| `client.id`, `client.token_file` | The same client ID as on the server, and the absolute path of the token placed in step 3 |
| `validation.trust_ca_file` | The CA bundle that verifies the distributed certificates |
| `certificates[0].name`, `expected_dns_sans`, `issuer_certificate` | Values that match the server's distribution name, SANs, and direct issuer |
| `certificates[0].destination` | Absolute path of the destination. Create it in advance and let the Pull user write to it |
| `certificates[0].service.unit`, `action` | The systemd unit and `reload` or `restart`. Use `restart` if the service is stopped and should start after the first placement |

1. Before you change what the production service points to, check reachability and authorization from the receiving host.

   ```sh
   curl --fail --cacert /etc/ssl/certpouch/server-ca.crt \
     https://cert-server.example.internal:8443/api/v1/health
   sudo certpouch pull --dry-run --config /etc/certpouch/client.yaml
   ```

   `{"status":"ok"}` from health confirms the HTTPS connection. If the dry run shows the name, `install`, and a generation ID, token authentication and source authorization work too.

2. Back up the existing service configuration, then point the service's certificate and private key at `current/fullchain.pem` and `current/private-key.pem` under the destination. If the service runs as a different user from Pull, grant the group permissions it needs. See [destination permissions and rollback](client-deployment.en.md).
3. Run Pull and check the state.

   ```sh
   sudo certpouch pull --config /etc/certpouch/client.yaml
   sudo certpouch status --config /etc/certpouch/client.yaml
   ```

4. Check that status shows the certificate as `installed` with a `last_successful_sync`. Also connect to the service over TLS and check the certificate it serves.
5. Once a manual Pull works, continue with [scheduled runs](client-deployment.en.md#scheduled-runs).

### Adding a client with CA pins

Use this flow when the distribution server is already running and accepts HTTPS connections without a client certificate. If `distribution.tls.client_ca` is configured, supply the CA files locally and [configure mTLS on the receiving host](mtls.en.md#client-configuration). The pinned setup command cannot present a client certificate during CA retrieval.

Enable `distribution.ca_endpoint: true` in its `server.yaml` and restart the server if you changed the setting. On the distribution server, print the setup command using its actual configuration path.

```sh
certpouch configure client-command --config /etc/certpouch/server.yaml \
  --url https://cert-server.example.internal:8443 \
  --id web-server-02 --name web.example.internal --unit nginx.service \
  --out /etc/certpouch/client-init
```

Pass the printed command to the receiving host over a trusted channel and run it with `sudo`. `configure client` retrieves the CA bundle and keeps only the certificates matching the SHA-256 pins for verification of distributed certificates. It takes the issuer from the distributed chain. The fetched bundle also verifies the distribution server's HTTPS connection by default. If that connection uses a different CA, add `--server-ca` with the path to the HTTPS CA bundle on the receiving host. See the [CA retrieval specification](SPEC/03-distribution-api.en.md#ca-retrieval-and-initial-setup).

Send only the generated `client.token.sha256` to the distribution server administrator. Add the new ID, token hash file, and retrieval permissions to the existing server configuration, then validate it and restart the server. Follow the [client registration instructions](distribution-clients.en.md#registering-and-applying-changes) before running the first Pull. For the health check above, pass the generated `trust-ca.pem` to `curl --cacert`, or use the bundle you supplied with `--server-ca`.

## Everyday commands

These paths assume `configure server` and `configure client`. If you configured by hand, use your own YAML paths.

| Where and why | Command |
| --- | --- |
| Preview updates on the receiving host | `sudo certpouch pull --dry-run --config /etc/certpouch/client-init/client.yaml` |
| Apply updates on the receiving host | `sudo certpouch pull --config /etc/certpouch/client-init/client.yaml` |
| Check deployment state on the receiving host | `sudo certpouch status --config /etc/certpouch/client-init/client.yaml` |
| Validate the configuration before starting the distribution server | `sudo -u certpouch certpouch server --check-config --config /etc/certpouch/server-init/server.yaml` |
| Check published certificate expiry on the distribution server | `sudo -u certpouch certpouch cert status --config /etc/certpouch/server-init/server.yaml` |
| Preview zones on the DNS management host | `certpouch dns sync --dry-run --config /etc/certpouch/server.yaml` |

Publish certificates with `cert publish` from step 4. To apply to NSD, generate candidates from the [server configuration example](../configs/server.example.yaml) and follow the [validation, diff, and activation steps](dns-sync.en.md).

## Troubleshooting

| Symptom | Check first |
| --- | --- |
| Cannot reach health | The distribution server's listen address and port, the route, the server certificate SAN, and the client's TLS CA |
| Pull returns HTTP 401 | The client ID, the token and its hash, and whether the client is enabled. If you set an inventory expiry, also the fetch record |
| A configured certificate name is missing from the list | The name registered on the server, the IP the inventory resolves for that name, and the actual source IP the distribution server sees |
| The inventory file is rejected for its permissions | The permissions as seen from where CertPouch runs. Windows shares read from WSL look overly permissive, so copy the file to the Linux side and grant only the needed permissions to the user |
| Service activation failed | `status`, the unit journal, traverse permissions on the destination, and read permission on the private key. See [manual recovery](client-deployment.en.md#manual-recovery) |

Configure direct Sheets fetching, NSD management, and automatic CA renewal when you need them. See [Sheets fetch](sheets-fetch.en.md), [NSD management](dns-sync.en.md), and [CA renewal](certificate-renewal.en.md).
