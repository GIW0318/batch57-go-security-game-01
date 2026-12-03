# 输入环核对清单 — `ReplayInputRing`

- 模块：`gsb/batch57-go-game-dev-06`
- 实现文件：`replay_input_ring.go`（包名 `task`，仅使用标准库 `encoding/json` / `errors` / `fmt` / `sort` / `sync`）
- 测试目录：`tests/`（15 条用例原样运行，未改动）
- 核对日期：2026-12-04（Asia/Shanghai）
- 实测环境：`go version go1.23.4 linux/amd64`

## 0. 实测总览

| 验证项 | 命令 | 实测结果 |
| --- | --- | --- |
| 15 条验收用例 | `go test ./... -v -count=1` | `tests` 包 `ok`，`--- PASS` 共 **15/15**，无 FAIL |
| 静态检查 | `go vet ./...` | 无输出，退出码 0 |
| 格式 | `gofmt -l replay_input_ring.go` | 无输出（文件已格式化） |
| 竞态 | `go test -race ./tests/` | `ok gsb/batch57-go-game-dev-06/tests` |
| 重复稳定性 | `go test ./... -count=5` | 5 轮全部 `ok` |
| 补充边界断言 | 临时核对程序（54 项断言，核对后已删除） | `54 PASS / 0 FAIL`，输出 `ALL SCRATCH CHECKS PASSED` |

> 沙箱内默认 `GOCACHE` 指向只读目录，复现时可加 `GOCACHE=/tmp/gocache-uid66173`；正常环境直接 `go test ./...` 即可。

## 1. 核对基准（实现口径）

- 身份三元组：`(PlayerID, Tick, Seq)`；玩家内部用 `map[inputKey]ReplayInput` 存储，同一身份在待应用区与已应用集合中各至多一条。
- `PushInput` 判定优先级：字段校验 → 玩家建立/玩家数上限 → 身份去重（已应用 / 待应用）→ 迟到（`tick <= watermark`）→ 超窗（`tick > watermark+MaxReorderTicks`，边界等号合法）→ 待应用区总数上限 → 入缓冲。
- 缺口仅三类（与骨架声明的常量一致）：`late`、`beyond_window`、`ring_full`；每次拒绝追加一条 `Gap{PlayerID,Tick,Reason}`，`Gaps` 按 `Tick` 升序、再按 `Reason` 升序返回。字段非法（`ErrInvalidInput`）与玩家数超限（`ErrPlayerLimit`）在建立/准入之前拒绝，不产生缺口记录（这两类没有对应的缺口原因常量与玩家台账）。
- 水位只由 `Advance` 推进：从 `watermark+1` 起逐 tick 检查，tick 内按 `Seq` 升序应用；遇到第一个无待应用输入的 tick 立即停止；水位等于“实际应用过的最后 tick”，永不回退。
- 所有查询返回拷贝后的排序切片；`PlayerStats` / `Stats` 计数直接来自同一批 map/切片长度，与 `BufferedInputs` / `AppliedInputs` / `Gaps` / `WatermarkOf` 逐项一致。

## 2. 四类输入核对清单

### 2.1 重复身份（幂等，缺口计数均为 0）

