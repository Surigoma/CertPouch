# 既存のプライベートCAによる証明書更新

[English](certificate-renewal.en.md)

`cert renew` は、既存CAで未発行の証明書を発行し、期限が近い証明書やSANがポリシーと一致しない証明書を更新します。検証済みの新しい世代は、配布ストアに登録します。発行条件は `server.yaml` の `certificates` 節に書きます。

## 発行対象の選び方

| 構成 | 対象 | 台帳の更新方法 |
| --- | --- | --- |
| `certificates.targets` を省略 | 台帳上の各名前と別名に、独立した証明書を発行する | `pipeline --once` または `pipeline --watch` |
| `certificates.targets` に列挙 | 列挙した名前だけ | `dns fetch` や取得タイマーも使える |

### 台帳上のすべての名前を発行する

[サーバー設定例](../configs/server.example.yaml)のように、`certificates.issuer` に既存CAの証明書・秘密鍵・中間チェーンを、`validity: "720h"` と `renew_before: "168h"` を指定し、`certificates.targets` を省略します。

- 台帳から削除した名前は更新対象から外れ、配布側の定期読み直し（`distribution.refresh_interval`、既定5秒）で取得対象からも外れます。
- 台帳キャッシュの更新には、NSDの反映を確認する `pipeline --once` または `pipeline --watch` を使います。
- 台帳だけを更新する `dns fetch` や独立した取得タイマーを同じキャッシュに向けると、DNSへの反映前に配布側が新しい台帳を読めてしまうため、併用しないでください。

### 名前を固定する

`certificates.targets` に名前を列挙します。

- 要素ごとに `expected_dns_sans`、`validity`、`renew_before` を指定できます。省略した期間は共通値を使います。
- 信頼するルートには `certificates.trust_ca_file` を使います。

## 更新を実行する

