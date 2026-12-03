# batch57-go-safety-sys-20 / config_seal_grant

模块路径：`gsb/batch57-go-safety-sys-20`
包名：`task`
实现文件：`config_seal_grant.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-sys-20` 导入实现）

## 题面

配置键冻结之后仍然被写：凭据核销成功但写入失败，键留下半新半旧的值；一条按旧摘要签发的凭据在键被别的路径改写之后仍被接受，把第三次改写覆盖掉；同一凭据提交两次，键的版本被推高两次。请在模块 gsb/batch57-go-safety-sys-20 的文件 config_seal_grant.go 里实现包名 task、核心类型 ConfigSealGrant 的配置封印与改写凭据守卫。

关键方法签名：
NewConfigSealGrant(cfg SealConfig) *ConfigSealGrant
Config() SealConfig
SetNow(now time.Time)
RegisterKey(keyID, value string) (KeySeal, error)
WriteKey(keyID, value string) (KeySeal, error)
FreezeKey(keyID string) (KeySeal, error)
SealKey(keyID string) (KeySeal, error)
HardenBatch(keyIDs []string) ([]KeySeal, error)
IssueGrant(keyID, newValue string) (Grant, error)
RedeemGrant(grantID, newValue string) (KeySeal, Grant, error)
VoidGrant(grantID string) (Grant, error)
GrantOf(grantID string) (Grant, bool)
KeySealOf(keyID string) (KeySeal, bool)
Keys() []KeySeal
Grants() []Grant
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. RegisterKey：编号空白返回 ErrInvalidKey，值空白返回 ErrInvalidValue，重复返回 ErrKeyExists，数量达到 MaxKeys 返回 ErrKeyLimit；新键为 writable、版本 1，摘要由值计算，更新时刻取当前时刻。
2. 键状态只能从 writable 到 frozen 再到 sealed 收严：冻结后直接写入返回 ErrKeyFrozen，封存后写入返回 ErrKeySealed，对已封存键执行冻结返回 ErrStateRegression；同状态重复收严是幂等的。
3. WriteKey 只在 writable 成立：值空白返回 ErrInvalidValue，与当前值相同返回 ErrNoChange，成功后版本加一、摘要与更新时刻一起变化。
4. HardenBatch 原子收严一组键：列表为空或含重复编号返回 ErrInvalidKey，任一键不存在返回 ErrKeyNotFound 且整组不改；全部存在才逐个推进一级，writable 转 frozen、frozen 转 sealed、sealed 保持不变，返回顺序与入参一致；同一组里同时含冻结键与已封存键时，返回记录按入参顺序给出各自收严后的状态。
5. IssueGrant 绑定键编号、当前摘要与新值摘要、当前状态与到期时刻：键不存在返回 ErrKeyNotFound，已封存返回 ErrKeySealed，值空白返回 ErrInvalidValue，与当前值相同返回 ErrNoChange，同一键待核销凭据数或凭据总数达到上限返回 ErrGrantLimit。
6. RedeemGrant 在同一提交里完成核销与写入：凭据不存在返回 ErrGrantNotFound；已核销凭据重复提交返回当前键与凭据且不重复写入，版本只加一次；已作废返回 ErrGrantVoid；当前时刻到达到期时刻返回 ErrGrantExpired 并把凭据转为作废。
7. 新值摘要与凭据绑定的新摘要不一致返回 ErrGrantMismatch，键不变、凭据保持待核销；键的当前摘要与凭据记录的旧摘要不一致，或键的当前状态与凭据签发时绑定的状态不一致，返回 ErrGrantStale 且不写入。
8. 同一键上多条待核销凭据并存时，后签发的不得覆盖先签发；先签发的在键摘要变化后按旧摘要失效，未失效的凭据按签发顺序各自独立生效。
9. 冻结键仍可通过凭据改写：签发时绑定 frozen，核销成功后值更新、版本加一、状态保持 frozen；封存键一律拒绝签发。
10. VoidGrant：待核销转作废并记录作废时刻，重复作废返回同一记录，已核销返回 ErrGrantRedeemed；已到期但未核销的凭据再作废时按作废处理，返回记录保留原到期时刻。
11. 并发与原子：核销与写入在同一临界区完成，同一凭据并发提交只写入一次，所有调用看到同一版本与同一核销时刻；核销失败不得留下已核销标记。
12. 快照与恢复：Snapshot 覆盖键、凭据、计数器、时钟与限制；Restore 校验魔数、版本、键摘要可由值重算、凭据引用存在的键且状态合法，失败返回 ErrBadSnapshot 且现有内容不变；恢复后 Keys、Grants 与核销结果保持一致，旧摘要保留用于审计追溯。

交付时给出同一键上三条凭据的核销序列：哪条成功、哪条因摘要变化被拒、哪条因状态收严被拒，键的版本与摘要每一行都要对得上。

## 运行方式

```bash
go test ./...
```
