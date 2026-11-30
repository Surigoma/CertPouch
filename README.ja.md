# CertPouch

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/logo-dark.svg">
  <img src="assets/logo-light.svg" width="300" alt="CertPouch">
</picture>

[English](README.md)

**Private certificates, delivered simply.**

CertPouchは、プライベートDNS、プライベートPKI、Pull型の証明書配布を扱うセルフホスト型のツールです。既存のプライベートCAを利用し、単一のGoバイナリで動作します。

> **開発状況:** 証明書配布、NSDゾーン管理、既存プライベートCAでの更新を実装済みです。サービスの配置はLinuxとsystemdを対象とします。既存環境を切り替える前に、[リリースと運用受け入れ](docs/release-and-acceptance.md)の確認を行ってください。

## 仕組み

1. Google Sheetsにホスト名・IPアドレス・必要な別名を登録します。`pipeline --watch` は台帳を定期取得し、NSDへの反映を確認してから台帳キャッシュを更新します。既存CAを設定し、発行対象を固定しなければ、ホスト名と別名それぞれに証明書と秘密鍵を発行・更新します。発行済みの証明書も登録できます。
2. 配布サーバーは公開世代を定期的に読み直します。取得ホストは、設定した名前の証明書をHTTPSで取得します。認証はトークンが既定で、相互TLSや直接の接続元IPも選べます。台帳モードでは、要求した名前の台帳IPと接続元IPの一致が既定の取得条件です。
3. Pullクライアントは証明書と秘密鍵を検証してから新しい世代に切り替えます。サービス操作に失敗し、旧世代がある場合は切り戻します。

