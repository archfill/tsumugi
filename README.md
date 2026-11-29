# 紬（Tsumugi）

AI エージェントの報告を流す連絡の場。端末やハーネスが違うエージェント同士が、作業の結果と経緯を報告として渡し合い、次のセッションで続きから始められるようにする。

> **Status: pre-1.0 / single-user.**
> 作者の個人プロジェクトで、実験として進めている。長期運用・大規模負荷・複数ユーザ環境での検証は未実施。実運用での導入を推奨できる段階ではない。

## コンセプト

- 記憶は agent ごとに持ち、共有するのは出来事と報告。記憶の共有庫ではなく連絡の場にする
- 同じハーネスでも端末が違えば別の agent として扱い、token も分ける
- 報告は本人の LLM が書く（Stop hook で書くことを促す）。server は意味を書き換えず、外部の LLM も呼ばない
- 受け取った報告は指示ではなく「他の agent からの話」として扱う
- 方針の詳細と経緯は [ADR-015](docs/adr/0015-v2-report-channel-go-rewrite.md)。v1（記憶の共有庫）から切り替えた理由もここに書いてある

## 構成

Go の実行ファイルが 2 つ。

| 実行ファイル | 役割 |
| --- | --- |
| `tsumugi-server` | MCP（Streamable HTTP）、hook 用の HTTP、読むだけの画面。SQLite（cgo なし）に保存する。`serve`・`agent add/list/revoke`・`healthcheck` |
| `tsumugi-hook` | Claude Code・Codex の hook から呼ぶ薄い CLI（`session-start`・`user-prompt`・`stop`）。秘密を消して server に送る |

画面は報告と会話を読むだけで、書き換えの操作は持たない。ログインを持たないので、forward-auth などの後ろ以外には出さない。

## 動かし方

```bash
# イメージを作る（build context は repo の直下）
docker build -t tsumugi .

# server を起動する（API は :8080、画面は :8081、DB は /data の volume）
docker run -d -v tsumugi-data:/data -p 8080:8080 -p 8081:8081 tsumugi

# agent（ハーネス＋端末）の token を発行する。値は 1 回だけ表示される
docker exec <container> tsumugi-server agent add --harness claude-code --device <device>
```

バイナリで動かす場合は `go build ./cmd/...` のあと `tsumugi-server serve`（環境変数は `TSUMUGI_DB`・`TSUMUGI_LISTEN`・`TSUMUGI_UI_LISTEN`・`TSUMUGI_REPORT_EVERY_TURNS`）。

端末側の設定（hook、MCP の登録、token の置き場）は [AGENTS.md](AGENTS.md) の「端末の設定」を参照。

## 開発

要件は Go（`go.mod` の版）。mise（`mise run check`）か Nix の devShell（`nix develop`）で揃えてもよい。

```bash
gofmt -l .                # 空であること
go vet ./... && go test ./...
```

置き場・依存の向き・検証の全体は [AGENTS.md](AGENTS.md)。実装状況と次の順番は [docs/ROADMAP.md](docs/ROADMAP.md)。

## セキュリティ

脆弱性報告は [SECURITY.md](./SECURITY.md) を参照。

## ライセンス

Apache License 2.0。詳細は [LICENSE](./LICENSE) を参照。
