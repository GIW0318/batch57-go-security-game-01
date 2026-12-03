# batch57-go-game-dev-07 / equip_bond_warden

模块路径：`gsb/batch57-go-game-dev-07`
包名：`task`
实现文件：`equip_bond_warden.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-dev-07` 导入实现）

## 题面

装备在拾取后立刻被当成可交易，账号绑定物品被一张解绑凭据放行；同一张凭据给两件物品解绑都成功；同一帧登记的两件物品迁移互相覆盖，帧结算前后转移预检读到的是同一个旧状态；解绑失败的物品还消耗了凭据。请在模块 `gsb/batch57-go-game-dev-07` 的文件 `equip_bond_warden.go` 中实现包名 `task`、核心类型 `EquipBondWarden` 的绑定状态守卫：绑定态只沿未绑定、拾取绑定、装备绑定、账号绑定单向推进，迁移按帧号登记。

关键方法签名：
NewEquipBondWarden(cfg BondConfig) *EquipBondWarden
Config() BondConfig
RegisterItem(itemID string) (BondRecord, error)
BondOnPick(itemID string, frame int64) (BondRecord, error)
BondOnEquip(itemID string, frame int64) (BondRecord, error)
BondAccount(itemID string, frame int64) (BondRecord, error)
Unbind(itemID, credential string, frame int64) (BondRecord, error)
TransferCheck(itemID, channel string) (Verdict, error)
SettleFrame(frame int64) (FrameMark, error)
FrameEvents(frame int64) []string
ItemOf(itemID string) (BondRecord, bool)
RemoveItem(itemID string) (BondRecord, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 物品标识非空且唯一，新登记为未绑定；重复返回 ErrItemExists，数量到上限返回 ErrItemLimit。
2. 绑定沿未绑定、拾取绑定、装备绑定、账号绑定单向推进，只能前进或保持；任何回退返回 ErrBondRegression。
3. 同状态重复迁移幂等，保留首次迁移帧号，不再写第二条帧记录；同一帧多件物品各自独立登记，FrameEvents 按物品标识升序返回。
4. 迁移帧号从 1 起，不得早于当前已结算帧，也不得超过已结算帧加前瞻上限；越界分别返回 ErrFrameOrder 与 ErrFrameRange。
5. 结算帧严格大于当前已结算帧且不超过前瞻上限，结算把该帧及之前的待定迁移转为已提交并返回清理条数；重复或回退结算返回 ErrFrameOrder。
6. 转移预检只对交易与邮件两个通道有效，其他通道返回 ErrInvalidChannel；只有未绑定且无不可逆标记的物品才放行。
7. 已提交绑定在交易与邮件通道一律拒绝，原因为 bonded；待定迁移原因为 migrating，两者不得混同。
8. 解绑只接受拾取绑定与装备绑定；未绑定返回 ErrNotBound，账号绑定与带不可逆标记的记录一律返回 ErrIrreversible。
9. 解绑凭据一次性：空白返回 ErrInvalidCredential，已使用返回 ErrCredentialSpent；核销与不可逆标记写入同一提交，解绑后物品回到未绑定但只读，不能再进入任何绑定迁移。
10. 解绑失败不得消耗凭据，同一凭据在失败解绑之后仍可给另一件物品使用。
11. 删除只允许未绑定且无待定迁移的物品，迁移提交前删除返回 ErrMigrationPending；账号绑定物品在角色间转移时归属不变，交易与邮件仍按账号绑定拒绝。
12. 快照覆盖已结算帧、全部绑定记录与已用凭据，恢复后预检结果一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：绑定只进不退，账号绑定与不可逆记录不可解绑；凭据一次性核销，失败不消耗；迁移帧号单调且受前瞻上限约束，结算只能前进；快照恢复原子生效，同一帧多件物品互不影响。

验收：交回三张对照表，第一张按帧号列出每件物品的迁移与结算结果，第二张列出交易与邮件通道在迁移前后与结算后的预检结论，第三张列出每张凭据的使用与剩余可用状态，三张表逐行对应；go test ./... 15 条全部通过，不改用例、不跳过、不按固定输入写死。

## 运行方式

```bash
go test ./...
```
