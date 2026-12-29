# Kioku plugin for Claude

会話の対象と取得タイミングを管理するプラグイン。
CLI（コマンドラインの操作ツール）が保存先を選び、1プロジェクトを操作する。
CLI は接続先と namespace（organization/project 形式のプロジェクト名）を `.kioku/config` に置き、保存先を `~/.config/kioku/projects.json` に記録する。

## セッションと共有

Claude Code の Local と Cloud は同じプラグインを使います。SessionStart で CLI を準備し、再開時には選択状態を復元します。UserPromptSubmit は未選択時にプロジェクトを選び、選択後は Wiki の参照先を案内します。親の Stop で本文の差分を同期送信します。子の Stop は送信しません。

会話とツールのテキストは、最初の送信時に過去の履歴を含めてプロジェクトの共有範囲で扱われます。送らない作業では先に `kioku session disable` を実行してください。`kioku -n ORG/PROJECT session select` で同じプロジェクトを選び直すと送信位置を維持します。同じサーバー・アカウントで別のプロジェクトを選ぶと、その後の発言だけを送ります。本人が選択中のプロジェクトへの送信再開を明示的に許可したら、同じセッションで `kioku session enable` を実行できます。実行後の記録だけを送ります。受理済みデータは取り消しません。

Artifact の publish 成功時は公開 URL を記録します。作成に使った HTML（`.html` または `.htm`）が作業ディレクトリ内にあり、publish の入力と成功結果のパスが一致した場合は、Stop がその本文を読み、機密情報のフィルターを通して共有します。公開後に更新したファイル、シンボリックリンク、8 MiB を超えるファイルは読み込み対象外です。公開 URL からの再取得は行いません。

認証と選択には [Kioku Skill](skills/kioku/SKILL.md) を使います。手順と制約は [クラウドの運用](../docs/CLOUD_AGENTS.md) にあります。

## Connector login（ローカル・クラウド共通）

対象サーバーの `/mcp` を Claude の connector に接続する。
既定は `https://kioku.magicians.ee/mcp`。
local mode の namespace はユーザー指定、作業ディレクトリの `.kioku/config`、projects.json の description から確定する。
認証前の `project list` は不要。

スキルは `whoami` の `agent_id` を確認する。人の認証が有効なら使い続ける。
人の認証がなく、有効な agent 認証があれば、agent 認証を使う。
有効な認証がないクラウドセッションでは connector login を使う。
ローカル端末では人に `!` 付きのログインを頼み、完了を待つ。Claude は login を実行しない。
`!` が使えない環境（Claude Desktop や Cowork など）では connector login を使う。
人の認証がある状態で人が connector login を頼んだ場合は、`kioku logout` が人のセッションを終えることを説明し、同意を得てから logout する。

connector login は `cli_login_code` → `kioku -n "$NAMESPACE" agent login CODE` → pull の順で進む。
コードは60秒・一度限り。CLI は24時間の agent 認証を保存する。
対象1プロジェクトを pull する。CLI が projects.json に項目を足す。全件巡回はしない。
人の認証ファイルはコピーしない。
詳しい判定は [connector.md](skills/kioku/references/connector.md) を参照する。

## CLI のバージョンとリリース

プラグインのバージョン `X.Y.Z` が、取得する CLI のバージョン `vX.Y.Z` を決める。
フックは `https://github.com/mash/kioku/releases/download/vX.Y.Z/` から `SHA256SUMS.txt` とアーカイブを取得する。
`SHA256SUMS.txt` にアーカイブの行がちょうど1つあり、その値が小文字の16進数64文字で、アーカイブの SHA-256 と一致するときだけ CLI を差し替える。
リリースは次の順に進める（[RELEASES.md](../docs/RELEASES.md)）。

1. リポジトリの `release` スキルで `.claude-plugin/plugin.json` の `version` を上げる。
   スキルは `release/vX.Y.Z` で commit を作り、`main` にマージする。
2. `main` を push すると、`release.yml` が tag `vX.Y.Z` を作り、リリースを公開する。

スキルやプロンプトの文だけを変えた場合も、ユーザーに届けるにはバージョンを上げる。
`-n` を使うこのスキルは、対応する CLI のリリースと一緒に配布する。

`KIOKU_CLI_DOWNLOAD_BASE` はローカル fixture 用のテスト専用設定とする。

macOS の初回確認（`<path>` はインストールした `kioku`）: `xattr -l <path>`、`<path> version`。

## Codex / プラグインなし

```sh
mkdir -p ~/.agents/skills
cp -R skills/kioku ~/.agents/skills/
```

既存ファイルがあれば差分を確認する。
`rules/kioku.md` を読み、必要な自動記録規則を AGENTS.md に統合する。
スキルの「プラグインなし」に従い、PATH の `kioku` をコマンド名に使う。
対象選択、認証、pull、projects.json の参照はプラグインと同じ手順を使う。

## 検証

```sh
sh -n hooks/kioku.sh
python3 -m unittest discover -s tests
KIOKU_TEST_BINARY=/absolute/path/to/kioku python3 -m unittest discover -s tests
KIOKU_BIN=/absolute/path/to/kioku python3 -m pytest -q tests/test_hooks.py
```

旧コマンド・互換エイリアスは用意しない。
プラグインは自分と同じバージョンの CLI を使う。
