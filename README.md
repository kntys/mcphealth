# mcphealth

MCPクライアントの設定ファイルを読み、接続しているMCPサーバーごとに次の項目を**一覧にする** Go 製の単一バイナリCLIです。外部への依存はなく、標準ライブラリだけで書いています。

| 項目 | 取得方法 | 既定で出るか |
|---|---|---|
| サーバー名・接続方式（stdio / http / sse） | 設定ファイル | 出る |
| 設定ファイルに平文で入っていそうな鍵 | 設定ファイル（env, args, headers, URLのクエリ） | 出る |
| ツール数 | `tools/list` | `--connect` を付けたとき |
| ツール定義のトークン量の目安 | `tools/list` の JSON バイト数 ÷ 4 | `--connect` を付けたとき |
| `readOnlyHint` / `destructiveHint` の付き方 | `tools/list` の annotations | `--connect` を付けたとき |
| 名前が書き込み・削除系に見えるのに `destructiveHint: true` が無いツール（ヒントなしと、作者が非破壊的と明記したものを分けて数える） | ツール名を単語に分けて照合 | `--connect` を付けたとき |

> この出力はレビューのための一覧です。安全性を保証・判定するものではありません。列が空でも、そのサーバーが安全だという意味にはなりません。

## 導入

### macOS / Linux

お使いの環境に合う名前を選び、ダウンロードして展開します。

| 環境 | ファイル名 |
|---|---|
| Mac（Apple シリコン） | `mcphealth-darwin-arm64` |
| Mac（Intel） | `mcphealth-darwin-amd64` |
| Linux（x86-64） | `mcphealth-linux-amd64` |
| Linux（ARM64） | `mcphealth-linux-arm64` |

```sh
name=mcphealth-darwin-arm64
curl -fLO "https://github.com/kntys/mcphealth/releases/latest/download/$name.tar.gz"
tar -xzf "$name.tar.gz" mcphealth
./mcphealth
```

バイナリには Apple の公証を付けていません。ブラウザでダウンロードすると macOS が起動を止めることがあります。その場合は、上のように `curl` で取り直すか、`checksums.txt` で中身を確かめたうえで `xattr -d com.apple.quarantine mcphealth` を実行してください。

### Windows

[リリースページ](https://github.com/kntys/mcphealth/releases/latest)から `mcphealth-windows-amd64.zip`（ARM 版 Windows は `arm64`）をダウンロードして展開し、PowerShell で `.\mcphealth.exe` を実行します。

### Go がある場合

```sh
go install github.com/kntys/mcphealth@latest
```

## 使い方

```sh
./mcphealth                      # 既定の場所の設定ファイルを読む（サーバーは起動しない）
./mcphealth --connect            # 各サーバーに接続して tools/list を読む
./mcphealth --config path/to/mcp.json --json
```

`--connect` は、設定に書かれた stdio コマンドを**実際に起動**し、URL にもリクエストを送ります。起動したプロセスは、`npx` などが起動した子プロセスも含めて、一覧を取ったあと終了させます。接続に失敗したときは、サーバーのエラー出力から原因らしい行を表示します。鍵らしい部分は伏せますが、簡易的な判定です。

接続時には、`command`・`args`・`env`・`url`・`headers` に書かれた `${VAR}`、`${VAR:-既定値}`、`${env:VAR}` を環境変数の値に置き換えます。未設定で既定値も無い変数は書かれたまま渡し、接続に失敗したときに変数名を表示します。`ANTHROPIC_API_KEY` や `NPM_TOKEN` など一部の認証情報は、リモートサーバーの `url` と `headers` では空として扱い、送りません。

### `--json` の伏せ字

`env` と `headers` に直接書かれた値と、URL のクエリの値は、鍵らしいかどうかに関わらず `[redacted]` にします。`args` と URL のパスは、鍵らしい部分だけを伏せます。`${VAR}` のような参照はそのまま出します。`args` などの判定は簡易的なものなので、出力を人に渡す前に目を通してください。ホームディレクトリは、表でも JSON でも `~` と表示します。

### 既定で読む設定ファイル

- Claude Desktop: `~/Library/Application Support/Claude/claude_desktop_config.json`（macOS）、`%APPDATA%\Claude\...`（Windows）、`~/.config/Claude/...`（Linux）
- Claude Code: `~/.claude.json`（トップレベルと `projects.<path>.mcpServers`）、カレントディレクトリの `.mcp.json`
- Cursor: `~/.cursor/mcp.json`、カレントディレクトリの `.cursor/mcp.json`
- VS Code: ユーザー設定の `Code/User/mcp.json`、カレントディレクトリの `.vscode/mcp.json`
- GitHub Copilot: `~/.copilot/mcp-config.json`

コメントと末尾のカンマがある JSON も読めます。

## 出力例

```
CLIENT  SERVER      TRANSPORT  TOOLS  ~TOKENS  HINTS ro/destr/non-destr/none  WRITE-LIKE no-hint/non-destr  PLAINTEXT SECRETS
custom  everything  stdio      13     1240     9/0/4/0                        0/0                           1
custom  filesystem  stdio      14     2020     10/3/1/0                       0/1                           0
```

`HINTS` の4つの数字は、左から次の数です。
1. `readOnlyHint: true` のツール
2. `destructiveHint: true` が明示されたツール
3. `destructiveHint: false` が明示されたツール
4. どちらのヒントも無いツール

## 制約

- トークン量は「JSON バイト数 ÷ 4」による概算です。実際のトークナイザーで数えた値ではありません。また、クライアントによって送り方が違います。
- 書き込み・削除系かどうかは名前だけで判定しています。`image_place` や `undo` のように、判定語に無い名前は見落とします。誤検出もあります。主な目安には、どちらのヒントも無いツールの数（`HINTS` の4番目）を使ってください。
- 鍵の検出は、既知の鍵の形式と、変数名（`*_TOKEN` など）を使った簡易判定です。`${VAR}` 形式の参照やプレースホルダーは対象外にしています。場所と理由だけを示し、値は1文字も表示しません。
- 旧方式の SSE（`type: "sse"`）への接続と OAuth 認証が必要なリモートサーバーには、まだ対応していません。
- Claude Code のプラグインや claude.ai のコネクタとして追加したサーバーは、設定ファイルに書かれていないため一覧に出ません。
- VS Code の `${input:...}` は値を尋ねる仕組みなので、`--connect` では展開しません。`envFile` も読みません。
- VS Code の既定以外のプロファイルや Windsurf などの設定は、まだ読みません。`mcpServers` か `servers` キーの JSON なら `--config` で指定できます。

## テスト

```sh
go test ./...
```

`--connect` のテストでは、テストバイナリ自身を偽の stdio MCP サーバーとして起動し、ページングとヒントの集計を確かめています。

`scripts/build-release.sh v0.2.0` で配布用のファイルを `dist/` に作れます。`v` で始まるタグを push すると、GitHub Actions が同じものを作り、下書きのリリースに添付します。

## ライセンス

[MIT](LICENSE)
