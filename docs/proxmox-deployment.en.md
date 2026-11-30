# Certificate deployment on Proxmox VE

[日本語](proxmox-deployment.md)

This guide runs CertPouch Pull on a Proxmox VE node and keeps the certificate of the web UI and API (`pveproxy`, port 8006) up to date automatically. The domains and addresses in the examples are documentation values.

> [!NOTE]
> This guide combines the official Proxmox VE command (`pvenode cert`) with activation through CertPouch's `command`. It has not yet been tested end to end on real Proxmox VE hardware. Try it on a test node first.

## How it works

- Proxmox VE reads a node's custom certificate from `/etc/pve/local/pveproxy-ssl.pem` and `pveproxy-ssl.key`.
- `/etc/pve` is the cluster file system (pmxcfs), where symbolic links, owners, and permissions cannot be set freely. The CertPouch destination (`versions/` and `current`) cannot live there, so use `/etc/certpouch/certificates/`.
- After placement, `pvenode cert set` registers the certificate and key in pmxcfs and restarts `pveproxy`. CertPouch compares the served certificate over TLS; if it does not match, it runs the same command with the previous generation to roll back.

```text
distribution server --HTTPS--> certpouch pull --> /etc/certpouch/certificates/<name>/current/
                                                   |
                                                   +--> pvenode cert set ... --restart 1
                                                          --> /etc/pve/local/pveproxy-ssl.{pem,key}
```

## Prerequisites

| Item | Requirement |
| --- | --- |
| Name | The node's FQDN (for example `pve01.example.internal`) is in the inventory and CertPouch issues its certificate |
| Authorization | No registration is needed if the distribution server uses `distribution.auth: ip` in inventory mode. Otherwise register the node in `distribution.clients`. See [distribution clients and authentication](distribution-clients.en.md) |
| Network | The node reaches the distribution server's listener (for example `192.0.2.53:8443`) over HTTPS |
| User | root, which can run `pvenode` |

> [!IMPORTANT]
> Certificates issued from the inventory carry only the FQDN as SAN. If you open the web UI by IP address or short name, such as `https://192.0.2.21:8006`, the browser warns after the switch. Open it by FQDN.