| # | 输入序列（玩家/tick/seq/负载） | 期望返回 | 状态与计数 | 缺口计数 | 实测依据 |
| --- | --- | --- | --- | --- | --- |
| D1 | 首次推入 `p1/1/1/"a"`（`newRing`，W=5、Limit=8） | `nil` 错误，`Status=buffered`，`PushResult.Watermark=0` | 建立 `p1`，水位 0；`BufferedInputs(p1)` 1 条；`Stats{Players:1,Buffered:1,Applied:0}` | 0 | `TestPushInputBuffers` PASS |
| D2 | 应用后重复同一身份：先 `p1/1/1/"a"` → `Advance(p1,1)`（wm=1，Applied=1），再推 `p1/1/1/"a"` | `nil` 错误，`Status=applied` | `AppliedInputs(p1)` 仍为 **1** 条；`Stats.Applied=1,Buffered=0`；`WatermarkOf=1` 不变；`PushResult.Input.Payload="a"` | 0 | `TestDuplicateAppliedPushIsIdempotent` PASS |
| D3 | D2 的强校验变体：重复时负载改成 `"DIFFERENT"` | `nil`，`Status=applied` | `PushResult.Input` 与 `LookupApplied(p1,1,1)` 的负载都仍是第一次的 `"first"`；已应用集合不新增 | 0 | 临时核对程序 `dup-applied keeps first payload` 等 6 项 PASS |
| D4 | 待应用区重复：连续推两条 `p1/2/1`，负载分别 `"a"` / `"a"` | 两次均 `nil`、`Status=buffered` | `BufferedInputs(p1)` 长度 **1**；`Stats.Buffered=1` | 0 | `TestDuplicateBufferedPushIsIdempotent` PASS |
| D5 | D4 强校验变体：第二条负载 `"buf-second"` | 两次 `buffered` | 仅剩 1 条且负载为第一次的 `"buf-first"`，后到负载不覆盖；`PlayerStats{Buffered:1,Applied:0,Gaps:0}` | 0 | 临时核对程序 `dup-buffered single record first payload` 等 3 项 PASS |
| D6 | 快照恢复后重复“已应用”旧 tick：快照含 t1/t2 已应用（wm=2），恢复后推 `p1/1/1/"AFTER-RESTORE"` | `nil`，`Status=applied` | 返回/查询负载为快照中第一次的 `"a"`；水位仍 **2**；`AppliedInputs` 仍 2 条，不产生新应用记录 | 0 | 临时核对程序 `post-restore applied duplicate idempotent`、`...watermark unchanged` PASS（对应题面行为 12） |
| D7 | 快照恢复后重复“待应用”身份：快照中 t3 在待应用区，恢复后再推 `p1/3/1/"c"` | `nil`，`Status=buffered` | 待应用区不新增；`Advance(p1,3)` 只应用 t3 一次（`Applied` 1 条）；`Stats.Applied=3`（恢复的 2 + 新应用的 1） | 0 | `TestSnapshotRestoreKeepsWatermarkAndRing` PASS |

结论：同一 `(玩家,tick,序号)` 无论处于已应用、待应用还是快照恢复之后，都只存储/应用一次；重复身份在任何拒绝判定之前命中，因此不报错、不覆盖、不记缺口。

### 2.2 重排窗口内外（边界等号接收，严格超出拒绝并记 1 条缺口）

默认窗口 `MaxReorderTicks=5`（`newRing`）；边界用例使用 `MaxReorderTicks=3`。

| # | 场景与输入 | 期望状态 / 错误 | 缺口计数与内容 | 水位与缓冲 | 实测依据 |
| --- | --- | --- | --- | --- | --- |
| W1 | 题面断线片段：wm=0、W=5，**先到 t5 后到 t4**（中间 t1–t3 缺失） | 两条均 `buffered`（t5 恰等于 `0+5` 边界，必须接收） | 0 条 | `Advance(p,5)` 因 t1 无输入立即停止：`Watermark=0`、`Applied=0`；t4/t5 保留且 `BufferedInputs` 排序为 `[t4,t5]`；补齐 t1–t3 后再 `Advance(5)` 按 t1→t5 全部应用，wm=5 | 临时核对程序 `incident stop at missing tick1` / `incident healed` 等 5 项 PASS；停止语义另由 `TestAdvanceStopsAtFirstMissingTick` PASS 覆盖 |
| W2 | 窗口内乱序按 tick 归位：t1–t3 已应用（wm=3），先推 `t5/"late-five"` 再推 `t4/"late-four"`（W=5，上界 8） | 两条均 `buffered`；`Advance(p1,5)` 成功 | 0 条 | `Update.Watermark=5`、`Applied` 2 条且顺序为 `[t4,t5]`（按 tick 升序，不是到达序 t5→t4） | `TestReorderInsideWindowAppliesInTickOrder` PASS |
| W3 | 窗口下边界（wm=0、W=3）：推 `t3`（=0+3）再推 `t4`（>0+3） | t3 `buffered` 且无错；t4 返回 `ErrInputBeyondWindow`、`Status=beyond_window` | **1 条**：`{PlayerID:"p", Tick:4, Reason:"beyond_window"}` | t3 仍在待应用区（排序后仅 `[t3]`）；水位仍 0；被拒 t4 不入缓冲 | 临时核对程序 `window boundary tick==wm+max accepted` / `window tick>wm+max rejected` 等 5 项 PASS（对应行为 5 的等号边界） |
| W4 | 推进后的窗口边界（W=3）：t1 应用后 wm=1，推 `t5`；上界 `1+3=4`，`5>4` | `ErrInputBeyondWindow`，`Status=beyond_window` | **1 条** `{p1,5,beyond_window}`；`Gaps(p1)` 长度 1 | `BufferedInputs(p1)` 为空；`WatermarkOf=1` 不变 | `TestBeyondWindowRejected` PASS |
| W5 | 推进后等号边界（wm=1、W=3）推 `t4`（=1+3），随后推 `t5` | t4 `buffered` 接收；t5 `beyond_window` 拒绝 | 1 条 beyond_window（t5） | t4 保留在待应用区；水位不变 | 临时核对程序 `post-wm boundary wm+max accepted (4)` / `...rejected (5)` / `post-wm gaps count=1` PASS |

