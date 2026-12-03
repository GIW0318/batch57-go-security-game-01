# batch57-go-safety-auth-01 / oidc_correlation_vault

模块路径：`gsb/batch57-go-safety-auth-01`
包名：`task`
实现文件：`oidc_correlation_vault.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-auth-01` 导入实现）

## 题面

授权码登录的回调偶发失败：用户在同一个浏览器里开了两个页签，分别从同一客户端发起登录；第一个页签完成回调后，第二个页签的回调得到未找到，客户端只能重新发起授权，页面停在空白回调页。排查还看到另外几类现象：同一 state 的两次回调几乎同时到达时，服务端建立了两个登录会话；某个请求在回调时携带的 nonce 与发起时不符，却被直接放行；过期记录被清理以后，同一 state 的回调又能登记出一条新记录。请在模块 `gsb/batch57-go-safety-auth-01` 的文件 `oidc_correlation_vault.go` 里实现包名 `task`、核心类型 `OidcCorrelationVault` 的授权往返关联库：发起授权前登记关联记录，回调时按记录校验并且只核销一次。

关键方法签名：
NewOidcCorrelationVault(cfg VaultConfig) *OidcCorrelationVault
Config() VaultConfig
SetNow(now time.Time)
Begin(req BeginRequest) (CorrelationGrant, error)
Lookup(state string) (CorrelationRecord, bool)
Complete(proof CallbackProof) (SessionGrant, error)
RevokeBySession(originSession string) int
SweepExpired() int
PendingCount(browserID string) int
PendingForClient(clientID string) int
RecordCount() int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 发起会话、浏览器上下文、调用方、state、nonce、回调地址都必须非空，任一为空返回 ErrInvalidRequest；state 在整个库内唯一，重复（含已核销、已过期、已撤销）返回 ErrStateExists；登记成功返回待回调记录，到期时刻等于当前时刻加配置的存活时长。
2. 记录只保存 state 与 nonce 的摘要，不保存明文；Lookup 按 state 定位并返回记录副本，未知 state 返回 false。
3. 回调判定顺序固定：未知 state 返回 ErrStateNotFound；已核销返回 ErrStateConsumed；已撤销返回 ErrStateRevoked；当前时刻到达或超过到期时刻返回 ErrStateExpired。
4. nonce 摘要与登记值不符返回 ErrNonceMismatch；浏览器上下文、调用方、回调地址（按规范化后精确比较）与登记值不符返回 ErrBindingMismatch；这两类拒绝都不得销毁记录，随后提交正确凭据仍可完成。
5. 核销成功才生成登录会话，会话标识由模块分配；记录转为已核销并保留结论摘要；同一记录只能核销一次，第二次返回 ErrStateConsumed。
6. 同一记录的核销与建立会话必须在同一步完成：并发回调只有一个拿到会话，其余返回已消费，不允许出现两个会话标识不同的成功结果。
7. 每个浏览器上下文与每个调用方各统计待回调记录数；达到配置上限时，新发起返回 ErrBrowserLimit 或 ErrClientLimit，不得驱逐未到期记录；已核销、已过期、已撤销的记录不占名额。
8. RevokeBySession 把该发起会话名下仍在待回调的记录置为已撤销并返回条数；已核销记录不受影响；重复撤销返回 0。
9. SweepExpired 把到期且仍在待回调的记录置为已过期并返回条数；已核销记录不参与清扫；清扫之后同一 state 的迟到回调只能得到过期结论，不得登记新记录。
10. 快照覆盖全部记录的摘要、绑定字段、状态、绝对到期时刻与会话结论；恢复后待回调仍待回调、已核销仍已核销，恢复不得让已核销记录复活，也不得重置到期时刻。
11. 恢复损坏载荷返回 ErrBadSnapshot 且现有内容保持不变；快照恢复是整体替换，不是逐条合并。
12. 所有时间只来自 SetNow，不读系统时钟；同一状态下同一时刻的重复查询结果一致。

硬约束：核销与建立会话同一步完成（并发/原子）；每个浏览器上下文与每个调用方各有待回调上限（上限/预算）；快照按绝对到期时刻整体恢复且已核销不可复活（快照/恢复）。交付时把同一 state 两次回调的结论并排给出：哪一次拿到会话、另一次得到什么状态码；再给出清扫前后同一 state 的回调结论。

## 运行方式

```bash
go test ./...
```
