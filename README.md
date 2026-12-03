# batch57-go-game-dev-22 / hit_registration_arbiter

模块路径：`gsb/batch57-go-game-dev-22`
包名：`task`
实现文件：hit_registration_arbiter.go
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-dev-22` 导入实现）

## 题面

一次延迟补偿判定里，同一攻击序号被结算两次，目标掉了两段生命；攻击帧已经落在历史窗口之外，仍然判成命中；护盾与生命的扣减顺序颠倒，护盾还有余量时生命先掉。请在模块 gsb/batch57-go-game-dev-22 的文件 hit_registration_arbiter.go 中实现包名 task、核心类型 HitRegistrationArbiter 的命中登记仲裁器。

公开方法：
NewHitRegistrationArbiter(cfg HitConfig) *HitRegistrationArbiter
Config() HitConfig
HistoryWindow() int
AddTarget(id string, health, shield int) (TargetState, error)
TargetStateOf(id string) (TargetState, bool)
SamplePosition(targetID string, frame int64, x, y int) (PositionSample, error)
RegisterAttack(attack Attack) (HitRecord, error)
ResolveHit(seq int64, targetID string, frame int64) (HitRecord, error)
ApplyDamage(seq int64, targetID string) (TargetState, error)
Dedupe(seq int64, targetID string) bool
AttackRecord(seq int64, targetID string) (HitRecord, bool)
PendingCount() int
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. 目标登记时标识唯一，生命与护盾非负，目标数量有上限；同一目标的采样与攻击记录共用同一标识，标识一经登记不可改名；未登记目标不接受采样与攻击。
2. 位置采样按固定 tick 严格递增，只接受非负帧；同帧重复或倒退帧返回采样非法，采样不读系统时钟。
3. 攻击登记要求序号为正、攻击帧非负、伤害与射程为正；待判定攻击数量有上限，超限拒绝登记。
4. 去重键是攻击序号加目标；重复提交返回已去重状态，不新增记录、不改动目标，也不占用待判定名额。
5. 判定只使用攻击帧与目标历史位置：攻击帧晚于判定帧，或判定帧减攻击帧超过历史窗口，返回窗口外；窗口外判定不消耗伤害，也不改变目标状态。
6. 历史位置取攻击帧之前最近的一次采样；该采样与攻击帧的距离超过历史窗口时按无历史处理并拒绝，无法确定攻击帧当时位置时不得退化为按当前位置判定。
7. 采样位置到攻击原点的距离超过射程判为未命中；命中只把记录置为已判定，不立即扣减。
8. 扣减只发生一次：护盾先吸收，剩余部分扣生命，生命不为负；护盾足够时生命不减少，护盾不足时只有剩余伤害进入生命；已扣减再次扣减返回已结算。
9. 未判定就扣减返回未判定，未命中与窗口外扣减返回已拒绝，不存在的攻击返回攻击不存在。
10. 目标在窗口内发生瞬移时，判定取瞬移前最近一次采样，不用当前位置替代。
11. 同一帧内先后到达的多段命中各自独立结算，护盾余量按到达顺序传递，后一段只能看到前一段扣减后的剩余护盾。
12. 快照包含目标、采样与命中记录，记录中的已判定与已结算标记一并保存；恢复原子，待判定数量按记录重算，损坏载荷返回错误且状态不变。

硬约束：判定与扣减都按逻辑帧推进，不读系统时钟，同一输入得到同一结果；去重键与已结算标记保证同一攻击序号对同一目标只结算一次；历史窗口与待判定数量都是硬上限，超限拒绝而不是截断放行。

验收：交回同一攻击序号两次提交的结果与目标生命、窗口内外各一次判定、护盾与生命的扣减明细，以及恢复快照后的已结算结果；在本地执行 go test ./... 后不得有失败项。

## 运行方式

```bash
go test ./...
```