结论：窗口判定为 `tick <= watermark + MaxReorderTicks` 接收；乱序输入在窗口内按 `(tick,seq)` 排序后由 `Advance` 连续应用；超窗输入一律拒绝、追加 1 条 `beyond_window` 缺口且不触碰任何已有输入与水位。

### 2.3 水位推进与硬上限（连续才前进，遇缺即停）

| # | 场景与输入 | 期望结果 | 缺口计数 | 关键状态 | 实测依据 |
| --- | --- | --- | --- | --- | --- |
| A1 | 连续三 tick：`p1/1/1/a`、`2/1/b`、`3/1/c` → `Advance(p1,3)` | 无错；`Previous=0`、`Watermark=3`、`Applied` 3 条 | 0 | `Applied` 顺序 tick=1,2,3；`Update.Buffered=0`；`BufferedInputs` 为空 | `TestAdvanceAppliesContiguousTicks` PASS |
| A2 | 同一 tick 内序号乱序：t1 依次推 seq=2(`b`)、seq=1(`a`)、seq=3(`c`) → `Advance(p1,1)` | 无错；`Applied` 3 条 | 0 | 应用顺序 Seq=`[1,2,3]`；`LookupApplied(p1,1,1)` 负载 `"a"`；`PlayerStats` = `{wm:1, Applied:3, Buffered:0}` | `TestAdvanceOrdersSequencesInsideTick` PASS |
| A3 | 首个缺失 tick 即停：推 t1 与 t3 → `Advance(p1,3)` | 无错；`Watermark=1`、`Applied` 仅 t1 | 0 | t3 留在待应用区（`BufferedInputs=[t3]`）；`WatermarkOf(p1)=1`；`Update.Buffered=1` | `TestAdvanceStopsAtFirstMissingTick` PASS |
| A4 | 缺口后补再推进：A3 之后补推 t2 → 再次 `Advance(p1,3)` | 无错；第二次 `Watermark=3`、本次 `Applied=[t2,t3]` | 0 | 累计 `Stats.Applied=3`，t1/t2/t3 各应用一次，无重复 | 临时核对程序 `gap filled later advances contiguously to 3` / `no duplicate application total` PASS |
| A5 | 迟到新鲜身份：t1s1 已应用（wm=1），推 `p1/1/2/"b"`（同 tick 不同 seq、身份未应用） | `ErrInputTooLate`，`Status=late` | **1 条** `{p1,1,late}` | 水位保持 1；`Applied=1,Buffered=0` | `TestLateInputRecordsGap` PASS |
| A6 | 连续两条迟到（t1s2、t1s3） | 均 `ErrInputTooLate`/`late` | **2 条**，排序后均为 tick=1、reason=`late`（稳定保留追加序） | `PlayerStats{wm:1,Applied:1,Buffered:0,Gaps:2}` | 临时核对程序 `late gap count=2` 等 3 项 PASS |
| A7 | `Advance` 参数校验：未知玩家 `ghost`；已知玩家 wm=0 时 `upto=0`；先 `Advance(p1,2)` 到 wm=2 再 `upto=1` | 分别为 `ErrInvalidInput`、`ErrInvalidInput`、`ErrWatermarkRegression`（`errors.Is` 均成立） | 不新增缺口 | 失败调用不改变水位；另测 `upto==watermark`（=2）为合法空推进：`Previous=Watermark=2`、`Applied` 0 条 | `TestAdvanceValidation` PASS；等号空推进由临时程序 1 项 PASS |
| A8 | 玩家水位互相独立：p1 推 t1 后 `Advance(p1,2)`（t2 缺失，停在 wm=1）；p2 推 t2 未推进 | p1 更新 `Watermark=1` | 0 | `WatermarkOf(p2)=0`；`BufferedInputs(p2)` 1 条；`Stats{Players:2,Buffered:1,Applied:1}` | `TestPlayersKeepIndependentWatermarks` PASS |
| A9 | 待应用区硬上限（`RingLimit=2`）：p1 推 t2、t3（总数=2），再推 p1/t4 | `ErrRingFull`，`Status=ring_full` | **1 条** `{p1,4,ring_full}`（测试断言 reason 为 `ring_full`） | 已有 t2、t3 原样保留且排序不变；不覆盖、不挤掉；`Stats.Buffered=2` | `TestRingLimitRejectsWithoutOverwrite` PASS |
| A10 | 上限为跨玩家全局总量：`RingLimit=2`，p1 推 t2、p2 推 t3（总数 2），p1 再推 t4 | `ErrRingFull`/`ring_full` | p1 **1 条** ring_full，p2 **0 条** | 两个玩家各保留 1 条待应用；`Stats.Buffered=2` | 临时核对程序 `global ring cap` 等 3 项 PASS |
| A11 | 玩家数硬上限（`MaxPlayers=2`）：建 p1、p2 后推 p3 | `ErrPlayerLimit` | 不记缺口（p3 不建立状态） | `Stats.Players=2`；p1/p2 状态不受影响 | `TestPlayerLimit` PASS |
| A12 | 输入字段硬校验：空 PlayerID；Tick=0；Seq=0；Payload 为 17 字节（`MaxPayloadBytes=16`，`"0123456789abcdefg"`） | 全部 `ErrInvalidInput`（`errors.Is`） | 0 | 校验在建立状态前返回，不落任何输入/缺口 | `TestPushInputValidation` PASS |

