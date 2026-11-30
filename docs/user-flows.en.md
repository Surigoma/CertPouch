# Common scenarios

[日本語](user-flows.md)

This example manages `example.internal` on Linux and delivers the certificate for `web01.example.internal` to one host.

- Server configuration: `/etc/certpouch/server.yaml`
- Receiving host configuration: `/etc/certpouch/client.yaml`

Replace the paths, names, and sheet ranges with your own.

| Scenario | Where to run it |
| --- | --- |
| [1. Connect to Sheets and preview DNS candidates](#1-connect-to-sheets-and-preview-dns-candidates) | Server |
| [2. Update the inventory and apply it to NSD](#2-update-the-inventory-and-apply-it-to-nsd) | Server |
| [3. Issue and publish a certificate with the existing CA](#3-issue-and-publish-a-certificate-with-the-existing-ca) | Server |
| [4. Deploy the certificate on the receiving host](#4-deploy-the-certificate-on-the-receiving-host) | Receiving host |

## 1. Connect to Sheets and preview DNS candidates

**Preparation**

- Share the sheet with a read-only service account and make the JSON readable only by the fetching user.
- Create the cache's parent directory.
- Put `192.0.2` in column B, `10` in column C, `web01` in column D, and `web01` in column G (aliases) as well. This generates A records for `web01.pvt.example.internal` and `web01.example.internal`. See the [inventory example](dns-inventory.en.md#inventory-example).

**Run**

This example writes the initial configuration to a new directory. If you already have a configuration, add the same settings to `inventory` and `dns` in your existing `server.yaml`.

```sh
certpouch configure dns --out /etc/certpouch \
  --cache /var/lib/certpouch/inventory.json \
  --zone example.internal --fallback-prefix 192.0.2 \
  --primary ns1.example.net \
  --spreadsheet-id REPLACE_WITH_SPREADSHEET_ID \
  --service-account /etc/certpouch-secrets/service-account.json \
  --range "'DNS'!A2:G256"
certpouch dns fetch --config /etc/certpouch/server.yaml
certpouch dns sync --config /etc/certpouch/server.yaml --dry-run
```

**Expected result:** The forward and reverse candidates are shown. When migrating from an existing NSD, compare the current records, SOA, NS, and TTL with the candidates before you continue with the [initial registration](dns-sync.en.md#applying-to-nsd).

## 2. Update the inventory and apply it to NSD

**Prerequisites**

- The initial NSD registration is done and NSD serves the managed generation.
- Use this manual flow only when `certificates.targets` fixes the names, or when no certificates are issued. When every inventory name is issued, use `pipeline --once` or `--watch`.

**Preparation**

Set the following in `dns.nsd` and create the candidate directory in advance. Remove any fixed `dns.zones.serial` and `dns.zones.previous_serials`, so that the serial continues from the managed generation.

```yaml
# Add under dns in server.yaml
  nsd:
    stage_dir: "/var/lib/certpouch/dns-staging"
    zone_dir: "/var/lib/certpouch/nsd-zones"
    config_file: "/etc/nsd/nsd.conf"
    dns_address: "127.0.0.1:53"
```

**Run**

1. After editing Sheets, run `certpouch pipeline --config /etc/certpouch/server.yaml` and note the candidate path it prints.
2. Replace `candidate` with the real path and review the differences.

   ```sh
   candidate=/var/lib/certpouch/dns-staging/certpouch-zones-12345
   certpouch dns diff --zone-dir /var/lib/certpouch/nsd-zones --candidate "$candidate"
   ```

3. If the differences are what you intended, apply the same candidate.

   ```sh
   certpouch pipeline --config /etc/certpouch/server.yaml --apply "$candidate"
   ```

Activation is confirmed by the SOA serial that NSD returns. IP changes and removals are applied too, so always review the differences first. See [activation and rollback](dns-sync.en.md).

## 3. Issue and publish a certificate with the existing CA

Complete the `distribution` settings before running the issuance commands below, including the preview. See [renewal prerequisites](certificate-renewal.en.md#run-a-renewal).

**Configuration**

Set the following in the `certificates` section of the [server configuration example](../configs/server.example.yaml):

- `issuer`: the direct issuer's certificate, private key, and intermediate chain
- `validity` and `renew_before`
- To fix the name, `targets` with `name: web01.example.internal`. Without `targets`, every inventory name is a target.

Normally the expected DNS SAN follows from the certificate name. If you need extra SANs, list the full expected set. Authorize retrieval with client authentication and source authorization. Keep the CA private key where only the issuing user can read it. See [CA renewal settings](certificate-renewal.en.md) and [distribution authorization](dns-inventory.en.md).

**Run**

1. Preview the targets.

   ```sh
   certpouch cert renew --config /etc/certpouch/server.yaml --dry-run
   ```

   | Output | Meaning |
   | --- | --- |
   | `issue` | New issuance |
   | `renew` | Due for renewal |
   | `unchanged` | Still usable |

2. If the targets are right, run it and check the published certificates.

   ```sh
   certpouch cert renew --config /etc/certpouch/server.yaml
   certpouch cert status --config /etc/certpouch/server.yaml
   ```

## 4. Deploy the certificate on the receiving host

**Configuration**

Set the following in the [client configuration example](../configs/client.example.yaml). The certificate name must match the name the server publishes.

- The distribution server's HTTPS URL and TLS CA
- The client ID and token file
- The trust CA and direct issuer of the distributed certificate
- The certificate name, destination, and service to activate

**Run**

1. Preview the plan.

   ```sh
   certpouch pull --config /etc/certpouch/client.yaml --dry-run
   ```

   | Output | Meaning |
   | --- | --- |
   | `install` | First placement |
   | `update` | Update to a new generation |
   | `unchanged` | Same generation |

2. If the plan is as expected, deploy and check the state.

   ```sh
   certpouch pull --config /etc/certpouch/client.yaml
   certpouch status --config /etc/certpouch/client.yaml
   ```

`status` shows the deployed generation and the last synchronization. For permissions to activate the service and recovery after failures, see the [client deployment guide](client-deployment.en.md).
