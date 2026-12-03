# batch57-go-game-dev-01 / tick_input_lockstep

模块路径：`gsb/batch57-go-game-dev-01`
包名：`task`
实现文件：`tick_input_lockstep.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-dev-01` 导入实现）

## 题面

同一逻辑帧的输入结果在两端不一致：一局对战回放到第 137 帧时，左端记录的玩家输入是两次移动，右端只记录了一次；另一次故障里，玩家在封槽之后补发的输入改写了已经发布的状态摘要，重放再也对不上。还有两个更隐蔽的现象：从检查点恢复以后，已经应用过的帧被再次应用，累计输入计数翻倍；检查点里没有输入的空帧，在恢复后找不到输入槽，封槽直接失败。请在模块 `gsb/batch57-go-game-dev-01` 的文件 `tick_input_lockstep.go` 里实现包名 `task`、核心类型 `TickInputLockstep` 的逻辑帧输入槽锁步引擎。

关键方法签名：
NewTickInputLockstep(cfg LockstepConfig) *TickInputLockstep
Config() LockstepConfig
OpenTick(frame uint64) (TickSlot, error)
SubmitInput(input PlayerInput) (InputReceipt, error)
SealTick(frame uint64) (TickSlot, error)
ApplySealed(frame uint64) (TickResult, error)
Checkpoint() (Checkpoint, error)
Restore(cp Checkpoint) error
DivergenceReport() []Divergence
PendingLate(frame uint64) []PlayerInput
SlotOf(frame uint64) (TickSlot, bool)
Digest() string
AppliedFrames() []uint64

需要落地的行为：
1. 帧号从 1 开始连续开槽：OpenTick 只能打开上一帧加一的帧，跳号返回 ErrFrameOrder，重复打开返回 ErrTickExists；开槽成功状态为 receiving，帧总数达到 MaxTicks 返回 ErrTickLimit。
2. 输入必须带非空玩家标识与非空摘要，任一为空返回 ErrInvalidInput；帧未开槽返回 ErrTickNotFound；同一帧内不同玩家数达到 MaxPlayers 时，新玩家返回 ErrPlayerLimit。
3. 同一玩家在同一帧只认第一条输入：第二条不报错，返回 Accepted 为 false、Code 为 duplicate，首条摘要保持不变，该帧已接受数不增加。
4. 封槽把 receiving 变为 sealed；对已封槽的帧重复封槽直接返回当前槽，不报错；空输入帧允许封槽。
5. 封槽之后到达的输入进入迟到缓冲，返回 Late 为 true、Code 为 late_buffered，不计入已接受输入数；迟到缓冲总数达到 MaxLateInputs 后，后续输入返回 Code 为 late_dropped，仍不报错。
6. ApplySealed 只接受 sealed 帧，且帧号必须等于已应用帧数加一；顺序不符返回 ErrFrameOrder，未封槽返回 ErrTickState，重复应用返回 ErrTickApplied。
7. 应用时把该帧已接受输入按玩家标识升序、同玩家按提交序号升序折叠进状态摘要；相同输入集合不论提交先后摘要必须相同；空帧不引入输入项，但仍推进已应用帧数。
8. 迟到缓冲按帧号归属；PendingLate 按提交序号升序、同序号按玩家标识升序返回；迟到输入不参与状态摘要。
9. Checkpoint 把迟到的摘要与已接受摘要逐条比对：玩家在该帧没有已接受输入、或摘要不同，就记一条 Divergence 并冻结引擎；冻结后 ApplySealed 一律返回 ErrDiverged，重复 Checkpoint 不重复记录同一条分歧。
10. 检查点包含已应用帧、已打开帧、每个槽的状态与已接受输入、迟到缓冲、分歧列表与冻结标记；Restore 校验版本、已应用帧与计数一致、每个帧槽齐全，任一不符返回 ErrBadCheckpoint 且现有状态不变。
11. 恢复后已应用帧不得再次应用，返回 ErrTickApplied；未应用的槽按原状态恢复，没有输入的空槽同样保留，可继续封槽与应用，续跑后的摘要与未中断时一致。
12. 所有推进只看帧号与提交序号，不读系统时钟与随机源；同一输入序列重复运行得到相同摘要。

硬约束：同帧同玩家的并发提交只有一个成立（并发/原子）；封槽后的输入只进迟到缓冲并按序号定序（幂等/顺序）；检查点恢复后不得二次应用已应用帧且摘要保持一致（快照/恢复）。交付时给出两段重放：一段含封槽后的迟到输入，一段从检查点续跑；两段的帧号、已应用计数与状态摘要必须逐帧对齐。

## 运行方式

```bash
go test ./...
```

## 两段重放

```bash
go run ./cmd/tick-replay
```

该命令运行同一条六帧确定性输入序列的两种交付路径：

- `Replay 1`：每帧开槽、按乱序提交接受输入、封槽后写入迟到输入，再逐帧应用；迟到输入不进入状态摘要。
- `Replay 2`：完成前 3 帧后创建检查点，保留第 4 帧空槽；在新引擎中 `Restore`，验证第 1 帧返回 `ErrTickApplied`，随后封槽、应用空帧并续跑第 5、6 帧。

程序会逐帧比较帧号、已应用计数和状态摘要，任一不一致即以非零状态退出。最近一次完整输出保存在 `artifacts/tick_replay_report.txt`，末行应为 `REPLAY_ALIGNMENT_OK`。
