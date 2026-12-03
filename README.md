# batch57-go-game-av-09 / presentation_frame_governor

模块路径：`gsb/batch57-go-game-av-09`
包名：`task`
实现文件：`presentation_frame_governor.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-av-09` 导入实现）

## 题面

回放通道上，呈现 tick 已经到了，旧帧还停在屏幕上；通道切换后旧帧仍按旧 tick 等待，新的关键帧插进来时谁也说不清该先出哪一帧；同一 tick 有两个到期帧时，解码序小的那个先被推了出去；连续跳帧计数没有上限，几十帧一口气被清空；关键帧晚到后被当成普通帧丢掉，之后再也没补上；呈现序在一次跳帧后出现了倒挂。模块 `gsb/batch57-go-game-av-09` 的文件 `presentation_frame_governor.go`（包名 `task`，核心类型 `PresentationFrameGovernor`）负责呈现帧序的到期判定与连续跳帧上限，只用标准库，不读系统时钟，一切以显式 tick 为准。

公开接口：
NewPresentationFrameGovernor(cfg FrameConfig) *PresentationFrameGovernor
Config() FrameConfig
Submit(frameID string, presentTick, decodeOrder int64, key bool) (Frame, error)
SetDropLimit(limit int) error
Tick(now int64) (TickResult, error)
Present() (Frame, bool)
Pending() []Frame
Explain(frameID string) (Decision, bool)
Stats() Stats
FrameStateOf(frameID string) (Frame, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. Submit 校验：帧标识非空且唯一，presentTick 与 decodeOrder 都不得为负，decodeOrder 全局唯一，帧数不超过 MaxFrames；帧一经提交不得修改，重复标识与重复解码序都按拒绝处理，分别返回 ErrInvalidFrame、ErrFrameExists、ErrDecodeOrderDup、ErrFrameLimit。
2. Tick 只能推进不能回退：小于当前 tick 返回 ErrTickRegress；等于当前 tick 视为重复推进，不结算也不产生新的呈现帧。
3. 到期只看 presentTick 不大于当前 tick，未到期的帧保持待呈现，绝不提前呈现；每个 tick 最多呈现一帧，出现多帧到期时，除第 5 条上限触发外只呈现解码序最大的那一帧，裁决结果唯一。
4. 未触发第 5 条上限时，同一 tick 内其余非关键到期帧记为已跳过，连续跳帧数按跳过的帧数累加；本 tick 有呈现且没有跳过时连续计数清零；被跳过的帧是终态，不再回到待呈现，也不会被再次呈现。
5. 按第 4 条结算会使连续跳帧数达到上限时，本 tick 不记跳过、不把其余到期帧标为终态，改为从到期帧中呈现最早未呈现的一帧（先比 presentTick 再比 decodeOrder），连续计数清零，其余到期帧保持待呈现，不得一次性清空；恢复呈现后连续计数从零重新累计。
6. SetDropLimit 只接受 1 到 32，越界返回 ErrDropLimit；配置里的默认值不合法时按 4 处理；新上限只影响之后的 tick，已结算结果不变。
7. 关键帧不会被永久跳过：到期却没被选中的关键帧转入迟到待呈现，在下一个 tick 优先补呈现且只补一次；已经迟到的关键帧同样只补一次。
8. Present 返回当前 tick 已呈现的帧，没有呈现帧时返回 false；重复调用返回同一帧；新的 tick 没有到期帧时清空当前呈现；已经呈现的帧不会因为后续 tick 再次出现。
9. Pending 返回仍待呈现的帧，按 presentTick 升序、同值按 decodeOrder 升序；Explain 只读给出状态、到期 tick、是否迟到与呈现 tick；Stats 给出当前 tick、呈现数、跳过数、连续跳帧数、上限与待呈现数。
10. 所有入口并发安全，同一 tick 的并发推进只能有一个呈现结果；快照覆盖当前 tick、连续跳帧数、上限与各帧状态，恢复后不得重放已经结束的 tick，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：呈现序严格单调，连续跳帧有上限，每个 tick 至多一帧。交付时请给出连续推进中的呈现、跳过、迟到三张逐帧清单，以及达到上限前后的连续计数对照，三张清单必须能互相对上，并说明关键帧补呈现落在哪一个 tick；运行 `go test ./...` 时全部用例通过即可收尾，测试与预期结果都不许改。

## 运行方式

```bash
go test ./...
```
