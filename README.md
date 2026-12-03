# batch57-go-game-dev-21 / turn_order_scheduler

模块路径：`gsb/batch57-go-game-dev-21`
包名：`task`
实现文件：turn_order_scheduler.go
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-dev-21` 导入实现）

## 题面

一轮对战回合里，插入行动之后，下一回合的出手顺序被改写；两名速度相同的行动者连续三个回合先手来回跳；延迟行动在同一回合被反复使用，同一名行动者一直停在回合末。请在模块 gsb/batch57-go-game-dev-21 的文件 turn_order_scheduler.go 中实现包名 task、核心类型 TurnOrderScheduler 的回合行动顺序调度器。

公开方法：
NewTurnOrderScheduler(cfg TurnConfig) *TurnOrderScheduler
Config() TurnConfig
AddActor(id string, speed int, tieKey string) (Actor, error)
RemoveActor(id string) (Actor, error)
StartRound() (RoundState, error)
BaseOrder() []string
CurrentOrder() []TurnSlot
ActiveActor() string
InsertAct(actorID string) (RoundState, error)
DelayAct(actorID string) (RoundState, error)
Advance() (RoundState, error)
EndRound() (RoundState, error)
QuotaOf(actorID string) int
ActorOf(actorID string) (Actor, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. 行动者登记时标识去空白后必须唯一，速度为正，稳定键非空；速度与稳定键只在登记时写入，回合内不得改写；行动者数量有上限，超限拒绝登记。
2. 开回合按速度降序生成基准序，同速按稳定键升序，稳定键也相同时按标识升序；基准序只由登记数据推导，与上一回合的行动过程无关。
3. 插入行动只作用于当前回合，位置紧跟在当前行动位之后；每名行动者每回合最多插入一次，整回合插入次数有上限，超限拒绝。
4. 插入不写入基准序；下一回合重新按登记数据计算，本回合的插入不影响下一回合任何位置的先后。
5. 延迟行动只允许当前行动者，把该行动位移到回合末并消耗一次额度；额度按行动者每回合重置，与插入次数互不占用。
6. 额度用尽后再次延迟返回额度耗尽，顺序与游标保持不变；非当前行动者延迟返回非当前行动。
7. 回合推进按逻辑轮次移动游标；游标走完表示本轮行动耗尽，必须显式收回合，收回合之后才能开下一回合；收回合保留当前顺序作为终态记录，游标停在末尾。
8. 未开回合时插入、延迟、推进、收回合都返回无开启回合；已开启时重复开回合返回回合已开启。
9. 插入与延迟在同一回合叠加时，以当前游标为基准重新定位插入位，不改变已消耗的额度与已用插入标记。
10. 行动者在回合中被移除时，其未执行的行动位一并移除，游标落到原位置之后的下一名行动者。
11. 快照包含行动者、基准序、当前顺序、游标、当前行动者、已用插入与剩余额度；恢复原子，损坏载荷返回错误且已有状态不变。
12. 同速行动者连续三个回合的基准序必须完全一致，任何回合内操作都不得改变下一回合的同速先后。

硬约束：回合内操作不得改写基准序，同速先后只由稳定键与标识决定；插入次数与延迟额度都是每回合重置的硬上限，用尽即拒绝；快照恢复后游标、额度与已用插入必须与保存时一致。

验收：交回三个连续回合的基准序对照、插入与延迟叠加前后的当前顺序、额度用尽与收回合后的状态，以及同速行动者每回合的先手排列；本地跑 go test ./... 时不允许出现未通过或跳过的用例。

## 运行方式

```bash
go test ./...
```
