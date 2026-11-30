# Publishing certificates on the server

[日本語](server-publication.md)

This guide registers a leaf certificate and private key issued by your existing CA on a Linux distribution server with `cert publish`.

## Prerequisites

- Set the logical name and the SANs and issuer to verify in `certificates.targets` of the [server configuration](../configs/server.example.yaml).
- Set the `distribution` listen address, TLS paths, and any client access settings before running `cert publish`. The command validates them even when the distribution server is stopped.
- On a distribution server that does not hold the CA private key, omit `certificates.issuer.private_key_file`.
- If you used `configure server`, use the path of the generated `server.yaml` for `--config` below and in the unit's `ExecStart`. See [manual distribution](manual-distribution.en.md).

## Publish

```sh
certpouch cert publish --config /etc/certpouch/server.yaml \
  --name web.example.internal \
  --certificate /secure/drop/leaf.pem \
  --chain /secure/drop/intermediates.pem \
  --private-key /secure/drop/private-key.pem
```

**Chain**

- With intermediates, list them starting from the direct issuer. Do not include the root CA.
- For a certificate signed directly by the root CA, you can omit `--chain`.

**Protection**

- Make the source private key and the server's store accessible only to their owner.
- Never include the CA signing key.

**What publishing does**

1. Verifies the certificate and key, the SANs, the issuer, the validity period, and the chain.
2. Writes a new generation and switches `current`.
3. On success, prints the certificate name and the new generation ID.

If verification fails, the current generation stays. Older generations are kept, not deleted.

## Picking up publications

- The distribution server rereads the store every `distribution.refresh_interval` (default 5 seconds) and switches to the publication catalog that passes verification.
- If store verification fails, the server keeps the last verified publication catalog and logs the error. Inventory authorization can still update, and an invalid inventory stops inventory-mode authentication. `/api/v1/health` returns 503 during a store or inventory load failure.
- Changes to access control, trust CAs, or the server's own TLS key require a restart.

If an abnormal exit during publication leaves `.publish-lock` behind:

1. Make sure no publication is running.
2. Check where `current` points and which files were registered.
3. Remove the lock.

## Running the distribution server with systemd

The [server unit example](../configs/systemd/certpouch-server.service) uses `/usr/local/bin/certpouch` and `/etc/certpouch/server.yaml` and runs as a dedicated `certpouch` user and group.

**Prepare permissions**

- Create the service user and let it read the configuration and CAs.
- Make the server's TLS private key, the token hashes, and the 0700 certificate store accessible only to the dedicated user.
- When an administrator publishes, new directories and files are still created with the store's owner and group. If certificate directories were created earlier by another owner, make them match the store's owner first.

**Start**

1. Validate the configuration as the service user. This reads and verifies the configuration, the TLS certificate and key pair, and the published generations without opening the port.

   ```sh
   sudo -u certpouch certpouch server --check-config --config /etc/certpouch/server.yaml
   ```

2. Copy the unit to `/etc/systemd/system/` and start it.

   ```sh
   sudo systemctl daemon-reload
   sudo systemctl enable --now certpouch-server.service
   ```

3. Publish certificates separately with `cert publish` as shown above.

The unit restricts what the distribution server can write on the file system. The example uses an unprivileged port.

> [!WARNING]
> `ProtectHome=true` hides `/home` and `/root`. If the TLS certificate and key or the certificate store live under a home directory, the service fails right after start with `no such file or directory` and keeps restarting. To use paths under a home directory, set `ProtectHome=tmpfs` and expose only the needed files with `BindReadOnlyPaths=` (and writable directories with `BindPaths=` and `ReadWritePaths=`). If a directory listed in `ReadWritePaths=` does not exist, the service stops with `226/NAMESPACE` before the binary runs.

**Check before changing the unit**

Before you change the unit's protection settings, reproduce them with `systemd-run` and validate the configuration inside. This finds missing paths without stopping the service.

```sh
sudo systemd-run --quiet --wait --pipe --collect \
  --property=ProtectHome=tmpfs --property=ProtectSystem=strict \
  --property=BindReadOnlyPaths="/home/operator/certs/server.crt /home/operator/certs/server.key" \
  /usr/local/bin/certpouch server --check-config --config /etc/certpouch/server.yaml
```

**Operational notes**

- Files that `server.yaml` references directly, such as the certificate and key in `distribution.tls`, must be regular files. A symbolic link is rejected with `expected a regular file`.
- The distribution server reads its own TLS certificate at startup. Restart it after replacing the certificate.
- Right after a restart, HTTPS takes a moment to respond. Retry health checks for a few tens of seconds before treating them as failed.
- For client registration and authentication modes, see [distribution clients and authentication](distribution-clients.en.md).
