# tsumugi v2（Go）

方針の正本は `../docs/adr/0015-v2-report-channel-go-rewrite.md`。v1（TypeScript、`../apps`・`../packages`）には触らない。

## 置き場と依存の向き

`cmd → mcpserver / hookhttp / auth → report / hook → redact / store → config`（下へだけ向かう。`internal/` に閉じる）。
`cmd/tsumugi-hook → hookcli → redact / hookapi`（server のコードには依存しない。`hookapi` は HTTP の JSON の型だけ）

| 場所 | 役割 |
| --- | --- |
| `cmd/tsumugi-server` | `serve`、`agent add/list/revoke`。配線だけ |
| `cmd/tsumugi-hook` | hook 用の実行ファイル（`session-start`・`user-prompt`・`stop`）。薄い main だけ |
| `internal/config` | 環境変数（`TSUMUGI_LISTEN`、`TSUMUGI_DB`、`TSUMUGI_REPORT_EVERY_TURNS`） |
| `internal/store` | SQLite、migration（`migrations/*.sql` を順に当てる）、クエリ |
| `internal/auth` | token の発行と Bearer の検証 middleware |
| `internal/report` | 報告・作業の use case と入力の検証 |
| `internal/mcpserver` | MCP のツール定義と use case への受け渡しだけ |
| `internal/hook` | hook の use case（session の登録、turn の保存、Stop の block 判定、始めの context） |
| `internal/hookhttp` | `/hook/*`（Bearer 必須）の受け渡しだけ |
| `internal/hookapi` | `/hook/*` の JSON の型（server と `tsumugi-hook` で共有） |
| `internal/hookcli` | `tsumugi-hook` の本体。失敗しても exit 0・出力なし、ログは `~/.cache/tsumugi/hook.log` |
| `internal/redact` | 秘密を `[REDACTED:<種類>]` に置き換える。hook が送る前と server が保存する前の両方で通す |

- 入力の検証は `report` に置く。`mcpserver` に判断を足さない
- 「誰から」は token から決める。ツールの入力で名乗らせない
- DB の変更は `store/migrations/` に番号付きの SQL を足す。適用済みのものは書き換えない
- SQLite は cgo なし（`modernc.org/sqlite`）。クロスビルドは `CGO_ENABLED=0`

## hook の設定例

端末の設定は手で足す（このリポジトリでは変えない）。環境変数は `TSUMUGI_URL` と、`TSUMUGI_TOKEN`（無ければ `~/.config/tsumugi/token`、権限 600）。
どちらも無ければ何もしない。失敗しても作業は止めない（exit 0・出力なし）。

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

`stop` は block しないとき `{}` を出す（Codex は Stop の標準出力に JSON を求め、Claude Code も `{}` は決定なしとして読む）。

## 検証

```
cd v2
gofmt -l .            # 空であること
go vet ./... && go test ./...
go build ./cmd/tsumugi-server
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/tsumugi-server
GOOS=darwin GOARCH=arm64 go build ./cmd/tsumugi-hook
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/tsumugi-hook
```
