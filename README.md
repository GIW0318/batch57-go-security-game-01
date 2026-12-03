# batch57-go-safety-auth-14 / session_binding_guard

模块路径：`gsb/batch57-go-safety-auth-14`
包名：`task`
实现文件：`session_binding_guard.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-auth-14` 导入实现）

## 题面

同一账号的会话在终端更新后被直接踢出，换一台机器却还能沿用旧会话读取敏感数据：弱分量变化与强分量变化被同等处理，风险分只做累计不阻断，漂移后的会话又在原会话上覆盖绑定快照，旧终端与新终端共用同一个会话标识。请在模块 `gsb/batch57-go-safety-auth-14` 的文件 `session_binding_guard.go` 中实现包名 `task`、核心类型 `SessionBindingGuard` 的会话绑定守卫。

关键方法签名：
NewSessionBindingGuard(cfg BindingConfig) *SessionBindingGuard
Config() BindingConfig
Bind(sessionID, userID string, traits ClientTraits) (Binding, error)
SubmitTraits(sessionID string, traits ClientTraits, opClass string) (CheckResult, error)
StateOf(sessionID string) (Binding, bool)
Rebind(oldSessionID, newSessionID string, traits ClientTraits) (RebindResult, error)
Retire(sessionID string) (Binding, error)
PendingReauth(userID string) []Binding
SetWeakDriftLimit(limit int) error
WeakDrifts(sessionID string) (int, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 会话标识与用户标识非空且唯一，重复返回 ErrSessionExists，空标识返回 ErrInvalidSession，数量到上限返回 ErrSessionLimit；建立绑定时强分量 device_key 与 credential_id 必须非空，否则返回 ErrInvalidTraits。
2. 建立绑定记录终端分量快照与代 1，后续比较一律使用该快照，漂移不得原地改写快照；StateOf 返回当前状态、代、快照与累计弱漂移次数。
3. 分量分强、弱两类：device_key 与 credential_id 为强分量，user_agent、locale、network_prefix 为弱分量；建立、观察、换绑三处使用同一套分级。
4. 无漂移时操作放行并保持已绑定；观察态收到无漂移请求回到已绑定并把弱漂移次数清零。
5. 弱分量变化进入观察态，每次提交累计一次弱漂移，该次操作仍放行；连续弱漂移达到上限时转为待再认证，之后敏感操作拒绝并返回 reauth_required。
6. 强分量任一变化立即把会话推进到待再认证，敏感操作拒绝且不执行，普通读取是否放行按操作类别统一裁定，不随调用顺序变化。
7. 待再认证状态不能通过再次提交特征回到已绑定，只能换绑或退役；换绑必须携带新会话标识与新的终端分量快照。
8. 换绑只在待再认证态允许，已绑定或观察态返回 ErrRebindNotAllowed；新会话标识为空返回 ErrInvalidSession，已存在返回 ErrSessionExists，旧会话不存在返回 ErrSessionNotFound。
9. 换绑在同一提交内生成新会话并把旧会话置为退役，新会话代等于旧代加一且记录来源会话；两个并发换绑只有一个成功，另一个返回 ErrSessionRetired。
10. 退役可重复调用且结果一致；退役会话的迟到请求返回已退役且不放行，不得借用新会话的绑定。
11. 待再认证列表按用户过滤并按会话标识升序；弱漂移次数可按会话查询；弱漂移上限通过 SetWeakDriftLimit 设置，只接受 1 到 10，非法返回 ErrInvalidLimit。
12. 快照保存会话状态、绑定快照、代、弱漂移次数、来源与退役原因；恢复后处于待再认证的会话不得变回已绑定，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：强分量变化立即阻断敏感操作、弱分量只进入观察并按上限收敛、换绑只新建会话不改写原快照、同一会话并发换绑单胜者。交付时请给出「弱漂移一次」与「强漂移一次」两组状态迁移和放行结果，再附「并发换绑」的胜者与败者返回，三组必须自洽，不得修改测试或按固定输入写死。

## 运行方式

```bash
go test ./...
```
