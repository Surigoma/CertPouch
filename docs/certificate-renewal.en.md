# Certificate renewal with an existing private CA

[日本語](certificate-renewal.md)

`cert renew` issues certificates that do not exist yet and renews those that are close to expiry or have a SAN policy mismatch, using your existing CA. Verified new generations are registered in the distribution store. The issuance settings live in the `certificates` section of `server.yaml`.

## Choosing what to issue

| Setup | Targets | How the inventory is updated |
| --- | --- | --- |
| `certificates.targets` omitted | An independent certificate for each inventory name and alias | With `pipeline --once` or `pipeline --watch` |
| `certificates.targets` listed | Only the listed names | `dns fetch` and the fetch timer can be used too |

### Issue every inventory name

As in the [server configuration example](../configs/server.example.yaml), set the existing CA's certificate, private key, and intermediate chain in `certificates.issuer`, set `validity: "720h"` and `renew_before: "168h"`, and omit `certificates.targets`.

- Names removed from the inventory drop out of renewal, and out of retrieval at the distribution side's next reread (`distribution.refresh_interval`, default 5 seconds).
- Write the inventory cache through `pipeline --once` or `pipeline --watch`, which confirm NSD activation.
- Do not point `dns fetch` or a separate fetch timer at the same cache. They update only the inventory, so the distribution side could read a new inventory before DNS is activated.

### Fix the names

List the names in `certificates.targets`.

- Each entry can have `expected_dns_sans`, `validity`, and `renew_before`. Omitted durations use the shared values.
- Use `certificates.trust_ca_file` for the trusted roots.

## Run a renewal