> [!WARNING]
> If ACME (Let's Encrypt or others) is configured on the node, Proxmox VE's automatic renewal overwrites the CertPouch certificate. Remove the ACME settings under "Node → System → Certificates" in the web UI first.

## 1. Install

Check the release archive against `SHA256SUMS`, extract it, and install it with the bundled installer. See [Linux installation](linux-installation.en.md).

```sh
sha256sum -c --ignore-missing SHA256SUMS
tar -xzf certpouch-linux-amd64.tar.gz
cd certpouch-linux-amd64
./install.sh
```

The Proxmox VE shell normally runs as root, so `sudo` is not needed. Use the same installer for later updates.

## 2. Place the configuration

Place the distribution server's TLS CA and the CA that verifies the certificates.

```sh
install -d -m 0755 /etc/certpouch/ca
install -m 0644 RootCA.crt /etc/certpouch/ca/RootCA.crt
install -m 0644 InterCA.crt /etc/certpouch/ca/InterCA.crt
install -d -m 0700 /var/lib/certpouch/client
install -d -m 0750 /etc/certpouch/certificates/pve01.example.internal
```

Create `/etc/certpouch/client.yaml` with mode 0600.

```yaml
server:
  url: "https://cert-server.example.internal:8443"
  ca_file: "/etc/certpouch/ca/RootCA.crt"
client:
  auth: ip
  state_dir: "/var/lib/certpouch/client"
validation:
  trust_ca_file: "/etc/certpouch/ca/RootCA.crt"
  issuer_certificate: "/etc/certpouch/ca/InterCA.crt"
certificates:
  - name: "pve01.example.internal"
    destination: "/etc/certpouch/certificates/pve01.example.internal"
    expected_dns_sans: ["pve01.example.internal"]
    expected_ip_sans: []
    owner: "root"
    group: "root"
    certificate_mode: "0644"
    private_key_mode: "0600"
    command:
      args:
        - "/usr/bin/pvenode"
        - "cert"
        - "set"
        - "/etc/certpouch/certificates/pve01.example.internal/current/fullchain.pem"
        - "/etc/certpouch/certificates/pve01.example.internal/current/private-key.pem"
        - "--force"
        - "1"
        - "--restart"
        - "1"
      timeout: "2m"
      verify_tls:
        address: "127.0.0.1:8006"
        server_name: "pve01.example.internal"
        timeout: "60s"
```

```sh
chmod 0600 /etc/certpouch/client.yaml
```

- With a token-mode distribution server, add `client.id` and `token_file` and remove `auth: ip`.
- `--force 1` is required to overwrite an existing custom certificate.
- `--restart 1` restarts `pveproxy`. The web UI and API connections drop for a few seconds during the restart.
- The command runs without a shell, so write every path as an absolute path.

## 3. First placement

1. Check the current certificate and back up any custom certificate. If only the default self-signed certificate (`pve-ssl.pem`) is in use, no backup is needed.

   ```sh
   pvenode cert info
   if [ -e /etc/pve/local/pveproxy-ssl.pem ] || [ -e /etc/pve/local/pveproxy-ssl.key ]; then
     install -d -m 0700 /root/pveproxy-ssl.before-certpouch &&
       cp -p /etc/pve/local/pveproxy-ssl.pem /etc/pve/local/pveproxy-ssl.key \
         /root/pveproxy-ssl.before-certpouch/
   fi
   ```

   If the backup command fails, resolve the error before continuing.

2. Check that retrieval works. When it shows `install`, you are ready.

   ```sh
   certpouch pull --dry-run --config /etc/certpouch/client.yaml
   ```

3. Deploy. After placing the certificate, Pull runs `pvenode cert set`, restarts `pveproxy`, and compares the TLS certificate.

   ```sh
   certpouch pull --config /etc/certpouch/client.yaml
   ```

4. From another machine, open the web UI by FQDN and check the certificate.

   ```sh
   openssl s_client -connect pve01.example.internal:8006 \
     -servername pve01.example.internal -verify_hostname pve01.example.internal \
     -verify_return_error -CAfile RootCA.crt </dev/null
   ```

If the first placement fails, there is no previous generation to roll back to. CertPouch removes `current` and exits. Restore the Proxmox VE certificate in one of these ways:

- Delete the custom certificate and go back to the default self-signed one

  ```sh
  pvenode cert delete
  systemctl restart pveproxy
  ```

- Restore the backed-up custom certificate

  ```sh
  pvenode cert set /root/pveproxy-ssl.before-certpouch/pveproxy-ssl.pem \
    /root/pveproxy-ssl.before-certpouch/pveproxy-ssl.key --force 1 --restart 1
  ```

## 4. Scheduled runs

Copy the [service example](../configs/systemd/certpouch-pull.service) and the [timer example](../configs/systemd/certpouch-pull.timer) to `/etc/systemd/system/`.

```sh
systemctl daemon-reload
systemctl enable --now certpouch-pull.timer
systemctl list-timers certpouch-pull.timer
```

- It runs hourly with a random delay of up to 5 minutes. Without changes it ends with `unchanged` and does not restart `pveproxy`.
- Check results with `journalctl -u certpouch-pull.service` and `certpouch status --config /etc/certpouch/client.yaml`.

## Clusters

- Certificates are per node. Give each node its own `client.yaml` and timer, and place only the certificate for its own FQDN.
- `pvenode cert set` updates only `/etc/pve/nodes/<node name>/` of the node where it runs. Other nodes' certificates are not affected.
- pmxcfs content is shared within the cluster, so the private key is readable from every node in the cluster. This is the same as Proxmox VE's standard custom certificates.

## Checks and caveats

- The SPICE console's `spiceproxy` uses the same certificate. If you use SPICE, check whether `systemctl restart spiceproxy` is also needed after an update. CertPouch accepts only one `command`.
- If `pvenode cert set` fails, CertPouch treats it as an activation failure, rolls back to the previous generation, and runs the same command again. If the second run also fails, restore manually as described above.
- Proxmox Backup Server uses a different certificate location and command, so it is out of scope for this guide.
- [Proxmox VE certificate management (official)](https://pve.proxmox.com/wiki/Certificate_Management)