结论：水位只沿“从 wm+1 开始且每个 tick 至少有一条待应用输入”的连续前缀前进；序号在 tick 内升序；所有硬上限（缓冲总量、窗口、玩家数、负载字节）超限即拒绝，其中 late/beyond_window/ring_full 三类按次追加缺口，已有未消费输入绝不被覆盖。

### 2.4 快照恢复（待应用仍待应用，已应用不再应用）

快照为标准库 JSON 信封（`version:1` + 每玩家 `player_id/watermark/buffered/applied/gaps`），实测快照样例（含缺口）：

```json
{"version":1,"players":[{"player_id":"p1","watermark":2,"buffered":[{"PlayerID":"p1","Tick":3,"Seq":1,"Payload":"c"},{"PlayerID":"p1","Tick":4,"Seq":1,"Payload":"d"}],"applied":[{"PlayerID":"p1","Tick":1,"Seq":1,"Payload":"a"},{"PlayerID":"p1","Tick":2,"Seq":1,"Payload":"b"}],"gaps":[{"PlayerID":"p1","Tick":2,"Reason":"late"}]}]}
```

| # | 场景 | 期望结果 | 缺口/计数 | 实测依据 |
| --- | --- | --- | --- | --- |
| S1 | 官方往返：p1 推 t1/t2 并 `Advance(2)`（wm=2，Applied=a,b），再推 t3（buffered=c）；`Snapshot()` → 全新 `newRing()` 执行 `Restore` | `Snapshot` 非空无错；`Restore` 无错 | 无缺口 | `TestSnapshotRestoreKeepsWatermarkAndRing` PASS |
| S2 | S1 恢复后逐项比对 | `WatermarkOf(p1)=2`；`AppliedInputs(p1)` 2 条；`BufferedInputs(p1)` 恰为 `[t3]` | — | 同上测试断言 PASS |
| S3 | 恢复后推 t3 同身份（重复待应用） | `Status=buffered` 无错；再 `Advance(p1,3)` → `Watermark=3`、本次 `Applied` 1 条（t3） | 缺口仍 0 | 同上测试；恢复后 `Stats.Applied=3` PASS（t3 只应用一次） |
| S4 | 恢复后重复已应用旧 tick（t1s1，负载改 `"AFTER-RESTORE"`） | `Status=applied` 无错；负载仍为快照首条 `"a"`；水位保持 2；Applied 条数不增 | 0 | 临时核对程序 3 项 PASS（行为 12） |
| S5 | 缺口与统计随快照恢复：快照含 1 条 late（t2）、buffered t3/t4、applied t1/t2；恢复后 | `Gaps(p1)` 1 条 `{p1,2,late}` 且排序正确；`PlayerStats`=`{wm:2,Buffered:2,Applied:2,Gaps:1}`；`Stats`=`{Players:1,Buffered:2,Applied:2,Gaps:1,Limit:8}`，与各查询一致 | 缺口计数 1 且不丢失 | 临时核对程序 `restored gaps preserved sorted` / `restored stats consistent` PASS |
| S6 | 恢复后连续尾部一次推进：在 S5 基础上 `Advance(p1,4)` | `Watermark=4`、本次 Applied=`[t3(c),t4(d)]` 2 条；之后 `Stats{Applied:4,Buffered:0}`；再推 t3 重复 → `applied` 且负载 `"c"`，Applied 仍 4 | 0 | 临时核对程序 `restored advance applies t3,t4 once` 等 4 项 PASS |
| S7 | 非法字节 / 身份冲突 `Restore` 必须返回 `ErrBadSnapshot`（`errors.Is`） | 7 种数据全部拒绝：非 JSON 垃圾、空字节、`version:9`、buffered 内重复身份、buffered/applied 同一身份重叠、同玩家重复两条、输入 `PlayerID` 与玩家记录不一致 | 不载入任何状态 | 临时核对程序 7 项 `bad snapshot: ...` PASS |
| S8 | `Restore` 语义为整体替换：向已含 `ghost-player` 的环恢复 p1 快照 | 无错；`ghost-player` 不存在；`p1` 水位可读；`Stats.Players=1` | — | 临时核对程序 `restore replaces prior state` PASS |

