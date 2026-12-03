# batch57-go-safety-auth-27 / tenant_session_rebinder

模块路径：`gsb/batch57-go-safety-auth-27`
包名：`task`
实现文件：`tenant_session_rebinder.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-auth-27` 导入实现）

## 题面

多租户控制台里，运营从租户甲切到租户乙后，甲页面发出的请求仍在返回甲的数据；回切甲时复用了旧作用域代号，新旧请求混在一条判定路径上；目标租户的成员资格在切换前一刻被撤销，切换却仍然成功，会话直接越过了权限边界。请在模块 `gsb/batch57-go-safety-auth-27` 的文件 `tenant_session_rebinder.go` 中实现包名 `task`、核心类型 `TenantSessionRebinder` 的租户会话重绑。

公开接口：
NewTenantSessionRebinder(cfg RebindConfig) *TenantSessionRebinder
Config() RebindConfig
OpenSession(sessionID, principalID, tenantID string, at time.Time) (TenantScope, error)
SwitchTenant(sessionID, targetTenantID string, at time.Time) (TenantScope, error)
Authorize(sessionID, epoch string, at time.Time) (ScopeDecision, error)
RetireScope(sessionID string, at time.Time) (TenantScope, error)
CurrentScope(sessionID string) (TenantScope, bool)
RetiredScopes(sessionID string) []TenantScope
GrantMembership(principalID, tenantID string) error
RevokeMembership(principalID, tenantID string) error
SweepRetired(sessionID string) (SweepResult, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 会话标识与主体标识非空；空白返回 ErrInvalidSession，重复返回 ErrSessionExists，保留会话数到 MaxSessions 上限返回 ErrSessionLimit；目标租户标识空白返回 ErrInvalidTenant。
2. 成员资格按主体与租户成对登记：空白返回 ErrInvalidMembership，重复登记幂等，总数到 MaxMemberships 上限返回 ErrMembershipLimit，撤销不存在的登记返回 ErrMembershipNotFound。
3. OpenSession 要求主体对目标租户有成员资格，否则 ErrNoMembership；成功时生成状态 active、代号非空且会话内唯一的作用域，并记录签发时刻。
4. SwitchTenant 先确认目标租户成员资格，再让当前作用域进入 retired 并生成新代号；切换成功后当前租户为目标租户，旧作用域记录撤销时刻。
5. 切换到当前租户是幂等的：返回当前作用域，不推进代号、不产生新的 retired 记录。
6. RetireScope 把当前作用域置为 retired 并记录撤销时刻；没有活跃作用域时返回 ErrNoActiveScope，重复撤销不会产生第二条 retired 记录。
7. Authorize 只认当前代号：匹配返回 allowed 并带上租户；未知代号返回 scope_unknown 且不放行；空白代号返回 ErrInvalidScope；未知会话返回 ErrSessionNotFound。
8. CurrentScope 只返回活跃作用域；RetiredScopes 按最近撤销在前返回已失效作用域；两者都返回副本，调用方改写不影响内部记录。
9. SweepRetired 保留最近 MaxRetiredEpochs 条已失效记录，超出部分从最旧开始丢弃，返回删除数与保留数；会话不存在返回 ErrSessionNotFound。
10. 切换前一刻目标租户的成员资格被撤销时，切换失败并保持原作用域，不能先切换再补查。
11. 已发出的旧作用域请求在切换完成后必须得到作用域已失效的结果；从快照恢复后，旧作用域也不得重新生效。
12. 回切到原租户时即使成员资格已经恢复，也必须生成新代号，旧代号不因成员恢复而复活。

硬约束：切换、代号推进与旧作用域失效在同一临界区完成，切换返回后旧代号不能再被接受；并发切换到同一目标租户只产生一个代号，其余调用返回该作用域；同一租户重复切换幂等，作用域代号在会话内单调且不复用；会话数、成员资格数与已失效代号保留数受配置上限约束；快照保存当前作用域、已失效代号（最近在前）、代号序号与成员资格，恢复后逐项一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

交付时列出一次租户切换前后的作用域代号、旧代号被撤销的时刻与新代号生效的时刻，再给出回切时的代号变化；所有用例通过，不得修改用例或按固定输入写死。

## 运行方式

```bash
go test ./...
```
