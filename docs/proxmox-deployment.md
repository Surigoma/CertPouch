# Proxmox VEへの証明書配置

[English](proxmox-deployment.en.md)

Proxmox VEのノードでCertPouchのPullを動かし、Web UIとAPI（`pveproxy`、ポート8006）の証明書を自動で更新する手順です。例のドメインとアドレスは文書用の値です。

> [!NOTE]
> この手順は、Proxmox VEの公式コマンド（`pvenode cert`）と、CertPouchの `command` による反映を組み合わせたものです。Proxmox VEの実機での通し検証はまだ行っていません。初回は検証用のノードで試してください。

## 仕組み

- Proxmox VEは、ノードのカスタム証明書を `/etc/pve/local/pveproxy-ssl.pem` と `pveproxy-ssl.key` から読みます。
- `/etc/pve` はクラスタ用のファイルシステム（pmxcfs）で、シンボリックリンクや所有者・権限を自由に設定できません。CertPouchの配置先（`versions/` と `current`）は置けないため、配置先は `/etc/certpouch/certificates/` にします。
- 配置後に `pvenode cert set` で証明書と鍵をpmxcfsへ登録し、`pveproxy` を再起動します。CertPouchは配信された証明書をTLSで照合し、一致しなければ旧世代で同じコマンドを再実行して戻します。

```text
配布サーバー --HTTPS--> certpouch pull --> /etc/certpouch/certificates/<name>/current/
                                            |
                                            +--> pvenode cert set ... --restart 1
                                                   --> /etc/pve/local/pveproxy-ssl.{pem,key}
```

## 前提

| 項目 | 内容 |
| --- | --- |
| 名前 | ノードのFQDN（例 `pve01.example.internal`）が台帳に載り、CertPouchが証明書を発行している |
| 認可 | 配布サーバーが台帳モードの `distribution.auth: ip` なら登録は不要。それ以外の方式では `distribution.clients` に登録する。[配布クライアントと認証方式](distribution-clients.md) |
| 通信 | ノードから配布サーバーの待ち受け（例 `192.0.2.53:8443`）へHTTPSで届く |
| 実行ユーザー | `pvenode` を実行できるroot |

> [!IMPORTANT]
> 台帳から発行した証明書のSANはFQDNだけです。Web UIを `https://192.0.2.21:8006` のようにIPアドレスや短縮名で開いている場合、切り替え後はブラウザーの警告が出ます。FQDNで開くようにしてください。

> [!WARNING]
> ノードにACME（Let's Encryptなど）を設定している場合、Proxmox VEの自動更新がCertPouchの証明書を上書きします。先にWeb UIの「ノード → システム → 証明書」でACMEの設定を外してください。

## 1. インストールする

リリースアーカイブを `SHA256SUMS` で照合してから展開し、同梱のインストーラーで入れます。[Linuxへのインストール](linux-installation.md)

```sh
sha256sum -c --ignore-missing SHA256SUMS
tar -xzf certpouch-linux-amd64.tar.gz
cd certpouch-linux-amd64
./install.sh
```

Proxmox VEのシェルは通常rootなので、`sudo` は不要です。以後の更新も同じインストーラーで行います。

## 2. 設定を置く

配布サーバーのTLS用CAと、証明書を検証するCAを置きます。

```sh
install -d -m 0755 /etc/certpouch/ca
install -m 0644 RootCA.crt /etc/certpouch/ca/RootCA.crt
install -m 0644 InterCA.crt /etc/certpouch/ca/InterCA.crt
install -d -m 0700 /var/lib/certpouch/client
install -d -m 0750 /etc/certpouch/certificates/pve01.example.internal
```

`/etc/certpouch/client.yaml` を0600で作ります。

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

- トークン方式の配布サーバーでは、`client.id` と `token_file` を追加し、`auth: ip` を外します。
- `--force 1` は、既存のカスタム証明書を上書きするために必要です。
- `--restart 1` で `pveproxy` を再起動します。再起動中の数秒間、Web UIとAPIの接続が切れます。
- コマンドはシェルを通さずに実行されるため、パスはすべて絶対パスで書きます。

