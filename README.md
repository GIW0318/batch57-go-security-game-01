# batch57-go-game-dev-09 / soft_pity_weighter

模块路径：`gsb/batch57-go-game-dev-09`
包名：`task`
实现文件：`soft_pity_weighter.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-dev-09` 导入实现）

## 题面

某个互斥组的抽取权重在命中之后没有回落，下十次抽取仍然按封顶值计算，本该恢复的普通权重被一直抬高；两个互斥组的连续未出计数又写在同一条记录上，一个组的运气会推高另一个组的权重；权重累加时也不看组上限，计数继续在封顶之上叠加。请在模块 gsb/batch57-go-game-dev-09 的文件 soft_pity_weighter.go 中实现包名 task、核心类型 SoftPityWeighter 的组权重推进。

关键方法签名：
NewSoftPityWeighter(cfg PityConfig) *SoftPityWeighter
Config() PityConfig
DeclareGroup(groupID string, baseWeight, step int) (GroupState, error)
GroupOf(groupID string) (GroupState, bool)
WeightOf(groupID string) (int, bool)
CapGroup(groupID string, cap int) (GroupState, error)
Draw(groupID string, frame int64, roll int) (DrawResult, error)
OnHit(groupID string, frame int64) (GroupState, error)
OnMiss(groupID string, frame int64) (GroupState, error)
Groups() []GroupState
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 组标识非空且唯一，标识为空返回 ErrInvalidGroup，重复声明返回 ErrGroupExists，组数达到配置上限返回 ErrGroupLimit；基础权重取 1 到 100、提升步长取 1 到 100，越界分别返回 ErrInvalidWeight 与 ErrInvalidStep，失败调用不得留下半个组。
2. 声明时组上限默认取配置的权重上限，当前权重等于基础权重，连续未出计数、抽取数、命中数都从 0 开始；查询组、查询权重与列表都返回同一份记录。
3. 权重只由本组的连续未出计数决定：权重等于基础权重加计数乘步长，超过组上限时按组上限封顶；WeightOf 与抽取使用同一个口径，不允许出现两套算法；查询、调整上限与抽取遇到未声明的组返回 ErrGroupNotFound。
4. 命中在同一个提交里完成计数清零与权重回落：计数归零、命中数加一、权重回到基础权重；未出把计数加一，计数到达配置上限后不再增加，权重停在上限。
5. 抽取按调用方给出的 0 到 99 的百分位判定：百分位小于当前权重即命中，等于或大于即未出；越界返回 ErrInvalidRoll，且不改变任何组；抽取结果同时带回帧号、帧内序号、判定权重与命中标记，便于逐帧比对。
6. 帧号只能不降：小于上一帧的调用返回 ErrFrameOrder 且不改变任何组；同一帧内多次调用按到达顺序编帧内序号，序号从 1 开始。
7. 组之间完全隔离：一个组的计数、权重、命中与抽取都不影响另一个组的任何字段，跨组读不到对方的计数，也不存在共享的默认组，未声明的组一律按不存在处理。
8. 组上限可以调整，但必须落在基础权重与配置权重上限之间，越界返回 ErrCapRange；调整只改上限并按当前计数重算权重，不回改连续未出计数。
9. 同一帧内对同一组的多次抽取按帧内序号的先后逐次推进，后一次必须看到前一次留下的计数与权重。
10. 快照覆盖每组的计数、权重、上限、命中与抽取数以及帧序；恢复后计数与权重一致、帧号继续单调，载荷损坏返回 ErrBadSnapshot 且现有内容不变。

硬约束：权重只由帧号与计数决定，同样的帧序与百分位必须得到同样的结论；组数、计数与权重三处都有上限且不允许越界写入；同一帧的序号推进与命中清零必须在同一把锁内完成。交付时把两个互斥组在同一串帧号下的权重逐帧并排列出，每行的计数、权重与命中标记要能对得上，并给出一张命中前后权重回落的对照。

## 运行方式

```bash
go test ./...
```
