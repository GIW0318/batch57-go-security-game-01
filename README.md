# batch57-go-safety-auth-15 / auth_freshness_gate

模块路径：`gsb/batch57-go-safety-auth-15`
包名：`task`
实现文件：`auth_freshness_gate.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-auth-15` 导入实现）

## 题面

一个仍然有效的会话在改凭据时被直接放行，而它的认证时刻已经是十小时前；另一次再认证明明返回失败，可用期却被续上了；调用方提交稍晚于当前时刻的认证时间，也能把过期会话拖回新鲜。请在模块 gsb/batch57-go-safety-auth-15 的文件 auth_freshness_gate.go 中实现包名 task、核心类型 AuthFreshnessGate 的认证新鲜度判定。

关键方法签名：
NewAuthFreshnessGate(cfg FreshnessConfig) *AuthFreshnessGate
Config() FreshnessConfig
RegisterRule(rule OperationAgeRule) (OperationAgeRule, error)
Rule(category string) (OperationAgeRule, bool)
RegisterSession(sessionID, userID string, authAt time.Time, strength int) (AuthRecord, error)
Session(sessionID string) (AuthRecord, bool)
Check(sessionID, category string, now time.Time) (FreshnessVerdict, error)
BeginReauth(sessionID string, now time.Time) (ReauthTicket, error)
CompleteReauth(ticketID string, now time.Time, strength int) (AuthRecord, error)
FailReauth(ticketID string, now time.Time) (AuthRecord, error)
RevokeSession(sessionID string) error
PurgeExpired(userID string, now time.Time) []string
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. RegisterRule 要求类别非空、最大年龄为正、最低强度取 1 到 3；重复返回 ErrRuleExists，规则数到顶返回 ErrRuleLimit；Rule 只读返回登记内容。
2. RegisterSession 要求会话标识非空唯一、用户非空、认证时刻非零、强度取 1 到 3；重复返回 ErrSessionExists，会话数到顶返回 ErrSessionLimit。
3. Check 读取操作类别对应的最大年龄，用传入时刻与认证时刻的差值判定：差值不超过最大年龄四分之三为 fresh，超过四分之三但不超过最大年龄为 aging，超过最大年龄为 expired；同一请求只使用传入时刻，不读墙钟。
4. expired 的会话 Fresh 为假、NeedReauth 为真、原因为 auth_age_exceeded，Deadline 等于认证时刻加最大年龄；判定本身不执行操作，也不刷新任何时刻。
5. 认证强度低于规则最低强度时 Fresh 为假、原因为 insufficient_strength，即使年龄仍在窗口内也需再认证；规则与最低强度共同决定是否放行。
6. 操作类别没有登记最大年龄时按最严格规则处理，即最大年龄取零、最低强度取三，任何正年龄都判为过期，不得回退到某个默认类别。
7. BeginReauth 要求会话存在且未撤销；同一会话同时只能有一个待完成票据，重复开启返回 ErrReauthInFlight；每次开启计一次尝试，尝试次数达到上限返回 ErrReauthLimit；票据标识由会话与序号确定，状态为 pending。
8. CompleteReauth 成功后写入新的认证时刻与新的强度，成功次数加一，票据结束；新时刻取传入时刻、旧认证时刻与旧认证时刻加最大延长量三者的中位值，不能早于旧时刻，也不能超过单次延长上限。再认证成功但新强度低于操作要求时，判定仍为未满足，不能只因为刷新了时刻就放行。
9. FailReauth 不改变认证时刻与成功次数，也不额外增加尝试次数；失败票据不能再完成，返回 ErrReauthNotFound；失败后查询新鲜度仍是原来的过期状态，不能因尝试过就续期。
10. 认证时刻晚于传入时刻且超出容差返回 ErrFutureAuth 并不放行；未超出容差时按传入时刻截断计算，年龄视为零，不把未来时间计入新鲜度。
11. 撤销是终态，撤销后判定返回 ErrSessionRevoked、开启再认证也返回该错误；PurgeExpired 删除该用户认证年龄超过会话总上限的会话与已撤销会话，返回按标识升序的删除列表。
12. 同一会话的再认证开启、完成、失败与判定串行执行，待完成期间判定一律返回 reauth_in_progress 且不放行；快照覆盖规则、会话、待完成票据与序号，恢复校验数量与引用，损坏返回 ErrBadSnapshot 且现有内容不变。

硬约束：新鲜度只按传入时刻与认证时刻的差值判定，不读墙钟，同一请求内时刻固定；再认证与敏感操作必须在同一把锁内串行，待完成期间不得放行；单次再认证的延长量与尝试次数都有上限。交付时给出过期前后与再认证前后的三张判定表，逐行说明年龄、状态、是否放行与原因。

## 运行方式

```bash
go test ./...
```