## 3. 初回配置

1. 現在の証明書を確認し、カスタム証明書があれば退避します。標準の自己署名証明書（`pve-ssl.pem`）だけなら、退避は不要です。

   ```sh
   pvenode cert info
   if [ -e /etc/pve/local/pveproxy-ssl.pem ] || [ -e /etc/pve/local/pveproxy-ssl.key ]; then
     install -d -m 0700 /root/pveproxy-ssl.before-certpouch &&
       cp -p /etc/pve/local/pveproxy-ssl.pem /etc/pve/local/pveproxy-ssl.key \
         /root/pveproxy-ssl.before-certpouch/
   fi
   ```

   退避コマンドが失敗した場合は、原因を解消してから先へ進みます。

2. 取得できることを確認します。`install` と表示されれば準備完了です。

   ```sh
   certpouch pull --dry-run --config /etc/certpouch/client.yaml
   ```

3. 配置します。証明書を配置したあと、`pvenode cert set` と `pveproxy` の再起動、TLSの照合まで進みます。

   ```sh
   certpouch pull --config /etc/certpouch/client.yaml
   ```

4. 別の端末から、FQDNでWeb UIを開いて証明書を確認します。

   ```sh
   openssl s_client -connect pve01.example.internal:8006 \
     -servername pve01.example.internal -verify_hostname pve01.example.internal \
     -verify_return_error -CAfile RootCA.crt </dev/null
   ```

初回で失敗した場合は、切り戻す旧世代がありません。CertPouchは `current` を外して終了します。Proxmox VEの証明書は次のどちらかで戻します。

- カスタム証明書を消して、標準の自己署名証明書に戻す

  ```sh
  pvenode cert delete
  systemctl restart pveproxy
  ```

- 退避したカスタム証明書に戻す

  ```sh
  pvenode cert set /root/pveproxy-ssl.before-certpouch/pveproxy-ssl.pem \
    /root/pveproxy-ssl.before-certpouch/pveproxy-ssl.key --force 1 --restart 1
  ```

## 4. 定期実行

[service例](../configs/systemd/certpouch-pull.service)と[timer例](../configs/systemd/certpouch-pull.timer)を `/etc/systemd/system/` に置きます。

```sh
systemctl daemon-reload
systemctl enable --now certpouch-pull.timer
systemctl list-timers certpouch-pull.timer
```

- 1時間ごとに、最大5分ずらして実行します。変更がなければ `unchanged` で終わり、`pveproxy` は再起動しません。
- 結果は `journalctl -u certpouch-pull.service` と `certpouch status --config /etc/certpouch/client.yaml` で確認します。

## クラスタでの運用

- 証明書はノードごとです。各ノードにそれぞれの `client.yaml` とタイマーを置き、自分のFQDNの証明書だけを配置します。
- `pvenode cert set` は、実行したノードの `/etc/pve/nodes/<ノード名>/` だけを更新します。ほかのノードの証明書には影響しません。
- pmxcfsの内容はクラスタ内で共有されるため、秘密鍵もクラスタの各ノードから読める場所に置かれます。これはProxmox VEの標準のカスタム証明書と同じ扱いです。

## 確認と注意

- SPICEコンソールの `spiceproxy` も同じ証明書を使います。SPICEを使う場合は、更新後に `systemctl restart spiceproxy` も必要か確認してください。CertPouchの `command` は1つしか指定できません。
- `pvenode cert set` が失敗すると、CertPouchは反映失敗として旧世代に戻し、同じコマンドを再実行します。2回目も失敗した場合は、上の手順で手動で戻します。
- Proxmox Backup Serverは証明書の置き場所とコマンドが異なるため、この手順の対象外です。
- [Proxmox VEの証明書管理（公式）](https://pve.proxmox.com/wiki/Certificate_Management)
