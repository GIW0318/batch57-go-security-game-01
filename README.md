# batch57-go-safety-auth-10 / push_approval_broker

模块路径：`gsb/batch57-go-safety-auth-10`
包名：`task`
实现文件：`push_approval_broker.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-auth-10` 导入实现）

## 题面

同一会话在几秒里连续收到两个可以批准的推送编号，用户分不清哪个编号对应哪次敏感操作；点下拒绝之后，同一个编号仍然能把操作批下来；批准与过期在同一刻到达，挑战同时写成了已批准和已过期；批准端回填的编号正确，但挑战已经过期，操作还是被执行了一次。模块 `gsb/batch57-go-safety-auth-10` 的文件 `push_approval_broker.go`（包名 `task`，核心类型 `PushApprovalBroker`）负责推送批准挑战的认证流转，只用标准库，时间一律用显式 tick。

公开接口：
NewPushApprovalBroker(cfg BrokerConfig) *PushApprovalBroker
Config() BrokerConfig
SetNow(now int64) error
IssueChallenge(sessionID, operationDigest string) (Challenge, error)
DeliverReceipt(challengeID, deviceID string) (Challenge, error)
SubmitApproval(challengeID, matchNumber, deviceID string) (ChallengeResult, error)
RejectChallenge(challengeID, reason string) (ChallengeResult, error)
ChallengeState(challengeID string) (Challenge, bool)
ActiveChallengeForSession(sessionID string) (Challenge, bool)
RevokeSession(sessionID string) (ChallengeResult, error)
SweepExpired(now int64) []Challenge
Stats() BrokerStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 会话标识与操作摘要都不能为空，摘要至少 8 个字符，否则返回 ErrInvalidSession 或 ErrInvalidDigest；会话数与挑战总数分别不超过 MaxSessions 与 MaxChallenges，超限返回 ErrSessionLimit 或 ErrChallengeLimit。
2. 签发按窗口统计同一会话的签发次数，窗口为当前 tick 往前 WindowTicks 个 tick，边界按左开右闭计算，达到 MaxIssuesPerWindow 后返回 ErrIssueBudget；SetNow 只允许前进，回退返回 ErrClockRegress。
3. 每个挑战带一个由操作摘要与签发序号推导出的六位数字编号，编号只通过签发结果交给批准端；挑战记录签发 tick 与到期 tick，到期 tick 等于签发 tick 加 TTLTicks。
4. 同一会话同一时刻只允许一个活跃挑战：新挑战签发时，旧的未终态挑战立即进入 replaced，不同会话互不影响。
5. 投递回执要求设备标识非空，只有 issued 状态可以投递，投递后进入 delivered 并记下设备，重复投递返回 ErrChallengeState；批准只能在 delivered 状态发起，且必须来自投递时的同一设备，设备不一致返回 ErrDeviceMismatch，未投递就批准返回 ErrNotDelivered。
6. 回填编号与挑战编号不一致返回 ErrMatchNumber 并把尝试次数加一；尝试次数达到 MaxApprovalAttempts 时挑战直接进入 rejected，结果码记为 attempts_exhausted；编号一致则进入 approved，敏感操作至多执行一次。
7. 拒绝需要非空原因，issued 与 delivered 都可以拒绝，进入 rejected 后不可再批准；撤销会话把当前活跃挑战置为 revoked，没有活跃挑战返回 ErrNoActiveChallenge。
8. SweepExpired 把到期 tick 不大于给定 tick 的未终态挑战置为 expired，按标识升序返回，并累加过期计数；已经终态的挑战不再出现在清扫结果里。
9. 批准、拒绝与过期竞争同一个终态，只能有一个结果写入；同一挑战重复批准返回首次结论，不再次执行操作；对已被替换的旧挑战提交批准必须返回已被替换，而不是编号不符；批准端回填编号正确但挑战已经过期时必须返回已过期，不能按编号正确放行。
10. 所有入口并发安全；快照覆盖会话、挑战状态、编号、尝试次数与当前 tick，恢复后终态不得回退，也不得重放已经结束的批准，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：单会话单活跃挑战，批准、拒绝与过期只能落一个终态，敏感操作至多执行一次。交付时请给出同一会话两次签发前后的活跃挑战、编号与终态清单，以及拒绝、过期与撤销三条路径的结果码，清单必须逐条对得上；`go test ./...` 一次跑通即交付完成，测试内容与判定阈值均不得调整。

## 运行方式

```bash
go test ./...
```
