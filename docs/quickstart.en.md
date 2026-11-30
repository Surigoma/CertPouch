# QuickStart

[日本語](quickstart.md)

Pick the path that matches your goal.

| Path | When to use it |
| --- | --- |
| [A. Start automated operation from Sheets](#a-start-automated-operation-from-sheets) | You want DNS and per-name certificates to follow whatever you register in Sheets |
| [B. Distribute an existing certificate manually](manual-distribution.en.md) | You want to deliver a certificate already issued by your CA to one host, using an existing inventory |

To install the binary on Linux, see the [installation guide](linux-installation.en.md). All domains, IP addresses, service names, and paths below are examples.

## A. Start automated operation from Sheets

First register one host in a test sheet and confirm that CertPouch can read it. Applying the result to DNS later requires a running NSD, an existing private CA, and an HTTPS certificate for the distribution API.

### A1. Create the spreadsheet

1. Create a new spreadsheet and rename the tab to `Servers`.
2. Copy the tab-separated example below and paste it into cell **A1**.
3. Check that `192.0.2` is in B2, `10` in C2, `web01` in D2, and `portal` in G2.

```text
Exclude	IPv4 first three octets	IPv4 last octet	Hostname	Note 1	Note 2	Aliases
	192.0.2	10	web01			portal
```

In this example, `192.0.2.10` maps to `web01.pvt.example.internal` and `portal.example.internal`.

- Leave column A empty, and mark only the rows you want to exclude.
- Columns E and F are free-form. Keep them even when they are empty; do not shift the columns.
- Put multiple aliases in the same column G cell, separated by commas.
- In production, replace the IP addresses and zone name with your own values. See the [inventory columns and example](dns-inventory.en.md#inventory-example).

If the browser URL is `https://docs.google.com/spreadsheets/d/SPREADSHEET_ID/edit#gid=0`, the part between `/d/` and the next `/` is the **spreadsheet ID**. The read range skips the header row and extends to the aliases in column G: `'Servers'!A2:G256`.

### A2. Enable the Google Sheets API and create a key

1. In the [Google Cloud Console](https://console.cloud.google.com/), create a project or select an existing one. Under "APIs & Services" → "Library", search for **Google Sheets API** and enable it. See [Google's guide to enabling APIs](https://developers.google.com/workspace/guides/enable-apis).
2. Under "IAM & Admin" → "Service Accounts" → "Create service account", create an account such as `certpouch-sheets`. Reading a sheet needs no IAM role such as Editor. Note the account's email address, which has the form `name@project-id.iam.gserviceaccount.com`. See [Google's guide to creating credentials](https://developers.google.com/workspace/guides/create-credentials).
3. Open the account, then choose "Keys" → "Add key" → "Create new key" and select **JSON**. The downloaded file is the credential you give to CertPouch. If an organization policy forbids key creation, ask your administrator. See [Google's guide to creating keys](https://docs.cloud.google.com/iam/docs/keys-create-delete).
4. Back in Sheets, open "Share" and add the email address you noted as a **Viewer**. "General access" can stay "Restricted". See [Google's sharing guide](https://support.google.com/drive/answer/7166529).

You need only the service account's JSON key. An API key, an OAuth client ID, and domain-wide delegation are not needed.

### A3. Place the JSON on Linux and try reading Sheets

The JSON contains a private key. Do not put it in Git, chat, or shared folders; transfer it to Linux over a secure channel. The example below matches the bundled unit, which runs the synchronization process as root. Replace `/path/to/downloaded-key.json` with the real path.

```sh
sudo install -d -m 0700 /etc/certpouch/secrets
sudo install -m 0600 -o root -g root /path/to/downloaded-key.json /etc/certpouch/secrets/sheets.json
sudo install -d -m 0750 /var/lib/certpouch
```

Copy the [automated operation example](../configs/server.example.yaml) to `/etc/certpouch/server.yaml`. Start with only `inventory` and `dns`; add `certificates` and `distribution` in the next step. Edit the Sheets settings as follows. Specify the other tabs in the example only if you actually use them.

```yaml
inventory:
  cache_file: "/var/lib/certpouch/inventory.json"
  fallback_prefix: "192.0.2"
  poll_interval: "3m"
  sheets:
    spreadsheet_id: "REPLACE_WITH_SPREADSHEET_ID"
    ranges:
      - "'Servers'!A2:G256"
    credentials_file: "/etc/certpouch/secrets/sheets.json"
```

To try the sample row, set `dns.zone` to `example.internal` and run the following. Nothing in the live zones changes at this stage. Even without a serial in the configuration, the preview shows serial 1.

```sh
sudo certpouch dns fetch --config /etc/certpouch/server.yaml
sudo certpouch dns sync --dry-run --config /etc/certpouch/server.yaml
```

- The first command shows the number of hosts, and the second shows the forward and reverse candidates.
- If fetching fails, check in order: the project where you enabled the API, sharing with the service account, the ID, the tab name, and the JSON path and permissions.
- To use several tabs, add a line to `ranges`, such as `"'Containers'!A2:G128"`.

### A4. Apply to NSD and distribute certificates

#### Certificate and CA cheat sheet

CertPouch handles two families of certificates: **the one used for HTTPS connections to the distribution API**, and **the ones used by the receiving web services**.

| File | Purpose | Where it is configured |
| --- | --- | --- |
| HTTPS certificate and private key of the distribution API (for example `server.pem`, `server.key`) | Presented by the CertPouch distribution server. The SAN must match the host name in the clients' `server.url` | `distribution.tls.certificate_file` and `private_key_file` in `server.yaml` |
| CA certificate that trusts the distribution API (for example `server-ca.crt`) | Lets clients verify the distribution API they connect to | `server.ca_file` in `client.yaml` |
| Direct issuing CA certificate and CA private key (for example `issuer.pem`, `issuer.key`) | Signs the per-name certificates with your existing CA. Clients use only the CA certificate, to verify the direct issuer of each delivered certificate | `certificates.issuer.certificate_file` and `private_key_file` in `server.yaml`. Also set the CA certificate alone as `validation.issuer_certificate` in `client.yaml` |
| CA bundle that trusts the distributed certificates (for example `roots.pem`) | Verifies, at issuance and at pull time, that each service certificate chains up to a trusted CA | `certificates.trust_ca_file` in `server.yaml`, `validation.trust_ca_file` in `client.yaml` |
| Intermediate chain attached at issuance (for example `chain.pem`) | If the signing CA is an intermediate, list it first, followed by any higher intermediates. Do not include the root CA. Omit it when the root CA signs directly | `certificates.issuer.chain_file` in `server.yaml` |
| Service certificates and private keys | Issued by CertPouch for each inventory name and used by the services that pull them | Select them with `certificates[].name` in `client.yaml`. Point the service at `current/fullchain.pem` and `current/private-key.pem` under the destination |

- If the distribution API is `cert-server.example.internal` and the service is `portal.example.internal`, the first is where clients connect and the second is the certificate name they fetch.
- If the same CA signs both, the trust bundle can be shared.
- Keep the **CA private key only on the server that synchronizes and issues**.
- The Sheets JSON key from A3 is a separate credential for accessing Google Sheets.

#### Steps

1. Fill in `dns.nsd`, `certificates`, and `distribution` in the example with real values, and prepare the [dedicated NSD include and directories](dns-sync.en.md).
   - If you set `certificates.issuer` without `certificates.targets`, every name in the inventory is issued. In that case `dns fetch` is unavailable, so that the cache is never updated before NSD activation. Use `pipeline` for all later fetches.
2. Before the first synchronization, prepare the distribution service user and the publication store. With the bundled units, create the `certpouch` user and group and make the directory set as `certificates.store_dir` owned by them with mode 0700. On a fresh Debian-based host using the example paths:

   ```sh
   sudo useradd --system --user-group --no-create-home --shell /usr/sbin/nologin certpouch
   sudo install -d -m 0700 -o certpouch -g certpouch /var/lib/certpouch/certificates
   ```

   - Keep the cache created in A3 owned by the synchronization user and grant the distribution group read access. For the bundled units and example paths, set `/var/lib/certpouch` to `root:certpouch` with mode 0750 and `/var/lib/certpouch/inventory.json` to `root:certpouch` with mode 0640. The next successful synchronization writes the fetch record with the same group and mode as the cache.
   - If you keep the example's token authentication, [generate a token and its SHA-256 hash](manual-distribution.en.md#3-create-client-credentials-manually) before the first synchronization. For the example client `web-server-01`, place only the hash at `/etc/certpouch/tokens/web-server-01.sha256` on the distribution host, owned by `certpouch` with mode 0600. Save the token at `/etc/certpouch/client.token` on the receiving host, readable only by the Pull user. Keep `client.id` in `client.yaml` the same as `distribution.clients[].id`.
   - Let the distribution user read `server.yaml`, the TLS key, the token hashes, and the verification CAs. Only the synchronization user should be able to read the signing CA's private key and the Sheets JSON key. See [distribution server permissions](server-publication.en.md#running-the-distribution-server-with-systemd).
3. As the user that runs the synchronization service, check the local Sheets and NSD prerequisites, run the first synchronization, and confirm NSD activation and certificate issuance. `pipeline --check` checks these local prerequisites. The first synchronization also validates the issuance and distribution settings. This example runs as root, like the bundled synchronization unit.

   ```sh
   sudo certpouch pipeline --check --config /etc/certpouch/server.yaml
   sudo certpouch pipeline --once --config /etc/certpouch/server.yaml
   ```

4. After the first synchronization succeeds, copy the [synchronization unit](../configs/systemd/certpouch-pipeline.service) and the [distribution unit](../configs/systemd/certpouch-server.service) to `/etc/systemd/system/`. Validate the configuration and the publication store as the distribution user, then start them.

   ```sh
   sudo -u certpouch certpouch server --check-config --config /etc/certpouch/server.yaml
   sudo systemctl daemon-reload
   sudo systemctl enable --now certpouch-pipeline.service certpouch-server.service
   ```

5. On the receiving host, set up the [client.yaml example](../configs/client.example.yaml) with the matching authentication mode and the certificate names to install. Preview with `certpouch pull --dry-run --config /etc/certpouch/client.yaml`, then follow the [client deployment guide](client-deployment.en.md) for the first Pull and scheduled runs.

From now on, add and change hosts in Sheets. Check issuance on the server with `certpouch cert status --config /etc/certpouch/server.yaml`.

## Next steps

- [Distribute an existing certificate manually](manual-distribution.en.md) covers delivering one certificate by hand, everyday commands, and troubleshooting.
- For permissions on the receiving host, rollback, and scheduled runs, see [certificate deployment on Linux](client-deployment.en.md).
- For details on fetching Sheets, managing NSD, and CA renewal, see [Sheets fetch](sheets-fetch.en.md), [NSD management](dns-sync.en.md), and [CA renewal](certificate-renewal.en.md).