Before running `cert renew`, complete the `distribution` settings as well as `certificates`. The command loads the distribution listen address, checks the TLS private key, and validates the configured clients and their credentials. `--dry-run` runs these configuration checks too. The distribution server can be stopped. See [server settings](SPEC/02-configuration.en.md#distribution).

```sh
certpouch cert renew --dry-run --config /etc/certpouch/server.yaml
certpouch cert renew --config /etc/certpouch/server.yaml
```

Preview output:

| Output | Condition |
| --- | --- |
| `issue` | Not issued yet |
| `renew` | Remaining validity is at most `renew_before`, or the current certificate fails only the configured SAN policy |
| `unchanged` | Anything else |

- The preview does not read the CA private key.
- Give durations in Go notation, such as `2160h`.

## CA key and chain

**What signs**

- An existing RSA CA certificate and its PEM private key.
- With an intermediate CA, set `certificates.issuer.chain_file` with the signing CA first, followed by any higher intermediates. Do not include the root CA.
- When the root CA signs directly, omit `chain_file`.

**Encrypted PEM CA keys**

- Install OpenSSL on Linux and set `certificates.issuer.passphrase_file` to a file with the passphrase on one line.
- The passphrase is passed to OpenSSL through a dedicated file descriptor, and the decrypted CA key exists only in process memory.
- External signers such as HSMs are not supported.

> [!WARNING]
> Do not leave the passphrase on disk as a plain-text file. Even at 0600, it is taken together with the CA key if root is compromised or a backup leaks. When running under systemd, pass an encrypted credential only to the units that issue.

**Passing it as an encrypted systemd credential**

1. Enter the passphrase without echoing it, then encrypt and store it.

   ```sh
   sudo systemd-ask-password -n "CA key passphrase:" \
     | sudo systemd-creds encrypt --name=issuer-passphrase - \
         /etc/credstore.encrypted/certpouch-issuer-passphrase
   ```

2. Pass it with a drop-in for the issuing unit (`certpouch-pipeline.service` or `certpouch-renew.service`).

   ```ini
   [Service]
   LoadCredentialEncrypted=issuer-passphrase:/etc/credstore.encrypted/certpouch-issuer-passphrase
   ```

3. Set `certificates.issuer.passphrase_file` in `server.yaml` to `/run/credentials/<unit name>/issuer-passphrase`.

- If the credential cannot be read, the unit stops with `243/CREDENTIALS` before the binary runs.
- On hosts without a TPM, systemd warns that `/var/lib/systemd/credential.secret` is on unencrypted media. The credential file is encrypted, but someone who takes the whole disk can decrypt it.
- The credential appears in `/run/credentials/` only while that unit runs. To run `cert renew` by hand, reproduce the same conditions with `systemd-run --property=LoadCredentialEncrypted=...`.

**Protecting the CA key**

- Keep the CA key outside the distribution store at 0600, readable only by the operating user that signs.
- Never give the distribution server access to the CA key.
- `ProtectHome=true` in the bundled units also hides `/root`. To use files under `/root`, such as the CA key or `certificates.trust_ca_file`, set `ProtectHome=tmpfs` and pass each needed file with `BindReadOnlyPaths=`. When you change paths in `server.yaml`, update the unit's allowances too.

> [!WARNING]
> With `pipeline --watch`, DNS synchronization continues and the unit stays `active` even if the issuance stage cannot read the configuration files. After changing `server.yaml` or the unit, check `journalctl -u certpouch-pipeline.service` for errors and monitor expiry with `cert status`.

- If the existing CA certificate's Basic Constraints extension is not `critical`, CertPouch, curl, and OpenSSL accept it, but implementations that verify strictly by default, such as Python 3.14, reject it. If such consumers exist, check the CA certificate's extensions.

## Issuance and publication behavior

- Each renewal generates a new RSA 2048-bit leaf private key and sets the DNS/IP SANs and the Server Authentication usage.
- A SAN mismatch triggers reissuance regardless of remaining validity. Failures in other checks, such as the key, issuer, or trust chain, are reported as errors. The existing generation is retained until the new generation has been validated and published.
- When issuing from the inventory with `certificates.targets` omitted, the SANs contain only the inventory FQDN.

> [!IMPORTANT]
> When migrating from existing certificates, check the SANs of the old certificates. If they include short names or IP addresses and consumers connect by those names or addresses, verification fails as soon as you switch to CertPouch's certificates.

- Issuance beyond the validity of the trust chain is refused.
- A new generation is published only after it passes verification.
- If another operation changes the published generation after renewal was decided, the renewal fails instead of overwriting that generation.
- Multiple certificates are processed in order. If one fails, the renewals that already succeeded remain.
- The distribution server rereads the store every `distribution.refresh_interval`, so the new generation becomes available at the next load.

## Scheduled renewal with systemd

For independent renewal, the [renewal service](../configs/systemd/certpouch-renew.service) and [timer](../configs/systemd/certpouch-renew.timer) run once a day. When `pipeline --watch` already handles renewal for the same configuration, use its built-in renewal schedule.

- Signing runs as root, and only root can read the CA key and passphrase.
- The distribution store is owned by the `certpouch` user. Issued and published files are saved with the store's owner.
- If you use a store other than the example's, change `ReadWritePaths` in the service.

Check the preview, the renewal, and its pickup by distribution by hand before installing the units.

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now certpouch-renew.timer
systemctl list-timers certpouch-renew.timer
```

- Check the results with `journalctl -u certpouch-renew.service`.
- To stop signing, stop the timer. If the service is running, wait for it to finish.

## Monitoring published certificate expiry

```sh
certpouch cert status --config /etc/certpouch/server.yaml --expires-within 168h
```

Prints the generation, validity, fingerprint, and state of the leaf certificates in the publication store as JSON. The threshold defaults to 30 days.

| Exit code | Condition |
| --- | --- |
| 0 | Everything is fine |
| 1 | At least one certificate expires within the period, is unpublished, expired, not yet valid, or could not be read or parsed |
| 2 | Invalid configuration |

This command does not contact the server or read private keys; it checks only the expiry of the published certificates on disk. Verify separately, through the distribution API and the clients' TLS checks, which generation is actually served over HTTPS and which certificate the services present.
