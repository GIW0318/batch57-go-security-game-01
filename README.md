# batch57-go-game-dev-28 / spawn_budget_director

模块路径：`gsb/batch57-go-game-dev-28`
包名：`task`
实现文件：`spawn_budget_director.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-dev-28` 导入实现）

## 题面

野外地图的刷怪节拍最近出现两处对不上的现象：同一区域在一个 tick 内生成的精英数量超过了存活上限，下一 tick 又整批消失；另一个区域明明还剩波次预算，延后表里的请求却迟迟不补入，补入时还跳过了排在前面的高优先请求。请在模块 `gsb/batch57-go-game-dev-28` 的文件 `spawn_budget_director.go` 里实现包名 `task`、核心类型 `SpawnBudgetDirector` 的刷怪预算调度。

关键方法签名：
NewSpawnBudgetDirector(cfg SpawnConfig) *SpawnBudgetDirector
Config() SpawnConfig
RegisterZone(zoneID string, aliveCap, waveBudget int) (ZoneState, error)
BeginTick(tick uint64) ([]ZoneState, error)
Admit(req SpawnRequest) (SpawnResult, error)
ReleaseSlot(zoneID string, count int) (ZoneState, error)
Refill(zoneID string, limit int) ([]SpawnResult, error)
Deferred(zoneID string) []DeferredEntry
ZoneStateOf(zoneID string) (ZoneState, bool)
Zones() []string
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 区域标识非空且唯一，存活上限与波次预算必须为正；重复注册返回 ErrZoneExists，空标识或非正数返回 ErrInvalidZone，注册数到配置上限返回 ErrZoneLimit。
2. tick 只能前进：BeginTick 传入不大于当前 tick 的值返回 ErrTickOrder 且不改动任何状态；前进后所有区域的已用预算清零，存活占用与延后表原样保留，返回按区域标识升序排列的状态列表。
3. 提交请求校验请求标识、优先级与数量：优先级只有 1、2、3 三档，3 最高；数量在 1 到配置上限之间；未知区域返回 ErrZoneNotFound，空标识、越界数量、重复请求标识返回 ErrInvalidRequest，越界优先级返回 ErrInvalidPriority。
4. 每 tick 的预算按优先级乘以数量计价，普通 1、老兵 2、精英 3。预算足够时整单生成，扣预算与占存活位在一次提交内同时完成，任何一步失败都不留半状态。
5. 预算不足但仍有剩余时，请求降为普通档生成，数量取剩余预算与请求数量的较小值，结果标记 Downgraded 并把 Reason 写成 budget_short；剩余预算为零时返回 ErrBudgetExhausted，不生成也不进延后表。
6. 存活位容纳不下本次获准数量时，整单进入该区域延后表并保留原始数量，不扣预算也不占位，结果 Outcome 为 deferred，Reason 为 alive_full。
7. 延后表条数上限由配置给出；表满时新请求返回 ErrDeferredFull，已在表内的条目原样保留，不被挤掉也不被替换。
8. 延后表按优先级从高到低、同优先按提交序号从小到大排序；Deferred 返回该顺序的条目副本，条目跨 tick 保留。
9. Refill 只补入表头条目：存活位与预算都满足时才生成并把该条目移出延后表；表头放不下就整体停止，不跳过表头去补后面的条目；limit 限制本次最多补入的条数。
10. ReleaseSlot 减少存活占用：数量必须为正且不超过当前占用，否则返回 ErrInvalidRequest 或 ErrSlotUnderflow 并保持原值；释放本身不触发补入，同一 tick 内多次释放后集中补入时，补入只按延后表顺序进行。
11. 同一区域的并发提交必须串行：并发占位总数不得超过存活上限，超出部分按规则进入延后表，不出现负数占用或预算透支。
12. 快照保存 tick、序号、各区域占用与已用预算、延后表以及已见请求标识；恢复后这些值逐项一致，恢复损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：存活上限与波次预算同时生效，占位和扣预算是一次提交；延后表条数有上限，同一优先按提交序稳定；所有推进按逻辑 tick，不读系统时钟。

交付时给出一张对照：同一条请求在预算充足、预算不足、存活位已满三种情形下分别落在哪种结果，并附补入前后延后表的顺序变化；两种材料都必须与代码行为一致。

## 运行方式

```bash
go test ./...
```
