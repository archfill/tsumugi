# tsumugi — AI 開発ガイド

方針の正本は `docs/adr/0015-v2-report-channel-go-rewrite.md`。判断軸は `docs/VISION.md`、状況と次の順番は `docs/ROADMAP.md`。
ADR-001〜014（Superseded）と `docs/research/` は履歴で、現行の挙動の根拠にしない。


## 置き場と依存の向き

`cmd → mcpserver / hookhttp / ui / auth → report / hook → redact / store → config`（下へだけ向かう。`internal/` に閉じる）。
`cmd/tsumugi-hook → hookcli → redact / hookapi`（server のコードには依存しない。`hookapi` は HTTP の JSON の型だけ）

| 場所 | 役割 |
| --- | --- |
| `cmd/tsumugi-server` | `serve`、`agent add/list/revoke`。配線だけ |
| `cmd/tsumugi-hook` | hook 用の実行ファイル（`session-start`・`user-prompt`・`stop`）。薄い main だけ |
| `internal/config` | 環境変数（`TSUMUGI_LISTEN`、`TSUMUGI_UI_LISTEN`、`TSUMUGI_DB`、`TSUMUGI_REPORT_EVERY_TURNS`） |
| `internal/store` | SQLite、migration（`migrations/*.sql` を順に当てる）、クエリ |
| `internal/auth` | token の発行と Bearer の検証 middleware |
| `internal/report` | 報告・作業の use case と入力の検証 |
| `internal/mcpserver` | MCP のツール定義と use case への受け渡しだけ |
| `internal/hook` | hook の use case（session の登録、turn の保存、Stop の block 判定、始めの context） |
| `internal/hookhttp` | `/hook/*`（Bearer 必須）の受け渡しだけ |
| `internal/hookapi` | `/hook/*` の JSON の型（server と `tsumugi-hook` で共有） |
| `internal/hookcli` | `tsumugi-hook` の本体。失敗しても exit 0・出力なし、ログは `~/.cache/tsumugi/hook.log` |
| `internal/ui` | 読むだけの画面（`html/template` と htmx を embed。`templates/`・`static/`）。書き換えの操作は作らない |
| `internal/redact` | 秘密を `[REDACTED:<種類>]` に置き換える。hook が送る前と server が保存する前の両方で通す |

- 入力の検証は `report` に置く。`mcpserver` に判断を足さない
- 画面は `TSUMUGI_UI_LISTEN`（既定 `:8081`、空なら出さない）の別の待ち受けで配り、ログインを持たない。**画面の待ち受けは forward-auth（traefik-forward-auth）の後ろ以外に出さない**。`/mcp`・`/hook` の待ち受け（`TSUMUGI_LISTEN`）には画面を載せない
- 画面は CSP（`script-src 'self'; style-src 'self'`）を付ける。インラインの script・style と `template.HTML` を使わない。`static/htmx.min.js` は npm の `htmx.org` の `dist/htmx.min.js` をそのまま置く（書き換えない）
- 「誰から」は token から決める。ツールの入力で名乗らせない
- DB の変更は `store/migrations/` に番号付きの SQL を足す。適用済みのものは書き換えない
- SQLite は cgo なし（`modernc.org/sqlite`）。クロスビルドは `CGO_ENABLED=0`

## 配布

- イメージ: `docker build .`（build は `golang:1.27-bookworm`、実行は `distroless/static-debian12:nonroot`、cgo なし）。entrypoint は `tsumugi-server`、既定の引数は `serve`
- 待ち受け: `:8080` が API（`/mcp`・`/hook/*`・`/healthz`、Bearer 必須は `/healthz` 以外）、`:8081` が画面（ログインなし。forward-auth の後ろ以外に出さない）
- 環境変数（イメージの既定）: `TSUMUGI_DB=/data/tsumugi.db`、`TSUMUGI_LISTEN=:8080`、`TSUMUGI_UI_LISTEN=:8081`。`/data` は volume にして永続化する。`TSUMUGI_REPORT_EVERY_TURNS` は既定 5
- `serve` は DB のディレクトリに書けないとき、その旨を出して止まる
- health check は compose 側で `tsumugi-server healthcheck`（`TSUMUGI_LISTEN` のポートの `/healthz` を 2 秒で叩き、200 で exit 0）。distroless に curl が無いため
- agent の token は `tsumugi-server agent add --harness <name> --device <name>`（値は 1 回だけ表示。ここにもコミットにも書かない）

## 端末の設定

端末の設定は手で足す（このリポジトリでは変えない）。環境変数は `TSUMUGI_URL`（server の API 側、例 `https://<host>`）と、token は次の順で探す: `TSUMUGI_TOKEN` → `TSUMUGI_TOKEN_FILE`（ファイルのパス、`~` を展開）→ `~/.config/tsumugi/token`（権限 600）。
URL か token が無ければ何もしない。失敗しても作業は止めない（exit 0・出力なし）。

Claude Code（`~/.claude/settings.json`）:

```json
{"hooks": {
  "SessionStart":     [{"hooks": [{"type": "command", "command": "tsumugi-hook session-start", "timeout": 5}]}],
  "UserPromptSubmit": [{"hooks": [{"type": "command", "command": "tsumugi-hook user-prompt", "timeout": 5}]}],
  "Stop":             [{"hooks": [{"type": "command", "command": "tsumugi-hook stop", "timeout": 5}]}]
}}
```

Codex（`~/.codex/hooks.json`。形は同じ。初回は `/hooks` で trust する）:

```json
{"hooks": {
  "SessionStart":     [{"matcher": "startup|resume", "hooks": [{"type": "command", "command": "tsumugi-hook session-start", "timeout": 5}]}],
  "UserPromptSubmit": [{"hooks": [{"type": "command", "command": "tsumugi-hook user-prompt", "timeout": 5}]}],
  "Stop":             [{"hooks": [{"type": "command", "command": "tsumugi-hook stop", "timeout": 5}]}]
}}
```

MCP（hook と同じ token を使う）:

```
# Claude Code
claude mcp add --transport http tsumugi "$TSUMUGI_URL/mcp" --header "Authorization: Bearer $(cat ~/.config/tsumugi/token)"
```

```toml
# Codex（~/.codex/config.toml）。token は環境変数から読ませる
[mcp_servers.tsumugi]
url = "https://<host>/mcp"
bearer_token_env_var = "TSUMUGI_TOKEN"
```

`stop` は block しないとき `{}` を出す（Codex は Stop の標準出力に JSON を求め、Claude Code も `{}` は決定なしとして読む）。

## 検証

```
gofmt -l .            # 空であること
go vet ./... && go test ./...
go build ./cmd/tsumugi-server
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/tsumugi-server
GOOS=darwin GOARCH=arm64 go build ./cmd/tsumugi-hook
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/tsumugi-hook
```

## 進め方

- 同一 working tree でコードを書く agent は原則 1 体。並列の subagent は探索・レビュー・テストなど read-heavy な作業に使う
- 設計判断（依存の向き、DB の形、公開する面）を変えるときは ADR を足すか更新する。ステータスの更新先は ADR だけ
- commit は Conventional Commits。`--no-verify` で hook や CI を飛ばさない
- この repo は public。自宅や社内の環境の名前（ホスト名・IP・内部のドメイン・保管庫名）、token、脆弱性の詳細を、コード・文書・コミットに書かない。例は `<host>` のように伏せる
