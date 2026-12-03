# batch57-go-game-dev-06

## 题面

回放校验在一条断线重连的记录里发现同一 tick 的移动输入被应用了两次，角色位置比原局多走了一段；另一个片段先到 tick 5、后到 tick 4，水位直接停在 5，tick 4 的输入永远留在待应用区。模块按玩家、tick 与序号管理回放输入，重排窗口内的乱序按 tick 与序号应用，水位只沿连续输入前进，快照恢复后已应用输入不得再次应用。

范围：模块路径 gsb/batch57-go-game-dev-06，文件 replay_input_ring.go，包名 task，核心类型 ReplayInputRing，输入类型 ReplayInput，推入结果 PushResult，水位更新 WatermarkUpdate，缺口 Gap，玩家统计 PlayerStats，整体统计 RingStats，配置类型 RingConfig。只使用标准库，tick 是回放内的逻辑帧号，由输入携带，不读墙钟也不依赖网络。

公开接口：
NewReplayInputRing(cfg RingConfig) *ReplayInputRing
Config() RingConfig
PushInput(input ReplayInput) (PushResult, error)
Advance(playerID string, upto int64) (WatermarkUpdate, error)
WatermarkOf(playerID string) (int64, bool)
BufferedInputs(playerID string) []ReplayInput
AppliedInputs(playerID string) []ReplayInput
Gaps(playerID string) []Gap
LookupApplied(playerID string, tick int64, seq int) (ReplayInput, bool)
PlayerStats(playerID string) (PlayerStats, bool)
Stats() RingStats
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. PushInput 要求玩家非空、tick 为正、序号为正、负载字节数不超过 MaxPayloadBytes，任一不满足返回 ErrInvalidInput。
2. 某玩家的第一条输入建立玩家状态，水位从 0 开始；玩家数超过 MaxPlayers 时新玩家返回 ErrPlayerLimit，已存在玩家不受影响。
3. 身份由玩家、tick、序号三者组成：已应用的同一身份返回 applied 且不报错，取第一次应用的负载；仍在待应用区的同一身份返回 buffered 且不报错，后到的负载不得覆盖第一次的负载。
4. tick 小于等于当前水位且该身份未应用时返回 ErrInputTooLate，状态为 late，记一条 late 缺口，水位保持不变。
5. tick 大于水位加 MaxReorderTicks 时返回 ErrInputBeyondWindow，状态为 beyond_window，记一条 beyond_window 缺口；恰好等于水位加 MaxReorderTicks 的输入仍属于窗口内，必须接收。
6. 待应用区总数达到 RingLimit 时返回 ErrRingFull，状态为 ring_full，记一条 ring_full 缺口，已有待应用输入不得被覆盖或挤掉。
7. Advance 要求 upto 不小于 1 且不小于当前水位，否则分别返回 ErrInvalidInput 与 ErrWatermarkRegression；未知玩家返回 ErrInvalidInput。
8. Advance 只应用从水位加一开始连续的 tick：每个 tick 内按序号升序应用，遇到第一个没有待应用输入的 tick 立即停止，水位只推进到实际应用过的最后 tick。
9. Advance 返回 Previous、Watermark、Applied 与 Buffered；Applied 按应用顺序排列，被应用的输入从待应用区移出并进入已应用集合。
10. WatermarkOf 对未知玩家返回假；BufferedInputs 与 AppliedInputs 按 tick 再按序号排序；Gaps 按 tick 再按原因排序；LookupApplied 按身份查询；PlayerStats 与 Stats 的计数必须与上述查询一致。
11. 快照保存每个玩家的水位、待应用输入、已应用输入与缺口；恢复后待应用输入仍是待应用，已应用输入不再应用，水位与快照一致；非法字节或身份冲突返回 ErrBadSnapshot。
12. 恢复后先到旧 tick 的重复输入时返回 applied 且水位不变；已应用集合始终保留第一次的负载，重复身份只做幂等丢弃，不产生新的应用记录。

硬约束：同一玩家同一 tick 同一序号只应用一次，水位只沿连续输入前进且不回退；待应用区上限、重排窗口、玩家数与单条负载字节数都是硬上限，超限一律拒绝并记缺口，不得覆盖未消费输入；快照恢复后重复输入仍保持幂等，已应用集合与水位逐项可比。

验收：交回 replay_input_ring.go 与一份输入环核对清单，逐项写明重复身份、重排窗口内外、水位推进和快照恢复四类输入的期望状态与缺口计数；tests 下 15 条用例不得改动并全部通过，清单与实测结果不符按未交付处理。

## 运行方式

模块路径：`gsb/batch57-go-game-dev-06`  
包名：`task`  
实现文件：`replay_input_ring.go`  
测试目录：`tests/`

```bash
go test ./...
```
