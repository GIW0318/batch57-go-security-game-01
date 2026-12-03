# batch57-go-safety-auth-17 / client_secret_rotator

模块路径：`gsb/batch57-go-safety-auth-17`
包名：`task`
实现文件：`client_secret_rotator.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-auth-17` 导入实现）

## 题面

调用方换密钥后的十分钟里，处理中的请求成片失败：轮换当场删除了旧密钥，重叠窗口形同虚设；另一个调用方的旧密钥刚被使用过，退役流程却按窗口直接把它删掉；还有调用方在冷却期内连续提交两次轮换，第二次把仍在窗口内的密钥挤出了槽位。

请在模块 gsb/batch57-go-safety-auth-17 的文件 client_secret_rotator.go 中实现包名 task、核心类型 ClientSecretRotator 的调用方密钥双槽轮换。每个调用方固定两个密钥槽位，轮换只把新密钥放进空槽并把原活跃密钥转入待退役；旧密钥要同时越过重叠窗口与最后使用门槛才允许退役，任何时刻至少保留一枚活跃密钥。

关键方法签名：
NewClientSecretRotator(cfg RotatorConfig) *ClientSecretRotator
Config() RotatorConfig
SetNow(now time.Time)
RegisterClient(clientID string) (ClientRecord, error)
ClientStateOf(clientID string) (ClientRecord, bool)
IssueInitialSecret(clientID string) (SecretGrant, error)
RotateSecret(clientID, requestID string) (SecretGrant, error)
MarkSecretUse(clientID, secretID string) (SecretUseMark, error)
Authenticate(clientID, secretID string) (SecretVerdict, error)
RetireSecret(clientID, secretID string) (SecretRecord, error)
ActiveSecrets(clientID string) ([]SecretRecord, error)
RotationHistory(clientID string) ([]RotationRecord, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 调用方标识去空白后不得为空，重复登记返回 ErrClientExists；登记只建两个空槽，未知调用方返回 ErrClientNotFound。
2. 首枚密钥只在调用方没有任何密钥时签发，直接进入活跃并占用一号槽；明文只在这次签发返回，后续查询只给指纹；重复签发返回 ErrSecretState。
3. 轮换要求当前恰有一枚活跃密钥，并占用一个空槽：新密钥进入空槽成为活跃，原活跃密钥转入待退役并记下重叠截止时刻；轮换记录包含请求号、新旧密钥与截止时刻，历史按轮换次序排列。
4. 同一请求号重复提交返回首次的同一密钥与同一明文，不推进槽位、不追加轮换记录；请求号为空返回 ErrInvalidRequest。
5. 认证对活跃密钥放行并标 active；对待退役密钥只在重叠截止时刻之前放行并标 overlap，到达截止时刻即按 overlap_ended 拒绝；已退役与不存在的密钥分别按 retired 与 not_found 拒绝，不返回错误。
6. 退役只接受待退役密钥：活跃密钥返回 ErrSecretState，已退役密钥按幂等成功返回首次退役记录；重叠截止时刻未到返回 ErrOverlapActive。
7. 最后使用门槛与重叠窗口分开判断：重叠截止时刻已到但最近使用时刻仍在 RetirementGrace 之内时，退役返回 ErrSecretInUse 并保留密钥；从未使用的密钥不受该门槛约束。
8. 使用标记只接受活跃或待退役密钥，记录最晚使用时刻；已退役密钥返回 ErrSecretState，未知密钥返回 ErrInvalidSecret。
9. 两个槽位都占用时再次轮换返回 ErrNoFreeSlot，不得挤掉仍在窗口内的密钥、不得产生第三枚密钥；退役释放槽位后才允许下一次轮换。
10. 轮换冷却期内再次请求轮换返回 ErrRotationCooldown，双槽与历史都保持不变；同一请求号的幂等重放不受冷却影响。
11. ActiveSecrets 只列活跃与待退役密钥并按槽位升序返回摘要，绝不返回明文；调用方之间完全隔离，跨调用方使用密钥按 not_found 拒绝。
12. 快照覆盖配置、逻辑时刻、下一密钥序号与每个调用方的槽位、密钥摘要、轮换历史与请求号映射，恢复后重叠窗口与冷却判断沿用恢复的逻辑时刻；载荷不合法返回 ErrBadSnapshot 且现有内容不变。

硬约束：双槽固定为两枚、冷却期内不得轮换（上限/预算）；同一请求号与并发轮换必须单胜者（并发/原子、幂等/顺序）；恢复后窗口与门槛判断连续（快照/恢复）。交付时给出轮换前后与退役前后的两行对照：活跃密钥、待退役密钥、重叠截止时刻、最近使用时刻，四列逐行写清。

## 运行方式

```bash
go test ./...
```
