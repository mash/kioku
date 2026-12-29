# Kioku

Kioku builds a shared project Wiki from Claude Code and Codex session text. The parent Stop hook uploads filtered changes to the selected project. The first upload schedules generation in 1 hour. Each subsequent batch starts a fixed 12-hour wait with its first upload. Kioku extracts sources per session, analyzes changed sources together, then refreshes HTML Views. Members can pull the Wiki or read it through the browser or MCP.

**Sharing** applies to the whole project. The first upload includes the available conversation and tool text. Before opening sensitive material, run `kioku session disable`. This pauses uploads and leaves previous receipts in place. With explicit permission, run `kioku session enable` to share only subsequent records with the selected project.

The repository has three parts:

| Part | Path | Role |
| --- | --- | --- |
| Server `kiokud` | `cmd/kiokud`, `internal/` | Stores inbox items, runs wiki generation, serves the web viewer, the API and the MCP connector |
| CLI `kioku` | `cmd/kioku`, `internal/cli` | Logs in, uploads session changes, selects a project directory and pulls its wiki |
| Claude plugin | [`plugin/`](plugin/README.md) | Skill and hooks for Claude Code, Claude Desktop, Cowork and claude.ai chat |

Prompts are kept in [`prompts/`](prompts/): the wiki agent definition, generation
templates, and Claude plugin hook messages. The plugin links to this shared
directory so its installed copy includes the hook messages.

The default service is `https://kioku.magicians.ee`. The CLI and the plugin use it unless you give another server.

## Install the CLI

