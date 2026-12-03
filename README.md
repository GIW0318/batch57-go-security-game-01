# batch57-go-safety-auth-26 / session_lifetime_arbiter

模块路径：`gsb/batch57-go-safety-auth-26`
包名：`task`
实现文件：`session_lifetime_arbiter.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-auth-26` 导入实现）

## 题面

统一登录的后台会话连续运行一整天仍能读取敏感数据：轮询每隔几十秒发一次后台请求，把空闲计时不断推后，绝对存活期也被当成可续期字段。另一个会话在绝对期限已过、空闲窗口尚未走完时仍被放行；再认证后新建的会话继承了旧会话剩余的绝对期限，几分钟就再次到期。请在模块 `gsb/batch57-go-safety-auth-26` 的文件 `session_lifetime_arbiter.go` 中实现包名 `task`、核心类型 `SessionLifetimeArbiter` 的会话存活判定，凭据只在活跃会话内可用。

公开接口：
NewSessionLifetimeArbiter(cfg LifetimeConfig) *SessionLifetimeArbiter
Config() LifetimeConfig
OpenSession(sessionID, principalID string, at time.Time) (SessionLifetime, error)
SubmitActivity(sessionID string, class ActivityClass, at time.Time) (SessionLifetime, error)
Authorize(sessionID, operation string, at time.Time) (Decision, error)
RemainingIdle(sessionID string, at time.Time) (time.Duration, error)
AbsoluteDeadline(sessionID string) (time.Time, bool)
TerminateSession(sessionID string, at time.Time) (SessionLifetime, error)
Reauthenticate(sessionID, newSessionID string, at time.Time) (SessionLifetime, error)
SweepExpired(at time.Time) []SessionLifetime
LifetimeOf(sessionID string, at time.Time) (SessionLifetime, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 会话标识与主体标识非空且唯一；空白返回 ErrInvalidSession，重复返回 ErrSessionExists，保留记录数（含待再认证与已终止）到 MaxSessions 上限返回 ErrSessionLimit。新会话为 active，创建时刻、空闲起点与最近活动时刻都取传入时刻，绝对期限为传入时刻加 AbsoluteLifetime。
2. 活动分类只认 foreground 与 background，其他值返回 ErrInvalidActivity。活动时刻不得早于该会话最近一次已接受活动的时刻，否则 ErrActivityOrder；同一时刻允许。
3. 前台活动把空闲起点与最近活动时刻更新到活动时刻；后台活动只增加记录数并更新最近活动时刻，不改变空闲起点。
4. 单会话活动记录数达到 MaxActivitiesPerSession 后再提交返回 ErrActivityLimit，记录数不再增加。
5. 到期判定按传入时刻计算：时刻不早于空闲起点加 IdleWindow，或不早于绝对期限，会话即进入 pending_reauth，并记录首次观察到的到期时刻。到期后不再接受活动。
6. Authorize 在 active 返回 allowed；在 pending_reauth 返回 session_expired；在 terminated 返回 session_terminated；未知会话返回 ErrSessionNotFound。任何业务操作在到期后都不放行。
7. RemainingIdle 返回剩余空闲时间，待再认证或已终止返回 0；AbsoluteDeadline 返回绝对期限，未知会话返回 false。
8. TerminateSession 把会话置为 terminated 并记录终止时刻；重复终止返回首次记录；终止会话上的活动返回 ErrSessionTerminated。
9. Reauthenticate 只允许待再认证的会话，新建会话从再认证时刻重新起算空闲起点，旧会话转 terminated 并记录被哪个新会话替代；active 会话调用返回 ErrReauthNotNeeded，已终止会话返回 ErrSessionTerminated，新标识空白或重复分别返回 ErrInvalidSession 与 ErrSessionExists。
10. SweepExpired 按会话标识稳定排序，只返回本次从 active 转入 pending_reauth 的会话；重复调用不重复返回，已终止会话不参与。
11. 后台轮询即使在空闲窗口的最后一刻到达也不得刷新空闲起点；绝对期限先到时按绝对期限处理，不能因为空闲窗口未到就继续放行。
12. 再认证产生的新会话必须从再认证时刻重新计算绝对期限，不能继承旧会话剩余的绝对期限，也不能因为旧记录而提前到期。

硬约束：所有判定使用传入时刻，不读墙钟，同一请求只用一个时刻；开启会话、活动刷新、到期判定与清扫在同一临界区完成，并发开启同一标识只能有一个成功，到期返回后不得再被活动拉回活跃；空闲窗口、绝对存活期、会话数与单会话活动记录数都受配置上限约束；快照保存创建、空闲起点、绝对期限、到期时刻、终止时刻与替代关系，恢复后逐项一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

交付时把一次会话从创建、前台刷新、后台轮询到再认证的期限变化按时间列成表，再附一张到期会话的判定表；所有用例通过，不得修改用例或按固定输入写死。

## 运行方式

```bash
go test ./...
```