詳しくは[DNSの自動同期](docs/dns-sync.md#sheetsからの自動運用)と[配布クライアントの認証](docs/distribution-clients.md)を参照してください。

## はじめに

1. バイナリを配置します。Linuxリリースには、運用データを保持したまま配置・削除するスクリプトが含まれます。新しい安定版は `certpouch update --check` で確認できます。[Linuxへのインストールと削除](docs/linux-installation.md)
2. [QuickStart](docs/quickstart.md)で、Sheetsからの自動同期か、発行済み証明書の手動配布かを選び、選んだ手順で初期設定を作ります。

### 設定ファイル

ホストの役割に応じて設定ファイルを用意します。下表のファイル名は一例です。`--config` を取るコマンドには、サーバー設定またはクライアント設定のパスを指定します。

| ファイル | 使う場所と条件 | 設定例 |
| --- | --- | --- |
| `server.yaml` | DNSの管理、証明書の発行・公開、HTTPS配布を行うホストに置き、使う機能に必要な節を設定します。任意の `admin` 節で、別のHTTPSリスナーにドメイン一覧を表示できます。 | [server.example.yaml](configs/server.example.yaml) |
| `client.yaml` | 証明書を取得するホストごとに置きます。接続先、認証、証明書の検証条件、配置先を設定します。`pull` と `status` が読み込みます。 | [client.example.yaml](configs/client.example.yaml) |
| `revocations.yaml` | 稼働中にクライアントの失効を反映する場合に、配布サーバーに置きます。`server.yaml` の `distribution.revocation_file` で参照します。 | [revocations.example.yaml](configs/revocations.example.yaml) |

`cert publish` と `cert renew` は、`certificates` に加えて `distribution` の待ち受けアドレス、TLS秘密鍵、設定済みのクライアント資格情報も検証します。配布サーバーが停止中でも実行できます。

SheetsからDNS候補だけを確認するなら、`server.yaml` の `inventory` と `dns` を設定し、`dns fetch` と `dns sync --dry-run` に渡します。個別に `dns diff` や `dns apply` を実行する場合は、対象のスナップショットと、NSDに適用するときはNSD設定のパスを直接指定します。

資格情報、証明書、秘密鍵は別ファイルに置きます。参照するファイルは、使う機能と認証方式によって変わります。トークン方式では、取得ホストがトークンを読み、配布サーバーがそのSHA-256ハッシュを読みます。[設定ガイド](docs/configure.md)・[配布クライアントの認証方式](docs/distribution-clients.md)

## 利用できる機能

| 機能 | 手順 |
| --- | --- |
| 発行済み証明書を公開し、クライアント認証と証明書単位の接続元IP制御でHTTPS配布する。配置に失敗すると旧世代へ切り戻す | [サーバー設定](docs/server-publication.md)・[クライアント配置](docs/client-deployment.md) |
| DNS台帳からNSD向けの正引き・IPv4逆引き候補を生成し、差分を確認して検証済み候補を適用する | [DNSの生成と適用](docs/dns-sync.md) |
| 既存のプライベートCAで証明書を発行・更新する。systemdタイマーで定期実行できる | [証明書の更新](docs/certificate-renewal.md) |
| 相互TLSを有効化し、サーバー稼働中にクライアント失効を反映する | [相互TLS](docs/mtls.md)・[クライアント失効](docs/client-revocation.md) |
| 台帳上の名前、管理世代とのDNSレコードの一致、証明書の期限を閲覧専用画面で確認する | [管理用ドメイン一覧](docs/SPEC/09-admin-view.md) |

## CLI

### 普段使うコマンド

| コマンド | 用途 |
| --- | --- |
| `certpouch configure dns` | 対話入力またはフラグでDNS・Sheets取得設定を生成 |
| `certpouch configure server` / `certpouch configure client` | サーバー・取得ホストの初期設定を作成 |
| `certpouch configure client-command` | CAをSHA-256の固定値で取得する取得ホスト用コマンドを表示 |
| `certpouch pipeline --once` / `--watch` | Sheets・NSD・証明書を一度だけ、または定期的に同期 |
| `certpouch server` | HTTPS配布サーバーを起動 |
| `certpouch pull` | 証明書の更新を取得して配置 |
| `certpouch pull --dry-run` | 更新予定を確認 |
| `certpouch pull --bootstrap` | コンテナやサービスの起動前に初回の証明書を配置 |
| `certpouch status` | ローカルの証明書と配置状況を確認 |

### 個別操作と診断

| コマンド | 用途 |
| --- | --- |
| `certpouch update [--check]` | 対応するLinux環境でバイナリを更新、または新しい安定版の有無を確認 |
| `certpouch cert publish` | 発行済みの証明書を新しい配布世代として登録 |
| `certpouch cert renew` | 既存のプライベートCAで対象証明書を発行・更新 |
| `certpouch cert status` | 公開ストア上の証明書の期限と状態を確認 |
| `certpouch dns fetch` | Google SheetsからDNS台帳を取得してキャッシュを更新 |
| `certpouch dns sync --dry-run` | DNS台帳から生成するNSD向けゾーンを確認 |
| `certpouch dns diff` | DNS候補と現行または基準のスナップショットを比較 |
| `certpouch dns apply` | 検証した候補を管理下のNSDへ適用 |

サーバー側の自動同期は `server.yaml`、証明書の取得は取得ホストごとの `client.yaml` で設定します。[DNSゾーン生成と適用](docs/dns-sync.md)・[証明書の登録手順](docs/server-publication.md)・[証明書の更新手順](docs/certificate-renewal.md)

## 免責事項

CertPouchは**現状のまま、いかなる保証もなく**提供されます。利用は**自己責任**でお願いします。DNSレコード、秘密鍵、証明書を扱い、サービスの再起動も行うため、設定の誤りや不具合によって、サービスの停止、証明書エラー、鍵の漏えいなどが起こり得ます。本ソフトウェアの利用によって生じたいかなる損害、データの消失、停止、セキュリティ事故についても、作者および貢献者は責任を負いません。詳しくは[MITライセンス](LICENSE)の条文を参照してください。

本番環境で使う前に、隔離した環境で試し、ゾーン、鍵、サービス設定のバックアップを取り、[リリースと運用受け入れ](docs/release-and-acceptance.md)の確認を行ってください。

## 仕様とライセンス

- [文書サイト](https://surigoma.github.io/CertPouch/)（[英語版](https://surigoma.github.io/CertPouch/en/)）
- [現行実装の全体仕様](SPEC.ja.md)（英語の原本は `SPEC.md`）
- [詳細仕様書](docs/SPEC/README.md)
- [Taskでのビルド・テスト・リリース梱包](docs/release-and-acceptance.md#リリース候補)
- [DNS台帳の記入例](docs/dns-inventory.md#台帳の記入例)
- [相互TLSの設定](docs/mtls.md)
- [MITライセンス](LICENSE)