Download the archive for your platform from [GitHub Releases](https://github.com/mash/kioku/releases). Each release has `kioku_<version>_<os>_<arch>.tar.gz` for `darwin` and `linux` on `amd64` and `arm64`, and a `SHA256SUMS.txt` file.

```sh
VERSION=vX.Y.Z OS=darwin ARCH=arm64
BASE=https://github.com/mash/kioku/releases/download/$VERSION
curl -fLO "$BASE/kioku_${VERSION}_${OS}_${ARCH}.tar.gz" -fLO "$BASE/SHA256SUMS.txt"
shasum -a 256 -c --ignore-missing SHA256SUMS.txt   # Linux: sha256sum -c --ignore-missing
tar -xzf "kioku_${VERSION}_${OS}_${ARCH}.tar.gz" kioku
install -m 0755 kioku ~/.local/bin/kioku
kioku version
```

To build from source, run `make build`. It writes `bin/kioku` and `bin/kiokud`. [docs/RELEASES.md](docs/RELEASES.md) describes how releases are built.

## Install the Claude plugin

In Claude Code, run:

```text
/plugin marketplace add mash/kioku
/plugin install kioku@kioku
```

In Claude Desktop or Cowork, add the marketplace `mash/kioku` and install `kioku`. The plugin downloads the CLI release of its own version and checks its SHA-256 sum. [plugin/README.md](plugin/README.md) describes the plugin, its data paths and the use without the plugin.

## Self-hosting

You can run your own server, but self-hosting is not supported. There is no compatibility promise between versions, and no help for operations. The minimal start uses the `final` target of the `Dockerfile`:

1. Register a Google or GitHub OAuth app with the callback `<KIOKU_BASE_URL>/auth/google/callback` or `<KIOKU_BASE_URL>/auth/github/callback`.
2. Copy `.env.example` to `.env`. Set `KIOKU_BASE_URL` and at least one Google or GitHub OAuth client ID and secret. `KIOKU_ENCRYPTION_KEY` is optional: when unset, the server generates and persists a key at `<KIOKU_DATA>/encryption.key` (0600) and reuses it on restart. Preserve this file with your deployment; encrypted credentials cannot be recovered without the same key.
3. Build and start the server with a persistent volume:

   ```sh
   docker build --target final -t kioku .
   docker run -d --name kioku -p 8080:8080 --env-file .env -v kioku-data:/data kioku
   curl -f http://127.0.0.1:8080/healthz
   ```

4. Put a TLS proxy in front of port 8080 for the origin in `KIOKU_BASE_URL`.
5. Log in with `kioku --server <KIOKU_BASE_URL> login`.

The server keeps its catalog in SQLite and needs one host with a persistent disk. Storage defaults to local: project data is stored under `<KIOKU_DATA>/objects` (`./data/objects` without configuration). Set `KIOKU_STORAGE=s3` with the required `S3_*` settings to use S3. These backends are mutually exclusive; S3 does not use a local content cache. Configure a generation runner to generate a wiki; without one, generation jobs fail. The sections below describe the settings, storage and backups in detail (in Japanese).

## License

MIT. See [LICENSE](LICENSE).

# 詳細

Claude Code と Codex の会話・ツール結果をプロジェクトごとに整理します。

```mermaid
flowchart LR
  A[親の Stop] --> B[差分を同期送信]
  B -->|初回1時間後・以降12時間後または手動| C[セッションごとに抽出]
  C --> D[原資料を公開]
  D -->|未分析の変更あり| E[まとめて分析]
  E --> F[Wiki 公開]
  F --> G[View 更新]
```

## ローカル起動

Linux / macOS、Go 1.27.3以上。ブラウザの実行環境は不要です。

```bash
go build -o bin/kioku ./cmd/kioku
go build -o bin/kiokud ./cmd/kiokud
# GoogleまたはGitHubのOAuthアプリを登録して設定（callback URLは下記参照）
export GOOGLE_CLIENT_ID=...
export GOOGLE_CLIENT_SECRET=...
# サーバーは暗号鍵が未設定なら ./data/encryption.key に生成・保存する
./bin/kiokud
```

`KIOKU_ENCRYPTION_KEY` を指定した場合は、その値を優先しファイルには書き出しません。未指定なら保存済みの鍵を読み、初回だけ暗号学的乱数で32バイトの鍵を生成します。保存済みの鍵が壊れている場合は再生成せず起動エラーにします。

ユーザーの Claude が API／HTTP で原資料を取得し、必須の frontmatter を付けた Markdown ファイルを投入します。ローカルでもGoogle／GitHub認証を使い、認証を省略する起動モードはありません。

別のターミナルで:

```bash
NAMESPACE=acme/my-project
export KIOKU_SERVER=http://127.0.0.1:8080
./bin/kioku --server http://127.0.0.1:8080 login --provider google
./bin/kioku org create acme
./bin/kioku -n "$NAMESPACE" --server http://127.0.0.1:8080 project create
./bin/kioku -n "$NAMESPACE" project share list
./bin/kioku -n "$NAMESPACE" project share invite bob@example.com
```

ログイン後、プラグインのあるセッション内で `kioku -n "$NAMESPACE" session select` を実行します。親の応答が終わると Stop が差分を送ります。受理状況は `kioku -n "$NAMESPACE" status` で、受理済みの入力の即時処理は `kioku -n "$NAMESPACE" generate --wait` で確認できます。

## Google / GitHubの設定

`.env.example` を参考に環境変数を設定します。サーバは `.env` を自動では読みません。認証情報はGitにコミットしないでください。

```bash
export KIOKU_BASE_URL=https://kioku.example.com
# KIOKU_ENCRYPTION_KEY は任意。未設定なら KIOKU_DATA/encryption.key を使用
export GOOGLE_CLIENT_ID=...
export GOOGLE_CLIENT_SECRET=...
export GITHUB_CLIENT_ID=...
export GITHUB_CLIENT_SECRET=...
./bin/kiokud --addr 0.0.0.0:8080 --data /var/lib/kioku
```

OAuthアプリのcallback URL:

- Google: `https://kioku.example.com/auth/google/callback`
- GitHub: `https://kioku.example.com/auth/github/callback`

開発時は `http://127.0.0.1:8080/auth/<provider>/callback` を登録します。Google の OAuth アプリをテストする場合はテストユーザーを登録してください。ログインには Docs／Drive API は不要です。

```bash
kioku login --provider google
kioku login --provider github
kioku whoami
```

`kioku login` は CLI と同じ端末のブラウザで認証する必要があります（SSH 先や別端末で開く使い方には対応しません）。

`login`・`agent login` では、標準サーバー（`https://kioku.magicians.ee`）以外への初回認証時に接続先を表示し、信頼するか確認します。承認はユーザーの `~/.config/kioku/auth/` に接続先ごとに保存し、次回から確認を省略します。別の接続先には改めて承認が必要です。未承認の接続先は、`--server ORIGIN` や `KIOKU_SERVER` で指定した場合も端末での承認が必要です。非対話実行で未承認の接続先を選ぶと、通信前に終了します。明示した接続先と `.kioku/config` が異なる場合は拒否します。通常の `pull` などは引き続き `.kioku/config` の接続先を使用します。

Google と GitHub は Kioku へのログインに使います。Google のスコープは `openid email profile`、GitHub は `read:user user:email` です。ログインは同じ端末のブラウザと loopback、state、PKCE を使います。サーバーはログイン用の資格情報を保持し、アカウント操作時の本人確認に使います。

### 同じサーバーで複数のアカウントを使う

`kioku login` をもう一度実行し、ブラウザで別のアカウントを選びます。同じ Kioku ユーザーで再認証すると、そのユーザーのログインだけが更新されます。旧版のログインは次のログイン時に引き継ぎます。新形式の認証ファイルは v0.6.1 以前の CLI では読めないため、併用するプラグインも先に更新してください。

```bash
kioku whoami
kioku project list
kioku -n company/platform pull
kioku --account me@example.com -n personal/reader pull
kioku --account me@example.com logout
```

- 複数ログイン時に `-n` と `--account` を省くと、`whoami`・`project list`・`org list` は全アカウントの結果を `account_id`・`email` 付きの配列で返します。ログインが1件のときは従来の出力形式です。
- 組織設定がなく、参加アカウントが一つなら自動で選びます。複数なら `--account` にメールアドレスかユーザー ID を指定してください。メールアドレスが重複する場合は ID を使います。指定はそのコマンドだけに適用されます。
- 別のアカウントに切り替えるには新しいセッションで `kioku --account ID -n ORG/PROJECT pull` を実行してください。既存の会話の Stop は元のアカウントでのみ送信します。旧形式の会話でアカウントを特定できない場合は送信を見送ります。

#### 組織ごとに使うアカウントを決める

`~/.config/kioku/org-accounts.json` に、サーバーごとに組織名とログインのメールアドレスまたはユーザー ID を指定できます。下の例では、両方のアカウントが同じプロジェクトに参加していても、`company/*` と `personal/*` で使い分けます。

```json
{
  "https://kioku.magicians.ee": {
    "company": "me@company.example",
    "personal": "me@example.com"
  }
}
```

`--account` を省くと、組織設定を使います。組織名は完全一致で照合します。設定したアカウントが未ログインの場合は停止します。すでに開始したセッションの送信者は変わりません。

## セッション収集

- 共有範囲は選択したプロジェクトの設定に従います。最初の Stop は利用できる履歴を先頭まで遡ります。機密ファイルと既知の秘密値は除外しますが、すべての機密情報を検出できる保証はありません。送らない作業は先に `kioku session disable` を実行してください。受理済みの情報は取り消せません。
- 同じセッションで送信を再開するときは、送信先を確認し、本人が明示的に許可したら `kioku session enable` を実行します。実行後の発言とツールの記録だけが対象です。停止前の未送信分、停止中の履歴、再開を指示した発言は送りません。送信先が未選択の場合やログの区切りを確認できない場合は停止を維持します。
- `kioku -n ORG/PROJECT session select` で同じプロジェクトを選び直すと、送信位置を維持します。同じサーバー・アカウントで別のプロジェクトを選ぶと、切り替え後の発言から送信します。切り替え前の未送信分はどちらにも送らず、受理済みの内容は元のプロジェクトに残します。切り替えに失敗すると元の選択が残るので、誤選択の場合はすぐに `kioku session disable` を実行してください。
- Claude Code は SessionStart、UserPromptSubmit、Stop を使用します。Codex ローカルは SessionStart、Stop を使用します。必要な権限は書き込みです。MCP 単独では一覧・参照・検索と CLI 認証を利用できます。
- 送信を待つのは最大約10秒です。失敗時は次の Stop でサーバーの受理位置から再試行します。Stop が発生しなかった場合や、履歴に残らなかった本文は回収できません。クラウドの動作確認手順は [CLOUD_AGENTS.md](docs/CLOUD_AGENTS.md) にあります。
- プロジェクトの最初の差分を受理すると、1時間後に生成を予約します。以降は、各回の最初の差分を受理した時点から12時間後に予約します。追加の差分が届いても予定は変わりません。`status` の `next_generate_at` で次回の予定を確認できます。`status` の `inbox_count` は未処理の差分数、`source_revision` は原資料の更新番号、`analysis_pending` は分析への未反映を示します。

- 抽出結果の形式が不正な場合、ファイル経由の生成では残予算内で1回だけ修正を試みます。抽出失敗が1件でも残ると、ローカル同期が成功しても `generate --wait` と `job wait` は異常終了します。生成ジョブ画面で理由、失敗回数、次回予定を確認できます。失敗だけでは次回の自動生成は予約されません。
- 3回の生成で連続して失敗した入力と同じセッションの後続分は自動処理から外れます。`kioku -n ORG/PROJECT generate --wait` で再処理できます。Wiki の容量超過時は別途、未処理分の破棄規則が適用されます。

## Wiki

Wiki 生成には Runner の設定が必要です。Anthropic Managed Agents を使う場合は次を設定します。3 変数は一緒に設定し、一部だけなら起動時にエラーになります。

```bash
export ANTHROPIC_API_KEY=...
export KIOKU_MA_AGENT_ID=agent_...
export KIOKU_MA_ENVIRONMENT_ID=env_...
# 任意: 0 は最新の agent バージョン。未設定の webhook は 30 秒ごとの照合で補います。
export KIOKU_MA_AGENT_VERSION=0
export ANTHROPIC_WEBHOOK_SIGNING_KEY=...
```

抽出モデルは `KIOKU_EXTRACTION_MODEL` で指定します。既定は `claude-haiku-4-5` です。分析と View は既存の生成モデルを使用します。

Wiki は slug `wiki` の削除できない View です。プロジェクト画面の右サイドバーには Wiki を先頭に View が作成順で並びます。オーナーは「＋」でほかの View を作り、Wiki を含む各 View の設定でタイトルとプロンプトを変更できます。Wiki の設定を保存するだけでは再生成せず、次に Wiki の runner が動く生成から使います。

HTML の View の出力規則は [Kioku スキルの参照文書](plugin/skills/kioku/references/view-output.md) にあります。`kioku -n ORG/PROJECT view list` と `view show SLUG` で設定や生成結果を確認でき、オーナーは `view set --prompt-file FILE SLUG` でプロンプトを保存できます。`generate --wait` は View ごとの生成状態とエラーも表示します。

Wiki を先に生成し、完全な Wiki があれば、同じジョブでほかの View を作成順に生成します。各 View は独立した runner セッションで Wiki と保存済みプロンプトを読み、検査に通った結果で前回の表示を上書きします。生成中のタイトル・プロンプトの編集ではスキップせず、各 View の入力アーカイブを作った時点の設定で公開します。View が失敗すると後の View はスキップします。[生成と予算](docs/WORKERS.md#generation-runner-type)

原資料は `source-{url-slug}-{hash}.md`、セッションの決定・要件・意図は発言者を明記した `source-session-{hash}.md` に保存します。ファイル名に日付は付けません。分析は `analysis-*.md` と `index.md`、`overview.md`、`log.md` だけを置き換えます。分析に失敗しても公開済みの原資料は残ります。

1回の送信は gzip 後32 MiB、展開後256 MiB までです。公開 Wiki が64 MiBを超えると未処理入力を破棄し、新規入力を停止します。公開したファイルは自動で削除しません。[運用と切り替え](docs/WORKERS.md)も参照してください。

## Codex / Claude Code用スキル

スキルとインストール手順は [plugin/](plugin/README.md) にあります。

## 保存構成: 管理情報はSQLite、プロジェクト情報は選択したストレージ

```text
KIOKU_DATA/
  catalog.sqlite       # アカウント・組織・権限・プロジェクト設定
  encryption.key       # 暗号鍵の環境変数が未設定なら初回生成、0600
  objects/projects/    # KIOKU_STORAGE=local の場合のみ
```

SQLite に受理位置、生成予定、ジョブ、ファイル参照を保持します。差分と Wiki の本文はオブジェクトストレージに置きます。

```bash
export KIOKU_STORAGE=s3
export S3_ENDPOINT='https://storage.example.com'
export S3_REGION='your-region'
export S3_BUCKET=kioku-projects
export S3_ACCESS_KEY_ID=...
export S3_SECRET_ACCESS_KEY=...
```

`KIOKU_STORAGE=local|s3` または `kiokud --storage=local|s3` で保存先を選択します（未指定はlocal、フラグ優先）。保存ディレクトリも未指定なら `./data/objects/` を使います。localではS3設定を拒否し、s3では資格情報の不足を拒否します。保存先障害時の自動切り替えはありません。S3を使う場合は `KIOKU_STORAGE=s3` を明示してください。S3互換サービスの違いは `S3_ENDPOINT`・`S3_REGION` などの設定値で指定します。設定変更はデータ移行を行わないため、既存データの切り替えには停止・データ移送・カタログの保存先情報の整合が必要です。旧 `cache/` は使用しません。

事前作成した非公開の `S3_BUCKET` に、`projects/<project-id>/` プレフィックスでデータを保存します。バケット名とルートはSQLiteに記録します。S3 の資格情報は対象バケットの Object Read & Write に限定できます。バケットの作成・削除はアプリでは行いません。

```text
<project-bucket>/projects/<project-id>/
  .kioku/inbox/<id>.json       # 抽出までの一時入力
  .kioku/jobs/                 # 実行用アーカイブ
  .kioku/wiki/                 # ハッシュで識別した公開本文
  .kioku/views/                # 公開 View
```

SQLite と本文は一緒にバックアップします。処理済みの本文は参照を解除し、未参照のオブジェクトを定期回収します。

## 旧データ・バックアップ

旧環境の未処理入力と実行中ジョブを解消し、停止してから、複製上で `kiokud -prepare-session-wiki` を試してください。既存の原資料本文を維持し、名前と参照を変更して初回の分析対象にします。手順は [運用ガイド](docs/WORKERS.md) にあります。

カタログ（`catalog.sqlite`）は Litestream などで継続的に複製します。手元で一回だけ写しを取るときは、稼働中でも `sqlite3 /var/lib/kioku/catalog.sqlite "VACUUM INTO '/var/backups/kioku/catalog.sqlite'"` を使えます。本文はS3に残り、過去のSQLiteを復元しても新しいプロジェクトデータを巻き戻しません。暗号化キーとS3接続設定は別途復元してください。自動生成した `encryption.key` もSQLiteの写しには含まれないため、別途保管・復元が必要です。

詳しい保存境界と障害復旧は [WORKERS.md](docs/WORKERS.md) を参照してください。

## 運用・削除・接続確認

```bash
kioku -n "$NAMESPACE" project usage
kioku -n "$NAMESPACE" project audit                  # owner のみ
kioku -n "$NAMESPACE" project delete --yes           # owner: プロジェクトを削除
```

プロジェクト削除は実行・資格情報の片付けを待ち、途中失敗時にも同じコマンドで再実行できます。取得済みのローカルコピーや外部バックアップは遠隔消去できません。

kiokud は1時間ごとに未参照の本文を含むオブジェクトを回収し、期限切れのセッションと招待を消し、完了／失敗ジョブを30日、監査履歴を90日で整理します。オブジェクトストアの旧バージョンは、プロバイダー側でも保持・削除を設定します。

Wiki の容量（64 MiB）と待機ジョブ数（20）はプロジェクトごとに制限します。リクエスト数は接続元 IP ごとに600回／分に制限し、認証開始は20回／分です。転送ヘッダーを信用せず実接続元を使うため、プロキシ経由では入口側の制限も設定します。

`GET /healthz` はメタデータの正常性を確認します。構造化アクセスログに認証トークン・招待トークン・クエリは出力しません。Prometheus形式の `GET /metrics` は `KIOKU_METRICS_TOKEN` をBearerで要求し、未設定なら利用できません。

## Docker イメージ

既定のDockerイメージは非rootで動作し、ブラウザを含みません。永続ボリュームとTLS終端が必要です。ブラウザを導入する追加イメージや設定はありません。

```bash
docker build -t kioku .
docker run --rm -p 8080:8080 --env-file .env -v kioku-data:/data kioku
```

S3互換ストレージを保存先として使えます。Cloudflare ContainersやCloud RunのエフェメラルディスクをSQLiteの保存先にするとデータを失うため、この構成をそのまま配置してはいけません。デプロイ先はSQLiteを永続化できる単一サーバを前提とします。

## 検証

```bash
go test -race ./...
go vet ./...
golangci-lint run ./...
go build ./...
```

`golangci-lint` は CI と同じ `v2.15.0` を使い、設定はリポジトリ直下の `.golangci.yml` にあります。

差分の受理、認可、抽出と分析の境界、再起動、容量制限、GC と公開を検証します。

Google／GitHub のログインと Managed Agents はモック、S3 は TLS テストサーバーで検証します。実サービスのログインと生成は、各アプリの登録と資格情報を設定して手順書の実セッションで検証してください。ローカルテストは実サービスの検証を含みません。

### Web 画面の比較

ローカルと CI は同じ [Linux arm64 コンテナ](tools/screenshots/Dockerfile)を使います。Debian trixie、Go 1.27.3、Chromium `156.0.8078.114-1~deb13u1`、日本語フォント `1:20240730+repack1-1` を固定しています。ローカルでは arm64 をネイティブに実行できる Docker を使ってください。

```bash
make screenshots                      # 現在のチェックアウトを 130 枚撮影し、DOM を検証
make screenshots-diff BASE=main        # 同じコンテナで main と撮り比べる（BASE の既定値は main）
make screenshots-diff BASE=HEAD~1      # 直前のコミットと撮り比べる
```

撮影画像はコミットしません。既定では実行ごとに `bin/.screenshots/` の下に保存します。単独撮影の保存先を変えるには `KIOKU_SCREENSHOT_OUT` を指定してください。

比較ではシステムの一時ディレクトリに BASE の worktree を作り、終了時に削除します。BASE に撮影テストがなければ、現在のチェックアウトのみ撮影します。比較先の `index.html` と `changed=N same=M missing=K` が出力されます。画像の差分はレビュー用です。撮影枚数、DOM、代替書体、View 作成の検証は失敗するとテストが落ちます。

CI では push 直前のコミット、または対象 ref の親コミットと比較します。画像と比較レポートは `web-screenshots-*` アーティファクト、比較の集計はジョブサマリーで確認できます。

## Organizations

Named projects use `organization/project`:

```bash
NAMESPACE=acme/platform
kioku org create acme
kioku -n "$NAMESPACE" project create --description "Platform development"
kioku -n "$NAMESPACE" pull
```

The web path is `/acme/platform`. `-n ORG/PROJECT` selects the projects.json path for the same server and namespace, or `~/.local/share/kioku/projects/ORG/PROJECT`, and creates it with mode 0700 if needed. The CLI records it in `~/.config/kioku/projects.json`; `.kioku/config` in that directory stores the server and namespace. Combine `-C DIR` with `-n ORG/PROJECT` to use an existing directory. Create requires `-n`. Join uses cwd or `-C DIR` and rejects `-n`. Command flags must precede positional arguments. Server-side project IDs and bucket mappings remain internal. Public project API paths use `/api/projects/<organization>/<project>`, and responses identify projects by `namespace`.

## Cloud operations and releases

- [Releases](docs/RELEASES.md): one version for the server, the CLI and the plugin; a version bump in `plugin.json` makes the release; macOS/Linux amd64/arm64 archives and checksums.
- [Project-scoped cloud agents](docs/CLOUD_AGENTS.md): expiring read/write credentials, origin pinning, revocation, and the separate VM/container sandbox boundary.
- [Claude connector](docs/CLOUD_AGENTS.md#claude-connector): select the Kioku projects to share at consent, then read and search their wikis through MCP tools in claude.ai chat. For CLI access, exchange a one-time login code, then run `kioku -n "$NAMESPACE" pull`.
- [Account administration](docs/ACCOUNT_ADMIN.md): session revocation, provider management, safe ownership handoff and account deletion.
- [Generation worker architecture](docs/WORKERS.md): durable queue, one generation worker, and independent cleanup maintenance.


CLI API requests send `Kioku-Client-Version`. The server rejects missing or older versions with 426; this release requires 0.1.0. Browser sessions and MCP are exempt. Upgrade the server, CLI and plugin together. Development builds marked `dev` bypass the version gate. No compatibility aliases are provided.

## CLI と skills の責務

CLI（コマンドラインの操作ツール）は `-n ORG/PROJECT` で保存先を選び、1プロジェクトを操作します。接続先は `--server URL`、`KIOKU_SERVER`、既定の `https://kioku.magicians.ee` の順で決めます。CLI は `~/.config/kioku/projects.json` の同じ server・namespace（organization/project 形式のプロジェクト名）の path を使い、項目がなければ `~/.local/share/kioku/projects/<organization>/<project>` を使います。保存先がなければ CLI が0700で作ります。

```sh
kioku -n "$NAMESPACE" pull        # CLI が保存先を作り、参加確認後に紐づけて取得
kioku -n "$NAMESPACE" status   # どの作業ディレクトリからでも同じ対象を参照
```

紐づけとは、CLI が保存先の `.kioku/config` に接続先と namespace を書き、そのディレクトリを1プロジェクトに結ぶことを指します。親ディレクトリは探索しません。既存の紐づけが接続先や namespace と異なる場合、CLI は設定を書き換えずに止まります。未紐づけでは pull、認証用コマンド、project create を使えます。それ以外では CLI が先に `kioku -n "$NAMESPACE" pull` を実行するよう案内します。

`kioku -n "$NAMESPACE" project create --description "プロジェクトの説明"` はクラウドにプロジェクトを作り、保存先へ紐づけます。create は `-n` を必須とし、pull と create は namespace の位置引数を受け付けません。`-n` を省略すると、CLI は cwd（作業ディレクトリ）か `-C DIR` の `.kioku/config` を使います。`project join INVITE_URL` は cwd か `-C DIR` へ紐づけ、`-n` を受け付けません。create と join は既存設定があればクラウド操作の前に止まります。参加済みのプロジェクトには pull を使います。

ユーザーが保存先を明示した場合、スキルは `kioku -C DIR -n "$NAMESPACE" pull` を使います。DIR は既存ディレクトリを指定し、未紐づけか同じ接続先・namespace への紐づけを必要とします。以後も全プロジェクト操作で `-n "$NAMESPACE"` を使い、明示した保存先を使う操作では `-C DIR` を併用します。

CLI は create・join・pull・agent login の紐づけ成功時と、毎回の pull で projects.json に項目を足します。project delete の成功時は項目を消します。同じ server・namespace の既存 path は変えず、別の場所へ紐づけた場合は既存 path を stderr（標準エラー出力）に示します。create・join・pull は `--description TEXT` で説明を保存します。join ではフラグを招待 URL の前に置きます。ファイルを0600、作成する設定ディレクトリを0700にします。JSON をデコードできない、path が絶対パスでない場合は、ファイル名を示して止まります。projects.json の書き込みだけに失敗した場合は終了コード0で警告します。登録失敗には次の pull、削除失敗にはファイルの修復と該当項目の削除を案内します。

CLI が認証を `~/.config/kioku/auth/<server-hash>.json` に接続先別で保存します。プロジェクト設定に認証情報は保存しません。login は認証だけを行います。プラグイン（[plugin/](plugin/README.md)）は会話内の対象選択、取得タイミング、複数プロジェクトの巡回、結果の説明を担当します。スキルは projects.json を読むだけにします。新規作成時や description がない時は、スキルがプロジェクト名・会話・Wiki から説明案を作り、ユーザーの確認か修正を受けて `--description` で渡します。

### ローカル配置と取得

- `wiki/`: 保存先直下の読み取り専用ミラー。取得時にローカル編集を上書きし、サーバーの一覧から消えた生成ファイルを削除します。
- `.kioku/`: config、ファイル更新ロック。config は server と namespace のみを保存し、Git で共有できます。

設定の初回作成では、既存の管理対象ディレクトリにファイルがあれば紐付けを拒否します。config がある場合、`wiki/` は管理対象のミラーとして扱うため、独自資料は置かないでください。管理対象の symlink も拒否します。公開・取得ともページ単位の順次反映なので、新旧混在を許容します。部分失敗でも成功したページは残ります。復旧後の pull は実ファイルとサーバーの一覧を比較して再同期します。前回の取得 revision や同期未完了状態はローカルに保存せず、status にも表示しません。

### 取得結果

`kioku -n "$NAMESPACE" pull` は通常の結果を stdout に出力します。変更がなければ「最新です」と表示します。失敗は stderr と非ゼロ終了で報告し、部分成功したファイルは残ります。

### プラグインの運用

[Claude プラグイン](plugin/README.md) と [Codex プラグイン](codex-plugin/README.md) のフックを確認してください。

旧コマンドは削除し、互換エイリアス・旧設定へのフォールバックは提供しません。

Namespaceのorg名・project名はそれぞれ1〜63文字のASCII小文字英数字と単一ハイフンに限定し、先頭・末尾は英数字とします（例: `acme/team-wiki`）。

### Claude Managed Agents runner

`KIOKU_RUNNER=claudemanaged` explicitly selects Anthropic Managed Agents for
operator-key generation and requires `ANTHROPIC_API_KEY`, `KIOKU_MA_AGENT_ID`,
and `KIOKU_MA_ENVIRONMENT_ID`. See [runner configuration](docs/WORKERS.md#generation-runner-type).

自分の生成用 API キーを使う場合は kiokud をセルフホストします。利用者ごとの
キー登録画面・API はありません。サーバー設定例:

```bash
export KIOKU_RUNNER=claudemanaged
export ANTHROPIC_API_KEY=...
export KIOKU_MA_AGENT_ID=agent_...
export KIOKU_MA_ENVIRONMENT_ID=env_...
export KIOKU_BASE_URL=https://kioku.example.com
kiokud
```

Agent と Environment は同じ API キーでアクセスできるワークスペースに事前作成します。
そのワークスペース専用の API キーを使います（サーバー設定には workspace ID の指定はありません）。
Agent の system には次のプレースホルダを設定します。

```text
kiokud sends this agent's system prompt with every session. A session without that override must do nothing and end.
```

| 手順 | 操作 |
| --- | --- |
| S1 | console または `ant` で Agent を作成する（`POST /v1/agents`）。model は任意、system は上記の文、tools は不要。 |
| S2 | Environment を作成する（`POST /v1/environments`）。cloud 環境で [`limited` で許可ホストを空にする](docs/WORKERS.md#job-credential-and-network-policy)。 |
| S3 | `KIOKU_MA_AGENT_ID` と `KIOKU_MA_ENVIRONMENT_ID` に作成した ID を設定する。 |
| S4 | kiokud を再起動する。起動ログの `sha256` で使っている文を確認する。 |

Environment の package managers と MCP servers は無効にし、デプロイごとに別の Environment を作成します。kiokud は各実行前に設定をAPIから読み戻し、外向き通信を許可する環境では生成を開始しません。旧版から切り替える前に稼働中のジョブと後片付けを完了させ、新しい環境のIDを設定してください。

kiokud はセッションごとに `agent_with_overrides` で system、model（指定時）、固定 tools を送信し、`mcp_servers` と `skills` は空配列で置き換えます。Agent 側に追加したツール設定は使いません。`KIOKU_MA_AGENT_VERSION` に値があれば version も送信します。Agent の console は system のプレースホルダを表示するので、実際の文は kiokud の起動ログで特定します。

通常の OAuth・ストレージ設定は [Self-hosting](#self-hosting) を参照してください。

CLI は `kioku --server https://kioku.example.com login` で接続し、
`kioku -n "$NAMESPACE" --server https://kioku.example.com pull` で作業先を設定します。
生成予算はサーバーのセッション上限以内で指定できます。指定しない場合はサーバー上限を使います。

### 生成プロンプトと MCP の説明

生成プロンプトと MCP の説明は [prompts/](prompts/) のファイルをバイナリに埋め込んだものです。変えるときはファイルを編集してビルドし直します。

| ファイル | 内容 |
| --- | --- |
| [wiki-agent.system.md](prompts/wiki-agent.system.md) | system 本文全体と、任意の YAML frontmatter の `model`。 |
| [wiki-agent.user.md](prompts/wiki-agent.user.md) | 最初の user message 全体。 |
| [wiki-agent.default-prompt.md](prompts/wiki-agent.default-prompt.md) | 既定の Wiki の prompt。Wiki の prompt を保存していないプロジェクトで、Wiki の View の prompt と WIKI.md に使う。 |
| [mcp-server.yaml](prompts/mcp-server.yaml) | `instructions`、ツールとプロパティの説明。 |

model は文字列、または必須の `id` と任意の `effort`、`speed`、`inference_geo` を持つ map です。各値は文字列で、テンプレート展開はしません。

```yaml
---
model:
  id: claude-opus-5-5
  effort: high
  speed: standard
  inference_geo: us
---
```

MA は指定された model を送信し、省略時は Agent 側の model を使います。model の文字列指定や effort を省いた map は、MA 側の effort をモデル既定に戻し、省略した inference_geo を消します。維持したい値は map に明示してください。exec は model の id だけを使い、他のフィールドがあれば起動時に警告を1件出します。exec で model を省略すると起動しません。

起動ログは4ファイルそれぞれに `sha256` を出します。ハッシュは有効な内容の JSON 表現から計算します（system は model を含み、user はテンプレート本文とデプロイ変数を含み、MCP は解析後）。`wiki-agent.default-prompt.md` だけは BOM を除いた本文のバイト列から計算します。本文自体はログに出しません。

起動済みの MA セッションは作成時の文を使い続け、新しい生成ジョブは新しい文を使います。作成結果が不明な attempt は既存セッションを検索し、別の文で作り直しません。exec は従来どおり再起動で停止します。MCP は `listChanged` を通知しないため、client は再接続まで古い説明を使う場合があります。既定の `instructions` はありません。

MA がセッション作成を4xxで拒否すると `session create rejected status=... type=...` を記録します。429 は既存の一時エラー扱いを維持し、それ以外の4xxは attempt を失敗させます。プロバイダーのエラー本文はログに出しません。

## Codex plugin

[Codex plugin](codex-plugin/README.md) bundles the skill, SessionStart and Stop hooks, and matching CLI. Release archives can be installed from a local marketplace without adding Kioku to PATH.
