# CertPouch 全体仕様

[English](SPEC.md)

CertPouchは、セルフホストのプライベートDNS、プライベートPKI、HTTPSによるPull型の証明書配布を扱うGo製の単一バイナリである。既存のプライベートCAを使い、証明書とDNSをLinux上で反映する。ライセンスはMITとする。

この文書の読み方:

- [目標スコープ](#目標スコープ)は、目指す運用を定める。
- 残りの節と[詳細仕様書](docs/SPEC/README.md)は、現行実装を説明する。
- [QuickStart](docs/quickstart.md)は、Sheetsからの自動運用と、証明書1枚の手動配置を順に説明する。

この文書は英語版の `SPEC.md` を原本とする。内容が食い違う場合は英語版を正とし、両方を同じ作業で更新する。

## 目標スコープ

運用者はGoogle Sheetsにホスト名、IPアドレス、任意の別名を登録する。この1件の登録が、DNSと証明書発行の両方に対する日常の入力となる。ホストの追加に、ホストごとのYAML変更や発行フラグを求めない。

1. **Sheetsのポーリング:** 設定した間隔で読み取り、数分以内の反映を目安とする。APIの割り当てを考慮し、割り当てエラーや一時障害では間隔を延ばす。将来のWebhookは、同じ同期を早めに起動する入口とする。
2. **起動時のNSDゾーン準備:** 設定したIPレンジからゾーンを準備する。レンジの変更はCertPouchの再起動で反映する。定期同期は準備済みゾーン内のレコードを更新し、DNSの反映を確認してから、証明書の発行・更新・取得可否を調整する。
3. **名前ごとに1枚の証明書:** 既存CAと共通の発行方針を使う。各ホスト名と各別名に、独立した証明書と秘密鍵を発行する。認可された受け取り側サーバーは、必要な名前をHTTPSで取得する。ローカルへの配置後に、設定したサービス操作またはコマンドを実行できる。
4. **削除された名前の配布停止:** DNSでの削除を確認した後、その名前の新規取得と自動更新を止める。配置済みの証明書は期限まで使い続けてよい。鍵の漏えい時などの即時失効は、別の操作とする。

DNSの反映に成功した後で証明書の発行に失敗した場合は、反映済みのDNSレコードを維持する。その名前の発行は、DNSレコードに変更がなくても、次回の定期同期で再試行する。

認可の規則:

- 台帳への登録が、発行する名前を決める。
- 取得はトークン認証を既定とする。mTLSのみ、または直接の接続元IPによる認証を明示的に選べる。
- クライアントごとに、台帳の接続元IP一致（既定）、証明書名の許可リスト、その両方、または明示的な追加制限なしを選べる。
- 正しい台帳の変更を、削除・置換したレコード数のしきい値で止めない。

[目標仕様の詳細](docs/SPEC/08-inventory-workflow.md)を参照する。

### 現行の自動同期

- Linuxでは `pipeline --once` で1回、`pipeline --watch` で定期的に同期する。専用のNSD includeを使うと起動時にゾーンを登録できる。Webhookによる起動は将来の拡張とする。
- 自動同期では、DNS反映の確認後に台帳キャッシュを更新する。配布側は、設定した間隔で台帳と公開世代の変更を反映する。[サーバー設定例](configs/server.example.yaml)を参照する。

## 構成要素とデータの流れ

| 構成要素 | 役割 |
| --- | --- |
| 台帳 | Google Sheets、既存のSheets JSONキャッシュ、またはCSVエクスポート。CertPouchは閲覧専用のサービスアカウントでSheetsのキャッシュを取得できる。キャッシュやCSVは、Googleに接続せずローカルで使える |
| DNS | 台帳からNSDのゾーンを生成する。DNS台帳モードでは、配布時の接続元IP認可にも使う |
| PKI | 管理者が既存の証明書を登録するか、設定したRSA CAで発行する。署名鍵は発行処理にとどめる |
| 配布サーバー | ローカルのストアから検証済みの世代を読み込み、HTTPSで提供する |
| 受け取り側ホスト | 認可された証明書だけを取得し、ダウンロードした世代を検証し、ローカルの `current` リンクを切り替え、そのホストで設定したsystemd操作またはコマンドを実行する |

CLIは `cmd/certpouch` にある。内部パッケージは、YAML設定、HTTPSサーバーと配布、Pullクライアント、PKI、DNS、Sheetsへのアクセス、保存、配置を扱う。Goのバージョンとモジュールの依存関係は[go.mod](go.mod)にある。[構成図](docs/SPEC/01-scope-architecture.md#全体構成)を参照する。

## コマンド一覧

| コマンド | 動作 |
| --- | --- |
| `install.sh` / `uninstall.sh` | 設定、資格情報、証明書、状態、systemd unitを保持したまま、Linuxバイナリを配置・削除する |
| `certpouch update [--check]` | GitHubの最新の安定版Releaseを確認し、検証後にLinuxの単体実行ファイルを原子的に置き換える。`install.sh` で配置した場合は、管理情報のハッシュと同梱のアンインストーラーも更新し、バイナリが管理情報と一致しなければ拒否する |
| `certpouch configure dns` | フラグまたは対話入力から、検証済みのDNS設定と任意のSheets取得設定を作成する。既存ファイルは上書きしない |
| `certpouch configure client` | Linux上の新しい出力ディレクトリに、クライアントYAML、ランダムなトークン、トークンのSHA-256ハッシュ、配置先ディレクトリを作成する。`--ca-sha256` を付けると、サーバーから信頼CAを取得し、固定値と一致する証明書だけを残す |
| `certpouch configure client-command` | サーバーで、各信頼CAのSHA-256固定値を含む `configure client` のコマンド行を表示する。資格情報は表示しない |
| `certpouch configure server` | クライアントのハッシュ、TLSファイル、既存のDNS台帳から、サーバーYAMLと公開ストアを作成する |
| `certpouch server --config PATH` | 検証済みの公開世代を読み込み、HTTPS APIを提供する。任意の `admin` 節で別の閲覧専用リスナーを有効にする。`--check-config` は待ち受けを開かずに検証する |
| `certpouch pull --config PATH` | 認可された在庫とローカルの状態を比較し、更新をダウンロード・検証・配置する。`--dry-run` は秘密鍵を取得せず、何も変更せずに予定を表示する。`--bootstrap` は現行世代のない証明書だけを配置し、サービス操作を行わない。まだ存在しないコンテナなどの利用側に使う |
| `certpouch status --config PATH` | サーバーに接続せず、ローカルの配置状態と同期状態を表示する |
| `certpouch cert publish --config PATH` | 検証済みのリーフ証明書、秘密鍵、任意の中間チェーンを登録する |
| `certpouch cert renew --config PATH` | `certificates` 節を使い、未発行の証明書を発行し、期限の近い証明書やSANがポリシーと一致しない証明書を更新する。`--dry-run` に対応する |
| `certpouch cert status --config PATH` | 公開済みのリーフ証明書と期限を確認する |
| `certpouch dns fetch --config PATH` | Sheetsのキャッシュを取得・検証する。`--status` はローカルのキャッシュの状態を読む |
| `certpouch pipeline --config PATH --once` / `--watch` | Sheets取得、DNS反映の確認、キャッシュ更新、証明書の発行・更新を1回または定期的に実行する |
| `certpouch pipeline --config PATH --check` | 変更を適用せず、同期に必要なローカルの設定とコマンドを確認する |
| `certpouch pipeline --config PATH` | Sheetsのキャッシュを更新し、検証済みのDNS候補のパスを表示する |
| `certpouch pipeline --config PATH --apply CANDIDATE` | 選んだ候補を、初期登録済みのNSDへ適用する |
| `certpouch dns sync --config PATH` | `--dry-run` でプレビューを表示し、`--stage-dir` でNSD検証済みの候補を作成する |
| `certpouch dns diff --candidate PATH` | 候補を、管理下の `--zone-dir`、またはステージ済みの `--baseline` と比較する |
| `certpouch dns apply --candidate PATH --zone-dir PATH` | `--initialize` で管理スナップショットを初期登録する。既存の管理世代を更新する場合は `--nsd-config PATH` を指定し、NSDへの反映と配信中のSOA serialを確認する |

- 全フラグは `certpouch help <command>` または `--help` で確認する。要求されたヘルプは標準出力に出す。
- 設定のパスは常に明示する。
- [CLI契約](docs/SPEC/01-scope-architecture.md#cli契約)、[設定コマンド](docs/configure.md)、[普段使うコマンド](docs/manual-distribution.md#普段使うコマンド)を参照する。

リリースアーカイブには、Linux専用のインストール・削除スクリプトが入っている。スクリプトは実行ファイルと管理情報だけを配置し、運用データとsystemdの設定には意図的に触れない。[Linuxへのインストール](docs/linux-installation.md)を参照する。

## 設定と認可

サーバーでは `server.yaml`、各受け取り側ホストでは `client.yaml` を使う。`server.yaml` の設定項目を節ごとに示す。

| 節 | 内容 |
| --- | --- |
| `inventory` | キャッシュまたはCSVファイルと、Sheetsの取得元 |
| `dns` | ゾーンと管理するNSD |
| `certificates` | 既存CA、ストア、発行する名前 |
| `distribution` | HTTPS APIとクライアント |
| `admin` | 任意。別のHTTPSリスナーで提供する閲覧専用のドメイン一覧 |

- 発行を設定し、`certificates.targets` を省略すると、台帳のホスト名と別名がそれぞれ発行対象になる。`targets` を指定した場合は、列挙した名前だけが配布対象になる。
- `server`、`storage`、`dns_inventory`、`pipeline` などCertPouch v1のトップレベルキーは拒否し、エラーで移行先のv2キーを示す。
- YAMLの読み込みでは、未知のキーと重複キーを拒否する。
- 資格情報、証明書、秘密鍵、任意の実行時失効リストは、別ファイルとして設定から参照する。

[設定ガイド](docs/configure.md)、[サーバーYAMLの例](configs/server.example.yaml)、[クライアントYAMLの例](configs/client.example.yaml)を参照する。

### 認証と認可

- `distribution.auth` が既定の認証方式を決め、`distribution.clients[].auth` で上書きできる。受け取り側ホストは対応する `client.auth` を選ぶ。方式は `token`（既定）、`mtls`、`ip`。
- トークン方式では、受け取り側ホストがトークンを持ち、`client.token_file` から読む。
- サーバーは `distribution.clients[].token_hash_file` からSHA-256のダイジェストだけを読み、定数時間で比較する。
- DNS台帳モードでは、証明書の論理名に対応する台帳IPと直接の接続元IPの一致が既定の取得条件である。クライアントごとの例外も指定できる。トークンとmTLSでは、名前の許可リスト、両条件の併用、追加制限なしも選択できる。
- 静的モードでは、IP/CIDRの許可リストと証明書の割り当てを使う。
- 転送ヘッダーは無視する。
- TLSクライアントCAを設定すると、すべての接続に検証済みのクライアント証明書が必要になる。トークン方式ではBearerトークンも確認し、mTLS方式では証明書のフィンガープリントだけで識別する。
- IP方式は直接の接続元アドレスを信頼する。台帳のIP一致か、正確なIPアドレスと明示した証明書名による静的割り当てが必要である。接続元アドレスを信頼できるネットワークだけで使う。
- DNS台帳モードで `distribution.auth: ip` の場合、`distribution.clients` に登録していないホストも、台帳上のアドレスが接続元IPと一致する名前を取得できる。`distribution.certificate_access_overrides` で追加の取得元ホストを指定できる。クライアントIDのない要求と未登録IDの要求がこの規則に従う。登録済みのIDはそれぞれの設定で判定し、無効化したIDは拒否する。
- 実行時の失効リストで、クライアントIDやmTLSのフィンガープリントを拒否できる。

例には文書用のアドレスとドメインを使う。設定、資格情報、署名鍵へのアクセスを制限する。[設定仕様](docs/SPEC/02-configuration.md)、[DNS台帳による認可](docs/dns-inventory.md)、[mTLS](docs/mtls.md)、[失効](docs/client-revocation.md)を参照する。

## HTTPS配布API

| エンドポイント | 用途 |
| --- | --- |
| `GET /api/v1/health` | サーバーの状態を返す。公開世代や台帳の読み直しの失敗、設定した台帳期限の超過も含む |
| `GET /api/v1/ca` | `distribution.ca_endpoint: true` の場合だけ。固定値による初期設定のため、信頼CAの公開証明書を認証なしで返す |
| `GET /api/v1/certificates` | 認可された現行の証明書とメタデータを一覧する |
| `GET /api/v1/certificates/{name}/metadata` | 証明書の現行世代のメタデータを返す |
| `GET /api/v1/certificates/{name}/download?version={version}` | 要求した世代と、各成果物のハッシュを返す |

- TLS 1.2以上を必須とする。クライアントは、設定したTLS用CAでサーバー名を検証する。
- 配布の要求にはクライアントIDを付ける。台帳IP一致で未登録ホストの取得を許可する構成では省略できる。Bearerトークンを送るのはトークン方式だけである。
- 応答はJSON。リーフ、チェーン、秘密鍵は別々の成果物とする。
- ログには、秘密情報を含めずに配布の結果を記録する。

[API仕様](docs/SPEC/03-distribution-api.md)を参照する。

## 証明書の検証・配置・更新

**検証:** 公開前と配置前に、リーフと鍵の組、有効期間、DNS/IP SANの集合、直接の発行者、中間チェーン、明示的なServer Authentication EKUを確認する。`validation.issuer_from_chain: true` を設定したクライアントは、直接の発行者をローカルファイルではなく配布されたチェーンから取り、チェーンが信頼CAまで検証できることは引き続き要求する。配布する鍵は2048ビット以上のRSAで、暗号化されていないPKCS#1またはPKCS#8のPEMとする。CA秘密鍵は配布一式に含めない。

**配置:**

- サーバーとクライアントは不変の世代ディレクトリを持ち、`current` リンクを原子的に切り替える。
- クライアントは切り替え前に、成果物のハッシュとローカルのポリシーを検証する。世代が変わらなければ、ファイルの変更もサービスへの反映も行わない。
- 反映は、ローカルで設定したsystemdの `reload` または `restart`、あるいは明示した引数配列によるローカルの実行ファイルとする。どちらも、TLSエンドポイントが返すリーフのフィンガープリントを確認できる。
- 反映に失敗し、旧世代がある場合、クライアントは切り戻して設定した操作を繰り返す。復旧の失敗と初回反映の失敗は、手動復旧のための記録を残す。

**更新:** GoのX.509実装と既存のRSA CAを使う。新しいリーフ鍵を作り、発行した一式を検証してから公開する。対応する暗号化PEMのCA鍵は、OpenSSLがメモリ上で復号し、パスフレーズを保護されたファイルディスクリプターから読む。新しいルートCAは生成しない。

[配置仕様](docs/SPEC/04-certificate-deployment.md)と[証明書更新](docs/certificate-renewal.md)を参照する。

## NSDへの反映

1. 台帳と設定した固定レコードから、正引きとIPv4逆引きの候補を生成する。
2. ステージングのコマンドが `nsd-checkzone` を実行する。
3. 適用コマンドは、候補と切り戻し用の世代を検証し、配信中のserialを確認し、スナップショットのリンクを原子的に切り替え、影響するゾーンをreloadし、ループバックのTCPで新しいserialを確認する。
4. 反映に失敗した場合は、可能であれば旧レコードをより新しいserialで復元する。

専用のNSD includeを使う場合、起動時にpipelineがゾーン構成を準備する。既存のゾーン定義を使う場合、ゾーンの増減はNSDで設定する。[DNSとプライベートPKI](docs/SPEC/05-dns-pki.md)と[NSDの手順](docs/dns-sync.md)を参照する。

## 検証・リリース・ブランド

- **ローカルの検証:** Goのテストとvet、共有状態に対するraceテストを使う。結合テストは生成したテストCAと隔離したサービスを使う。
- **移行前:** 既存の環境を切り替える前に、[受け入れ手順](docs/release-and-acceptance.md)で、実際の台帳、NSD設定、サービスの権限、CAの保護、バックアップからの復旧を確認する。
- **リリース:** GitHub Actionsがコードを検証する。Release PleaseがリリースPRを管理し、マージ後にタグとリリースの下書きを作成する。ワークフローはLinux amd64・arm64のアーカイブとチェックサムを検証・添付し、安定版を公開する。既存の下書きを手動で作り直しても、公開状態は変わらない。
- **文書:** 日英の文書をMkDocsで生成し、GitHub Pagesで公開する。[文書サイト](docs/release-and-acceptance.md#文書サイト)を参照する。
- **ブランド:** ブランドの原本、生成したPNG、MITライセンスは[ブランド仕様](docs/SPEC/07-brand.md)で説明する。
