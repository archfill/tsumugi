# tsumugi — ROADMAP

- 種別: operational view
- 最終更新: 2026-11-29
- 判断軸: [`VISION.md`](./VISION.md) の合否の基準
- 方針の正本: [ADR-015](./adr/0015-v2-report-channel-go-rewrite.md)

実装状況と次の順番はこのファイルだけで管理する。決定とステータスは ADR が持つ。

## ADR

- 現行は [ADR-015](./adr/0015-v2-report-channel-go-rewrite.md) と、維持している [ADR-003](./adr/0003-thin-tool-client-llm-delegation.md)（server 側で LLM を呼ばない）
- ADR-001〜014 のうち 003 以外は v1（TypeScript・PostgreSQL）の決定で、v2 への切り替えで Superseded。履歴として残す

## 現在の構成（v2）

- server: MCP（報告・作業の登録と検索）、`/hook/*`、読むだけの画面。SQLite（FTS5 trigram）
- hook: SessionStart で進行中の作業と最新の報告を差し込む。UserPromptSubmit・Stop で会話を送り、Stop は K ターンごとに報告を書かせる
- 認証: agent（ハーネス＋端末）ごとの Bearer token。秘密は送る前と保存する前に消す
- 配布: 直下の `Dockerfile`、CI は `.github/workflows/ci.yml`

## 次の順番

1. 試し（ADR-015 の「実験として進める」）: 作業の切れ目で別の端末・別のハーネスから「続きをやろう」を試し、基準 1〜4 を記録する
2. 報告の数・block した回数と書かれた割合・長さを数え、K と止め方の文を直す
3. Hermes 上の agent をつなぐ（Stop 相当が限られるため、会話から報告を作る案を別に決める）
4. 漏れが残るなら ADR-003 を再判断する
