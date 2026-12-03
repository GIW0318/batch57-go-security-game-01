# batch57-go-game-av-03 / mix_voice_preemptor

模块路径：`gsb/batch57-go-game-av-03`
包名：`task`
实现文件：`mix_voice_preemptor.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-av-03` 导入实现）

## 题面

总线上的声部数量在两次帧推进之间忽多忽少：槽位满时，同优先级的新声部挤掉了先到的一个；受保护的旁白被选成被抢占者；被抢占声部还没走完尾音，它的名额就被下一条申请复用，而当帧可听声部统计仍把尾音算进去。请在模块 `gsb/batch57-go-game-av-03` 的文件 `mix_voice_preemptor.go` 里实现包名 `task`、核心类型 `MixVoicePreemptor` 的声部抢占器。

关键方法签名：
NewMixVoicePreemptor(limits MixLimits) (*MixVoicePreemptor, error)
Limits() MixLimits
Request(req VoiceRequest) (VoiceState, error)
Release(voiceID string) (VoiceState, error)
SetProtect(voiceID string, protect bool) error
SetPriority(voiceID string, priority int) error
AdvanceTick() TickReport
Active() []VoiceState
BusReport(bus string) (BusReport, bool)
Explain(voiceID string) (VoiceState, bool)
Stats() MixStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 每条总线有固定数量的可听槽位与固定的收束名额；槽位、收束名额、总线数与尾音帧数必须为正，每帧抢占次数不得为负，否则返回 ErrInvalidLimits；新总线超过 MaxBuses 时返回 ErrBusLimit。
2. 申请入口先找空闲可听槽位；有空位即接纳为驻留声部，返回的槽位号在同一条总线内唯一；标识或总线为空白、优先级为负返回 ErrInvalidVoice。
3. 没有空位时，只有新声部优先级严格高于当前可听且未受保护声部中的最低者才允许抢占；同优先级与更低优先级都返回 ErrNoSlot，现有声部保持不变。
4. 被抢占者按最低优先级选取，同优先级取最早接纳的一个；受保护声部不参与被选，全部可听声部都受保护时新申请也被拒绝。
5. 被抢占者进入收束状态并保留 TailFrames 帧尾音，新声部接管让出的可听槽位；收束名额已满时抢占返回 ErrTailBudget，原声部保持可听。
6. 每帧抢占次数达到 PreemptsPerFrame 后新申请返回 ErrPreemptBudget；帧推进结算本帧、清零当帧抢占计数、把所有尾音减一，归零的声部释放并累计尾音结束次数，报告以刚结算的帧号为帧号并给出结算后的可听数、收束数、本帧抢占数与尾音结束数。
7. 收束中的声部不计入可听声部，也不能作为被抢占者，其名额在尾音走完后才释放；收束名额与可听槽位是两套独立额度。
8. 同一标识在驻留期间重复申请返回 ErrVoiceExists 且不改动已有声部；释放后的同一标识可按新申请再次接纳。释放不存在的标识返回 ErrVoiceNotFound，重复释放返回同一终态且不报错。
9. 保护与优先级调整只作用于驻留声部，未知标识与收束中的声部都返回 ErrVoiceNotFound；调整优先级立即影响下一次被选顺序。
10. 可听查询只列当帧可听声部并按槽位号升序；总线查询返回总槽位、可听数与收束数；单声部查询返回状态与剩余尾音帧数。
11. 并发申请、释放与帧推进必须串行，任意时刻同一槽位不会被两条声部同时占用。
12. 统计汇总接纳、拒绝、抢占与尾音结束次数；快照保留总线、槽位、收束表、帧号与当帧抢占计数，恢复原子，损坏载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：同优先级不抢占且受保护声部不被选为被抢占者；尾音未走完不得释放其名额，收束期间不占可听预算；每帧抢占次数与每条总线的可听槽位、收束名额都受上限约束。被抢占声部在尾音期间再次申请时按新申请处理，不与旧收束记录合并；任意声部被抢占后，已经交付给混音取用的上一帧结果不因抢占回溯改写。

## 运行方式

```bash
go test ./...
```
