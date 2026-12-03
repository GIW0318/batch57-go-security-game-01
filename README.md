# batch57-go-game-av-02 / playback_anchor_switcher

模块路径：`gsb/batch57-go-game-av-02`
包名：`task`
实现文件：`playback_anchor_switcher.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-av-02` 导入实现）

## 题面

跳转之后，旧一代的回执仍被应用到新锚点，画面先停在旧位置再突然跳到目标；预卷还没走完就对外呈现，时间戳倒退的一帧也被当成有效帧接受；同一 tick 到达两个断点，两个锚点同时有效；快照恢复后代号像重新开始，旧代回执又被放行。请把播放断点的重锚、预卷与代际失效重新串起来。

在模块 `gsb/batch57-go-game-av-02` 的文件 `playback_anchor_switcher.go` 中实现包名 `task`、核心类型 `PlaybackAnchorSwitcher`，负责跳转与断点生成新锚代、固定帧数预卷、单调时间戳检查与对外呈现。公开方法签名如下：

NewPlaybackAnchorSwitcher(cfg AnchorConfig) *PlaybackAnchorSwitcher
Config() AnchorConfig
BeginTick(tick int64) error
Tick() int64
SeekTo(position int64) (Anchor, error)
Discontinuity(position int64) (Anchor, error)
Feed(gen uint64, timestamp int64) (Anchor, error)
Commit(gen uint64) (Anchor, error)
Current() (Anchor, bool)
Presented() (int64, bool)
Generation() uint64
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 跳转与断点都生成新的锚代，代号从 1 起只增不减；位置为负返回 ErrInvalidPosition，生成失败不占用新代号。
2. 每次跳转或断点都让旧代立即失效，旧代回执一律返回 ErrStaleGeneration；跳转到当前位置同样生成新代，旧代回执同样失效，呈现位置不得因旧代回执而移动。
3. 新锚先进入预卷，预卷帧数由配置固定；预卷期间状态为 preroll，不对外呈现任何新位置，也不改写上一次锁定的位置。
4. 预卷帧按序喂入，时间戳必须严格递增；重复或倒退的时间戳返回 ErrNonMonotonic，预卷剩余帧数不变，相等的时间戳同样视为倒退。
5. 预卷耗尽后状态变为 primed，此时再喂帧返回 ErrPreRollComplete；预卷未完成时提交返回 ErrPreRollIncomplete，primed 之后仍需显式提交才锁定。
6. 预卷中再次跳转或断点会以新代重新开始预卷，预卷帧计数从头计算，而不是继续旧预卷。
7. 提交只在预卷耗尽后生效，锚进入 locked 并对外呈现目标位置；重复提交同一代幂等返回同一锚，不改变呈现位置。
8. 同一 tick 到达多个断点时按到达序处理，只有最后一条成为当前锚，更早的代号一并失效。
9. 呈现位置只在锁定后代际更新；预卷期间即使已经喂入若干帧，对外呈现仍停留在上一次锁定的位置；从未锁定过锚时呈现查询返回不存在。
10. 逻辑 tick 只能严格递增，重复或倒退返回 ErrTickOrder；锚记录生成时所在的 tick，不读取真实时钟，恢复快照后 tick 按保存值继续且不得回退。
11. 快照保存配置、当前锚、逻辑 tick 与呈现位置，恢复必须原子生效；恢复后旧代回执仍然无效，损坏载荷返回 ErrBadSnapshot 且现有锚不变。
12. 未生成任何锚时喂帧与提交都返回 ErrNoAnchor；查询当前锚返回不存在。

硬约束：同一时刻只允许一个有效锚，锚代只增不减；预卷帧数固定，预卷期间不呈现；同一 tick 的多个断点按到达序裁决；快照恢复后代号与预卷剩余帧必须一致，已呈现位置不得被预卷中的新锚覆盖。

交回实现时，请把一次断点前后的锚代号、预卷剩余帧与呈现位置并列给出，旧代回执必须能被逐条判定为失效；`go test ./...` 应全部通过，不得修改用例、跳过检查或按固定输入写死。

## 运行方式

```bash
go test ./...
```
