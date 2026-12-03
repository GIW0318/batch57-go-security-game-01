# batch57-go-game-dev-02 / rollback_frame_arbiter

模块路径：`gsb/batch57-go-game-dev-02`
包名：`task`
实现文件：`rollback_frame_arbiter.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-dev-02` 导入实现）

## 题面

本地帧已经推进到第五帧，权威帧这时才回到第三帧；回滚之后第四帧的旧预测结果仍在被读取，紧随其后的输入被重放了两遍，本地播放端看到的位置在第三帧与第五帧之间来回跳。另一个现象是深度预算早已用完，预测却还在继续，待重放清单越积越长。

在模块 `gsb/batch57-go-game-dev-02` 的文件 `rollback_frame_arbiter.go` 中实现包名 `task`、核心类型 `RollbackFrameArbiter`，由它维护预测帧、权威帧确认、回滚点与重放序列。公开方法签名如下：

NewRollbackFrameArbiter(cfg ArbiterConfig) *RollbackFrameArbiter
Config() ArbiterConfig
Predict(frame int, input string) (FrameRecord, error)
Confirm(frame int, checksum string) (ConfirmResult, error)
RollbackTo(target int) (RollbackResult, error)
Resimulate(frame int, input string) (FrameRecord, error)
DepthBudget() (int, int)
ReplayCount() int
PendingFrames() []int
FrameOf(frame int) (FrameRecord, bool)
Stall() (StallInfo, bool)
LastConfirmed() int
LastPredicted() int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 预测帧号从 1 起连续递增，新记录状态为 predicted，校验值由帧号与输入确定性推导；空白输入返回 ErrInvalidInput，重复帧返回 ErrFrameExists，跳号或非正帧号返回 ErrFrameOrder。
2. 预测领先已确认帧的数量不得超过预测上限，超过返回 ErrPredictLimit 且不写入记录；深度预算或预测上限取值非法时返回 ErrBadConfig。
3. 权威帧只能确认已预测且帧号大于已确认帧的记录；未知帧返回 ErrFrameNotFound，重复或倒退的确认返回 ErrStaleConfirm，确认值不得为空。
4. 确认值与预测一致时该帧进入 confirmed；不一致时以权威值覆盖并标记 Diverged，后续重放一律以覆盖后的值为基准，确认结果给出深度与待重放清单。
5. 确认某帧后，帧号在其后的预测帧全部转入 rollback_required，并按帧号升序进入待重放序列；待重放深度按帧计，不跨帧累计。
6. 待重放深度超过深度预算时整次确认进入 stalled，不排队任何待重放帧，也不推进新预测；后续权威帧把深度压回预算内时解除 stalled 并继续重放。
7. 重放只能按待重放序列的队首帧号推进，输入必须与原提交一致，否则返回 ErrInputMismatch 且序列不变；重放完成的帧状态为 replayed，重放计数按帧累加。
8. 存在待重放帧时拒绝新的预测并返回 ErrPendingReplay；重放未完成时再次收到权威帧，新的待重放序列以新确认为基准重建，旧序列中尚未重放的部分全部作废。
9. 回滚目标只能取不晚于已确认帧的帧号，超过返回 ErrRollbackBeyondConfirm；目标之后的所有帧重新进入待重放，返回裁剪数量与清单。
10. 回滚目标正好等于已确认帧且其后没有新预测时，裁剪数为零，也不产生任何待重放条目。
11. 权威帧校验值与某个更早的预测相同但帧号更靠后时，中间帧不得直接当作已确认跳过，深度仍按实际帧号差值计算。
12. 同一帧序列上的并发确认必须串行，只有一个调用得到接受结果，其余返回 ErrStaleConfirm；查询与推进互不干扰。

硬约束：所有推进以帧号为准，不依赖真实时钟或随机源；同一时刻只允许一个回滚或重放序列存在；待重放深度受上限约束；快照保存配置、帧记录、待重放序列、重放计数与 stalled 状态，恢复必须原子生效，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

交回实现时，请把一次超预算确认前后的待重放清单与深度计数并列给出，两者必须逐项对应；`go test ./...` 应全部通过，不得修改用例、跳过检查或按固定输入写死。

## 运行方式

```bash
go test ./...
```
