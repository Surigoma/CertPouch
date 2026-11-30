# 管理用ドメイン一覧画面

[English](09-admin-view.en.md)

台帳に載った名前、DNSの反映状態、証明書の公開状態を、ブラウザーで閲覧する画面の仕様を定める。現行実装の契約であり、閲覧専用とする。設定項目は[設定仕様](02-configuration.md#admin)にも示す。

## 要件

- `server.yaml` に `admin` 節を書いた場合だけ、`certpouch server` が配布APIとは別のHTTPSリスナーで提供する。
- 配布APIの待ち受け、認証、公開範囲は変えない。管理画面のパスは配布APIのリスナーには存在しない。
- 閲覧専用とし、GETだけを受け付ける。台帳、DNS、公開ストアへは書き込まない。秘密鍵、トークン、CAパスフレーズを読まない。
- HTTPSのみとし、平文HTTPの要求は400で拒否する。
- 管理リスナーと配布リスナーは同じプロセスで動かす。どちらかが停止またはエラー終了したら、もう一方も停止してプロセスを終了する。

## 設定

| 項目 | 検証・役割 |
| --- | --- |
| `auth` | 必須。`none`、`token`、`ip` のいずれか。いずれかの `admin` キーを書いた場合は省略できない |
| `listen` | 任意。既定 `127.0.0.1:8444`。`distribution.listen` と同じポートで、ホストが同一またはどちらかがワイルドカードの場合は拒否する |
| `token_hash_file` | `auth: token` の場合だけ必須。閲覧用トークンのSHA-256（小文字16進）を置いたファイルの絶対パス。0600相当の権限を要求する |
| `allowed_ips` | `auth: ip` の場合だけ必須。接続元のIPまたはCIDRの一覧 |
| `expires_within` | 任意。証明書を「期限間近」と表示する残り期間。既定 `720h`。負の値は拒否する |
| `tls.certificate_file`、`tls.private_key_file` | 任意。両方を指定した場合だけ管理リスナー専用のサーバー証明書を使う。省略時は `distribution.tls` と同じ証明書を使う |

`auth` に対応しない資格情報（`none` での `token_hash_file`・`allowed_ips` など）は拒否する。`server --check-config` は管理リスナーのTLS鍵ペアも確認する。

```yaml
admin:
  auth: "token"
  listen: "127.0.0.1:8444"
  token_hash_file: "/etc/certpouch/tokens/admin.sha256"
```

## 認証

| 方式 | 判定 |
| --- | --- |
| `none` | 認証しない。起動時に警告ログを出す。ループバックや管理用ネットワークに限って待ち受ける運用を前提とする |
| `token` | `Authorization` のBasic認証のパスワード（ユーザー名は無視）、または `Bearer` トークンのSHA-256を、定数時間で比較する。失敗時は401と `WWW-Authenticate: Basic` を返す |
| `ip` | 直接の接続元アドレス（IPv4射影IPv6は正規化）を `allowed_ips` と照合する。`X-Forwarded-For` などの転送ヘッダーは使わない。失敗時は403を返す |

拒否はログに記録するが、資格情報や接続元の値はログに含めない。

## エンドポイント

| GETパス | 内容 |
| --- | --- |
| `/` | `/ui/` へ302で転送する |
| `/ui/` | 一覧画面（HTML）。サーバー側で描画し、JavaScriptなしでも全件を表示する |
| `/ui/app.css`、`/ui/app.js` | 埋め込みの静的資産。JavaScriptは絞り込みだけを担う |
| `/ui/api/domains` | 一覧画面と同じ内容のJSON |

上記以外は404、GET以外は405（`Allow: GET`）を返す。すべての応答に `Cache-Control: no-store`、`Content-Security-Policy`（自身以外の読み込みを禁止）、`X-Content-Type-Options: nosniff`、`Referrer-Policy: no-referrer`、`X-Frame-Options: DENY` を付ける。外部CDNやフォントは読み込まない。

## 表示内容

一覧の1行は1つの名前である。画面は5秒間同じ結果を再利用し、それより後の要求で読み直す。一部の読み取りに失敗しても、読めた行は表示し、失敗した情報源の状態を示す。

| 列 | 内容 |
| --- | --- |
| 名前 | 台帳の名前（完全修飾）。台帳にない `certificates.targets` の名前も含める |
| 種別 | `host`（台帳のサーバー名列）、`alias`（別名列）、`target`（台帳にない個別設定の証明書名） |
| IP | 台帳のA・AAAAの値 |
| DNS | `applied`・`pending`・`unknown`・`not_applicable`（下表） |
| 証明書 | 公開ストアの現行世代の状態。証明書の対象でない名前は表示しない |
| 有効期限 | 現行世代のリーフ証明書の `NotAfter` |

**DNSの判定:** `dns.nsd.zone_dir` の `current` が指す管理世代を読み、その名前のA・AAAAの集合を台帳と比べる。

| 状態 | 条件 |
| --- | --- |
| `applied` | 管理世代のアドレスが台帳と一致する |
| `pending` | 一致しない、または管理世代にない。管理世代のアドレスも表示する |
| `unknown` | `zone_dir` が未設定、または管理世代を読めない |
| `not_applicable` | 台帳にない個別設定の証明書名 |

判定にはディスク上の管理世代を使う。`dns apply` は `current` を切り替えてからNSDをreloadし、配信中のSOA serialを確認する。反映処理中や復旧中は、NSDで配信を確認する前の管理世代が画面に表示されることがある。実際の配信内容は権威NSDに問い合わせて確認する。

**証明書の状態:** `cert status` と同じ判定（`valid`・`expiring`・`expired`・`not_yet_valid`・`invalid`・`missing`・`unreadable`）を使い、公開リーフだけを読む。台帳から発行する設定（`certificates.targets` なし）では台帳の全名前、そうでなければ `certificates.targets` の名前を対象とする。

**台帳の状態:** `ok`・`stale`・`unavailable`・`not_configured`。`cache_file` の取得記録があれば最終取得時刻を表示する。`max_age` を超えたキャッシュは `stale` と示して内容を表示する。配布側の期限切れ判定（認可の停止）は変えない。

## 試験

| 対象 | 試験 |
| --- | --- |
| 設定 | 既定値、各認証方式、`auth` の省略・不正値、資格情報の組み合わせ違反、待ち受けの衝突、TLSの片方指定・相対パス・鍵の欠落 |
| 認証・認可 | トークンなし・誤り・Basic・Bearer、IP許可・不許可、IPv4射影、転送ヘッダーの無視 |
| 要求の制限 | 平文HTTP、GET以外、未定義パス、配布APIのパス、セキュリティヘッダー |
| 表示 | 別名と個別設定の区別、未発行の証明書、台帳・管理世代を読めない場合の継続、短時間のキャッシュ |
| DNS判定 | 一時ディレクトリの管理世代との一致・不一致（Linuxのみ） |

## 現行の制約

- 台帳から削除され、公開ストアにだけ残っている名前は表示しない。
- 取得クライアントごとの許可状況は表示しない。
- 管理リスナーのTLS証明書は、配布サーバーと同じく再起動で読み直す。
