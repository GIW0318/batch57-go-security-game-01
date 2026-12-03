# batch57-go-game-av-07 / jitter_depth_controller

模块路径：`gsb/batch57-go-game-av-07`
包名：`task`
实现文件：`jitter_depth_controller.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-av-07` 导入实现）

## 题面

对局语音里序号 0 到 5 的帧在三个 tick 内全部到达，缓冲却在同一个 tick 里连出四帧，播放端出现明显加速；另一路连续迟到的流把目标深度一路推到上限，之后再多的准时帧也降不下来，欠载时输出又停在旧帧上不标记。控制器把迟到、准时与欠载混在一起统计，调整历史里也看不出每次改动的依据。请在模块 `gsb/batch57-go-game-av-07` 的文件 `jitter_depth_controller.go` 里实现包名 `task`、核心类型 `JitterDepthController` 的抖动缓冲深度控制器。

关键方法签名：
NewJitterDepthController(cfg JitterConfig) *JitterDepthController
Config() JitterConfig
Push(seq uint64, payload string, arrivalTick int64) (JitterFrame, error)
Tick(tick int64) (TickResult, error)
Pending() []uint64
Depth() (int, int)
SetBounds(min, max int) error
FrameStateOf(seq uint64) (JitterFrame, bool)
LastOutput() (JitterFrame, bool)
Stats() JitterStats
Adjustments() []DepthAdjustment
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 帧按序号进入重排窗，序号到期望 tick 的映射为序号乘以帧间隔；载荷去空白后不能为空、到达 tick 不能为负，否则返回 ErrInvalidFrame。
2. 目标深度初始值夹在上下限之间，上下限至少为一；SetBounds 的新下限小于一或上限小于下限返回 ErrBoundsRange，目标深度按新范围夹取，上下限不能被设成零或负数。
3. 重排窗最多容纳 MaxWindow 帧，超出返回 ErrWindowFull；序号不大于最后输出序的帧返回 ErrStaleFrame，被丢弃的帧计入丢弃统计。
4. 窗内已有序号再次到达时，即使到达 tick 更晚也直接丢弃，返回 ErrDuplicateFrame，不刷新该序号的期望 tick，也不能顺带调整目标深度。
5. 到达 tick 大于期望 tick 记为迟到，否则记为准时；恰好等于期望 tick 按准时处理，不触发深度上调。
6. 连续迟到达到上调阈值且距上次调整不少于最小调整 tick 时，目标深度加一，不超过上限；连续准时达到下调阈值且高于下限时减一。阈值按连续到达次数计，不按 tick 数计。
7. 每次深度调整记录调整 tick、前后值与原因，连续计数清零；距上次调整不足最小间隔时保持目标不变，调整历史按发生顺序保留。
8. Tick 按给定逻辑 tick 推进；回退或负数返回 ErrTickOrder；同一 tick 重复调用返回同一结果，不重复输出。
9. 只有窗内帧数达到目标深度才允许输出，且每 tick 最多输出一帧，取最小待输出序号，其余帧继续留在窗内等下一 tick。
10. 欠载时本次 tick 不输出，保留最后输出帧并标记欠载，最后输出序不推进。
11. 缓冲清空后一次突发多帧，先填到目标深度再逐 tick 输出，不在同一 tick 连续输出，每次突发都从目标深度重新起算。
12. 快照保存重排窗、目标深度、最后输出与统计；恢复后待输出序号与目标深度一致，损坏载荷返回 ErrBadSnapshot 且现有窗不变。

硬约束：帧序由序号与传入 tick 唯一确定，不读取本机时钟，也不依赖真实音频设备；每 tick 至多输出一帧；目标深度有上下限，两次调整之间有最小 tick 间隔；快照恢复要保持待输出窗与最后输出序一致，统计计数只增不减。错误码除上面列出的以外不再增加。交付时给出一次欠载到恢复过程的 tick、目标深度与输出序号三列对照。

## 运行方式

```bash
go test ./...
```
