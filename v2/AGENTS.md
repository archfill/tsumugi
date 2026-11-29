# tsumugi v2（Go）

方針の正本は `../docs/adr/0015-v2-report-channel-go-rewrite.md`。v1（TypeScript、`../apps`・`../packages`）には触らない。

## 置き場と依存の向き

`cmd → mcpserver / auth → report → store → config`（下へだけ向かう。`internal/` に閉じる）

| 場所 | 役割 |
| --- | --- |
| `cmd/tsumugi-server` | `serve`、`agent add/list/revoke`。配線だけ |
| `internal/config` | 環境変数（`TSUMUGI_LISTEN`、`TSUMUGI_DB`） |
| `internal/store` | SQLite、migration（`migrations/*.sql` を順に当てる）、クエリ |
| `internal/auth` | token の発行と Bearer の検証 middleware |
| `internal/report` | 報告・作業の use case と入力の検証 |
| `internal/mcpserver` | MCP のツール定義と use case への受け渡しだけ |

- 入力の検証は `report` に置く。`mcpserver` に判断を足さない
- 「誰から」は token から決める。ツールの入力で名乗らせない
- DB の変更は `store/migrations/` に番号付きの SQL を足す。適用済みのものは書き換えない
- SQLite は cgo なし（`modernc.org/sqlite`）。クロスビルドは `CGO_ENABLED=0`

## 検証

```
cd v2
gofmt -l .            # 空であること
go vet ./... && go test ./...
go build ./cmd/tsumugi-server
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./cmd/tsumugi-server
```
