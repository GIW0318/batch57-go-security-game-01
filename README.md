# batch57-go-game-av-01 / av_sync_drift_governor

模块路径：`gsb/batch57-go-game-av-01`
包名：`task`
实现文件：`av_sync_drift_governor.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-av-01` 导入实现）

## 题面

同一段回放的音画对不上：音频按采样计数一路推进，视频按帧号推进，两者在同一个逻辑 tick 上换算出来的位置越差越多，画面口型比声音晚了半拍；上一版实现为了追平，单帧就把视频呈现选择挪了上千个采样，随后几帧又朝反方向挪回，画面在正确位置两侧来回跳。请在模块 `gsb/batch57-go-game-av-01` 的文件 `av_sync_drift_governor.go` 里实现包名 `task`、核心类型 `AvSyncDriftGovernor` 的音画漂移调节器，锚点与校正量分开维护，校正只改变视频呈现选择，不修改音频采样计数。

公开方法签名：
NewAvSyncDriftGovernor(cfg AvSyncConfig) *AvSyncDriftGovernor
Config() AvSyncConfig
SetAnchor(startSample, startFrame, startTick int64) error
Anchor() (Anchor, bool)
SetAudioSampleRate(rate int) error
HoldFrames(ticks int64) error
AdvanceTick() (int64, error)
Tick() int64
FrameIndex() int64
AudioSamples() int64
Observe() (Observation, error)
Correct() (Correction, error)
Resync(reason string) (ResyncRecord, error)
Drift() (int64, error)
Explain() (Explanation, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 时间基只由 tick、采样计数和帧号推导，全程不读墙钟；配置要求 SampleRate 能被 TickRate 整除且每 tick 至少一个采样，FrameDurationTicks、DeadbandSamples、MaxStepSamples、ResyncThreshold 四个值都为正，否则 SetAnchor 返回 ErrInvalidConfig。
2. SetAnchor 写入起始采样、帧号和 tick，任一为负返回 ErrInvalidAnchor；未设锚点时 Observe、Correct、Drift、Explain 均返回 ErrNotAnchored，Anchor 返回 false。
3. 每推进一个 tick，音频按当前采样率增加 SampleRate/TickRate 个采样，帧号按 FrameDurationTicks 前进：第 9 个 tick 时帧号仍是初始帧，第 10 个 tick 才进入下一帧。
4. Observe 给出当帧比较：音频增量是当前采样计数减锚点采样，视频增量是帧号差乘锚点每帧采样数，漂移等于视频增量减音频增量，正数表示视频呈现位置领先音频。
5. 死区按绝对漂移判定，|漂移| 不超过 DeadbandSamples 时 Correct 返回零步长、零余量、方向 0，状态为 locked；漂移恰好等于死区边界时也按带内处理，不产生修正。
6. 超出死区且未超过 ResyncThreshold 时，每帧修正量取 |漂移| 与 MaxStepSamples 中的较小值，方向由漂移符号决定，余量为 |漂移| 减本帧修正量；Drift 返回扣掉累计修正后的有效漂移。
7. 有效漂移的符号与上一帧修正方向相反时，先丢弃旧方向的余量，再按新方向计算本帧修正并把 SignFlipped 置真；符号每帧翻转不得造成来回累积。
8. 绝对漂移超过 ResyncThreshold 时 Correct 直接重锚：以当前采样计数、帧号和 tick 写新锚点，累计修正与余量清零，Resynced 置真；Resync 可显式重锚，记录原因、重锚前漂移和当时位置。
9. 校正只改视频呈现选择：Correct 前后音频采样计数、帧号与锚点采样完全不变，任何实现都不得用改动音频计数的方式追平。
10. 采样率变更必须保持整除关系且每 tick 至少一个采样，否则返回 ErrInvalidRate；变更只影响此后的音频推进，不回溯改写锚点参数。
11. HoldFrames 让视频帧号在给定 tick 数内停住，负数返回 ErrInvalidHold；停帧期间只推进音频与 tick，恢复后漂移随停帧时长累积，但每帧修正仍受 MaxStepSamples 限制，不允许一次补齐。
12. 快照保存锚点、采样计数、累计修正、方向、重锚次数与当前采样率，恢复后 Tick、Drift、Explain 与保存时逐字段一致，损坏载荷返回 ErrBadSnapshot 且现有状态不变；同一 tick 的并发推进必须串行，重放同一输入序列得到完全一致的漂移与修正。

硬约束：时间基只由 tick、采样计数与帧号推导，同一输入序列重放结果一致；每帧修正量受 MaxStepSamples 封顶，死区内恒为零；重锚必须同时重置锚点并清空当帧修正余量；快照与恢复必须逐字段一致并拒绝损坏载荷；同一 tick 的并发推进必须串行。交付时请给出三组可对照的数据：死区内当帧修正为零、跨死区首帧的实际步长、重锚前后的锚点与余量变化，三列全程对得上。

## 运行方式

```bash
go test ./...
```
