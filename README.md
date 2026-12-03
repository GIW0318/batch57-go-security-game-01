# batch57-go-safety-auth-28 / saml_request_correlation

模块路径：`gsb/batch57-go-safety-auth-28`
包名：`task`
实现文件：`saml_request_correlation.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-auth-28` 导入实现）

## 题面

身份提供方绕过请求关联主动推送了一条断言，系统把它当成首次登录并建立了会话；同一认证请求收到第二个应答时又建了一个会话；发起时用 POST 绑定，应答却从地址栏参数以 Redirect 返回，也没有被拒绝。请在模块 `gsb/batch57-go-safety-auth-28` 的文件 `saml_request_correlation.go` 中实现包名 `task`、核心类型 `SamlRequestCorrelation` 的请求关联，凭据只应在四层核对全部通过后进入会话。

公开接口：
NewSamlRequestCorrelation(cfg CorrelationConfig) *SamlRequestCorrelation
Config() CorrelationConfig
IssueRequest(sessionID, requestID, relayState, binding string, at time.Time) (AuthnRequestRecord, error)
SubmitReply(reply ReplyInput) (ReplyResult, error)
RedeemRequest(requestID string, at time.Time) (AuthnRequestRecord, error)
RevokeRequest(requestID string, at time.Time) (AuthnRequestRecord, error)
PendingFor(sessionID string) []AuthnRequestRecord
SweepExpired(at time.Time) []AuthnRequestRecord
RequestOf(requestID string) (AuthnRequestRecord, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 签发请求要求会话标识与请求标识非空，空白返回 ErrInvalidRequest，重复返回 ErrRequestExists；绑定只认 post 与 redirect，其他值返回 ErrInvalidBinding。
2. 转发状态长度不得超过 MaxRelayStateLen，超限返回 ErrRelayStateTooLong；签发时只保存转发状态的摘要（十六进制），不保存明文。
3. 单会话待应答请求数到 MaxPendingPerSession 上限返回 ErrPendingLimit；保留的请求记录总数到 MaxRequests 上限返回 ErrRequestLimit，已核销与已撤销的记录仍占名额。
4. 请求签发即进入 pending，过期时刻为签发时刻加 RequestTTL；PendingFor 只列 pending 请求并按请求标识升序返回。
5. 应答未携带 InResponseTo 时返回 no_correlation，不得建立会话，不能当作首次登录处理。
6. 应答绑定方式不能低于发起方式，post 强于 redirect；发起用 post 而应答用 redirect 时返回 binding_weakened，且不核销请求。
7. 应答携带的转发状态摘要与签发记录不一致时返回 relay_mismatch，请求保持 pending，不得核销。
8. 绑定可识别、强度不低于发起方式、摘要一致且请求仍待应答时，判定与核销在同一提交完成：状态转 redeemed，记录核销时刻与主体，返回 matched 和会话标识；绑定无法识别时返回 binding_unknown 并保持 pending。
9. 已核销请求的第二个应答返回 already_redeemed；已撤销返回 request_revoked；已过期返回 request_expired 并把状态置为 expired。
10. RedeemRequest 供完成签名校验后的显式核销：pending 且未过期才成功，再次核销 ErrAlreadyRedeemed，已撤销 ErrRequestRevoked，已过期 ErrRequestExpired。
11. RevokeRequest 只对 pending 请求生效并保持幂等，重复撤销返回同一记录；SweepExpired 返回本次转入 expired 的请求并按标识升序，重复调用不重复返回。
12. 快照保存请求状态、绑定方式、转发状态摘要、签发与过期时刻以及核销信息，恢复后逐项一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：所有时刻由调用方传入，不读墙钟，同一应答只用一个时刻；同一请求的判定与核销在同一临界区完成，并发提交两个应答只能有一个成功，另一个得到已核销；请求核销是一次性的，状态只能从 pending 进入终态，终态不可回退；待应答数、记录总数与转发状态长度受配置上限约束；快照保存摘要而非明文，恢复后摘要与状态逐项一致，损坏载荷不得覆盖现有内容。

交付时把同一请求从签发、两个应答到核销的时刻与判定码按顺序列出，再给出弱化绑定与摘要不符两种拒绝的判定码；所有用例通过，不得修改用例或按固定输入写死。

## 运行方式

```bash
go test ./...
```