结论：快照完整保存水位、待应用、已应用与缺口；恢复后三类集合与水位逐项可比，重复输入继续幂等，已应用身份绝不会二次应用；损坏或冲突快照一律 `ErrBadSnapshot`，不会半载入。

## 3. `tests/` 15 条用例实测映射（文件未改动）

| 用例 | 覆盖类别 | 实测 |
| --- | --- | --- |
| `TestPushInputValidation` | A12 字段硬校验 | PASS |
| `TestPushInputBuffers` | D1 / 玩家建立与初始水位 | PASS |
| `TestDuplicateAppliedPushIsIdempotent` | D2 重复已应用 | PASS |
| `TestDuplicateBufferedPushIsIdempotent` | D4 重复待应用 | PASS |
| `TestAdvanceAppliesContiguousTicks` | A1 连续推进与应用顺序 | PASS |
| `TestReorderInsideWindowAppliesInTickOrder` | W2 窗口内乱序按 tick 应用 | PASS |
| `TestAdvanceStopsAtFirstMissingTick` | A3 遇缺即停 | PASS |
| `TestLateInputRecordsGap` | A5 迟到 + late 缺口 | PASS |
| `TestBeyondWindowRejected` | W4 超窗 + beyond_window 缺口 | PASS |
| `TestRingLimitRejectsWithoutOverwrite` | A9 缓冲上限不覆盖 | PASS |
| `TestPlayerLimit` | A11 玩家数上限 | PASS |
| `TestAdvanceValidation` | A7 Advance 三类校验 | PASS |
| `TestAdvanceOrdersSequencesInsideTick` | A2 tick 内序号升序 | PASS |
| `TestSnapshotRestoreKeepsWatermarkAndRing` | S1–S3 快照往返与恢复后幂等 | PASS |
| `TestPlayersKeepIndependentWatermarks` | A8 玩家水位隔离 | PASS |

实测命令输出尾部：

```text
--- PASS: TestPushInputValidation
...（共 15 条 --- PASS）
PASS
ok  	gsb/batch57-go-game-dev-06/tests	0.003s
```

## 4. 交付与复现

- 交付文件：`replay_input_ring.go`（完整实现，替换原 `errNotImplemented` 骨架；公开接口与类型定义保持题面签名）。
- 本清单：`INPUT_RING_CHECKLIST.md`。
- 复现：在仓库根目录执行 `go test ./...`（必要时设置可写的 `GOCACHE`）；查看明细执行 `go test ./tests/ -v`。
- 本清单所有“实测依据”中的计数均来自上述 15 条用例的断言与一次性补充核对程序的真实输出；补充程序位于隐藏临时目录 `.scratch/check`，核对完成后已删除，不进入交付与 `go test ./...` 范围。