`cert renew` の実行前に、`certificates` と `distribution` を設定します。コマンドは配布の待ち受けアドレス、TLS秘密鍵、設定済みクライアントとその資格情報を検証します。`--dry-run` でも同じ設定を検証します。配布サーバーは停止中でも実行できます。[配布設定](SPEC/02-configuration.md#distribution)

```sh
certpouch cert renew --dry-run --config /etc/certpouch/server.yaml
certpouch cert renew --config /etc/certpouch/server.yaml
```

プレビューの表示:

| 表示 | 条件 |
| --- | --- |
| `issue` | 未発行 |
| `renew` | 残存期間が `renew_before` 以下、または現在の証明書のSANだけが設定済みポリシーと不一致 |
| `unchanged` | それ以外 |

- プレビューはCA秘密鍵を読み込みません。
- 有効期間は `2160h` のようにGoの期間表記で指定します。

## CA鍵とチェーン

**署名に使うもの**

- 既存のRSA CA証明書と、対応するPEMの秘密鍵を使います。
- 中間CAを使う場合は、`certificates.issuer.chain_file` に署名CAを先頭として上位の中間CAを並べます。ルートCAは含めません。
- ルートCAが直接署名する構成では、`chain_file` を省略します。

**暗号化PEMのCA鍵**

- LinuxにOpenSSLを用意し、パスフレーズを1行で読めるファイルを `certificates.issuer.passphrase_file` に指定します。
- パスフレーズは専用のファイルディスクリプターからOpenSSLに渡し、復号したCA鍵はプロセスのメモリ上だけで扱います。
- HSMなどの外部署名器との連携は未対応です。

> [!WARNING]
> パスフレーズを平文のファイルでディスクに置かないでください。0600にしても、root権限を奪われたときやバックアップから、CA鍵と一緒に取得されます。systemdで動かす場合は、暗号化した資格情報を発行するunitだけに渡します。

**systemdの暗号化資格情報で渡す**

1. パスフレーズを画面に表示せずに入力し、暗号化して保存します。

   ```sh
   sudo systemd-ask-password -n "CA key passphrase:" \
     | sudo systemd-creds encrypt --name=issuer-passphrase - \
         /etc/credstore.encrypted/certpouch-issuer-passphrase
   ```

2. 発行するunit（`certpouch-pipeline.service` や `certpouch-renew.service`）のドロップインで渡します。

   ```ini
   [Service]
   LoadCredentialEncrypted=issuer-passphrase:/etc/credstore.encrypted/certpouch-issuer-passphrase
   ```

3. `server.yaml` の `certificates.issuer.passphrase_file` に `/run/credentials/<unit名>/issuer-passphrase` を指定します。

- 資格情報を読めないと、本体の実行前に `243/CREDENTIALS` で止まります。
- TPMのないホストでは、`/var/lib/systemd/credential.secret` が暗号化されていない媒体にあるという警告が出ます。資格情報ファイルは暗号化されますが、ディスク全体を取得されると復号できます。
- 資格情報は、そのunitの実行中だけ `/run/credentials/` に現れます。手動で `cert renew` を実行するときは、`systemd-run --property=LoadCredentialEncrypted=...` で同じ条件を作ります。

**CA鍵の保護**

- CA鍵は配布ストアの外で0600に保ち、署名する運用ユーザーだけが読めるようにします。
- 配布サーバーには、CA鍵へのアクセス権を与えません。
- 同梱unitの `ProtectHome=true` は `/root` も隠します。CA鍵や `certificates.trust_ca_file` など、`/root` 配下のファイルを使う場合は `ProtectHome=tmpfs` にして、必要なファイルを1つずつ `BindReadOnlyPaths=` で渡します。`server.yaml` で参照先を変えたら、unitの許可も合わせて更新します。

> [!WARNING]
> `pipeline --watch` では、発行の段階で設定ファイルを読めなくても、DNSの同期は続き、unitは `active` のままです。`server.yaml` やunitを変えた後は、`journalctl -u certpouch-pipeline.service` にエラーが出ていないことを確認し、`cert status` で期限を監視してください。

- 既存CA証明書のBasic Constraintsが `critical` でない場合、CertPouch・curl・OpenSSLは受け入れますが、Python 3.14など厳格な検証を既定にした実装は拒否します。そうした利用側がある場合は、CA証明書の拡張を確認してください。

## 発行と公開の動作

- 更新ごとに、新しいRSA 2048ビットのリーフ秘密鍵を生成し、DNS/IP SANとServer Authentication用途を設定します。
- SANの不一致を検出した場合は、残存期間に関係なく再発行します。鍵、発行者、信頼チェーンなどの検証に失敗した場合はエラーとします。新しい世代の検証と公開が完了するまで、既存の世代を保持します。
- `certificates.targets` を省略して台帳から発行すると、SANは台帳上のFQDNだけになります。

> [!IMPORTANT]
> 既存の証明書から移行する場合は、旧証明書のSANを確認してください。短縮名やIPアドレスがSANに入っていて、利用側がその名前やIPで接続していると、CertPouchの証明書に切り替えた時点で検証に失敗します。

- 信頼チェーンの有効期間を超える発行は拒否します。
- 新しい世代は、検証に通った後にだけ公開します。
- 更新を判断した後に別の操作が公開世代を変更した場合は、その世代を上書きせずに失敗を返します。
- 複数の証明書は順番に処理します。途中で失敗しても、先に成功した更新は残ります。
- 配布サーバーは `distribution.refresh_interval` ごとにストアを読み直すため、次回の読み込みで配布できるようになります。

## systemdでの定期更新

[更新用service](../configs/systemd/certpouch-renew.service)と[timer](../configs/systemd/certpouch-renew.timer)は、更新を1日1回実行する例です。同じ設定で `pipeline --watch` を動かす場合は、pipelineが同期時に証明書を更新します。

- 署名処理はrootで実行し、CA鍵とパスフレーズはrootだけが読めるようにします。
- 配布ストアは `certpouch` ユーザーの所有とします。発行・公開したファイルは、ストアの所有者に合わせて保存されます。
- 設定例と異なるストアを使う場合は、serviceの `ReadWritePaths` を変更します。

手動でプレビュー、更新、配布への反映を確認してから、unitを配置します。

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now certpouch-renew.timer
systemctl list-timers certpouch-renew.timer
```

- 実行結果は `journalctl -u certpouch-renew.service` で確認します。
- 署名を止めるにはタイマーを停止します。実行中のserviceがある場合は、終了を確認します。

## 公開証明書の期限監視

```sh
certpouch cert status --config /etc/certpouch/server.yaml --expires-within 168h
```

公開ストアのリーフ証明書から、世代、有効期間、フィンガープリント、状態をJSONで出力します。閾値の既定値は30日です。

| 終了コード | 条件 |
| --- | --- |
| 0 | すべて正常 |
| 1 | 指定期間内に期限が来る証明書、未公開、期限切れ、有効期間前、読み取り・解析エラーが1件でもある |
| 2 | 設定が不正 |

このコマンドは、サーバーへの接続や秘密鍵の読み込みを行わず、ディスク上の公開証明書の期限だけを確認します。実際にHTTPSで取得できる世代と、サービスが提示する証明書は、配布APIとクライアント側のTLS確認で別途検証してください。
