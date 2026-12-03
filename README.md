# batch57-go-game-render-12 / exposure_adaptation_driver

模块路径：`gsb/batch57-go-game-render-12`
包名：`task`
实现文件：`exposure_adaptation_driver.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-render-12` 导入实现）

## 题面

同一条过场动画里，曝光在相邻两帧之间从一百二跳到四百八，画面先白后暗；目标亮度稳定之后，曝光还在目标附近来回摆动；相机切换的当帧沿用了上一台相机的曝光值，画面直接过曝；帧号在暂停之后没有继续累加，死区计数一直停在旧值上。请在模块 `gsb/batch57-go-game-render-12` 的文件 `exposure_adaptation_driver.go` 中实现包名 `task`、核心类型 `ExposureAdaptationDriver` 的曝光适配驱动，只使用标准库。

公开接口：
NewExposureAdaptationDriver(cfg ExposureConfig) *ExposureAdaptationDriver
Config() ExposureConfig
NewView(viewID string, initial int64) error
SetTarget(viewID string, target int64) error
AdvanceFrame(viewID string) (FrameResult, error)
Value(viewID string) (int64, bool)
State(viewID string) (ExposureState, bool)
Lock(viewID string) error
Unlock(viewID string) error
Reset(viewID string) (int64, error)
SwitchCamera(viewID string) (int64, error)
SetLimits(viewID string, min, max int64) error
SetRate(viewID string, step int64) error
Explain(viewID string) FrameReason
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 每个视图独立维护当前值、目标值、帧号、连续死区帧数、稳定标记与锁定标记；视图标识去掉首尾空白后不能为空，重复创建返回 ErrViewExists，初始值超出上下限返回 ErrInvalidTarget；新建视图时当前值与目标值都取初始值，稳定标记直接为真。
2. AdvanceFrame 推进一帧；当前值与目标值之差超过死区时，每帧最多变化 Step，方向朝目标。
3. 变化被上下限截短，或已经停在限位而目标仍在限外时，本帧标记为被钳制；当前值不越界，目标超过上限时当前值停在上限。
4. 差值绝对值不超过死区时不改变当前值，连续死区帧数加一；连续死区帧数达到 StableFrames 才置为稳定，稳定后差值再超出死区则重新进入收敛；稳定标记一旦清除，必须重新累计死区帧数才能再次稳定。
5. 目标恰好落在钳制边界时，钳制后的一帧仍算作向目标靠近的一帧，不计入死区。
6. 连续零变化帧计入死区帧数，但不改变曝光值。
7. SetTarget 在锁定状态下返回 ErrLocked 且目标不变；Unlock 之后下一帧恢复推进。
8. SetRate 只接受大于零且不超过 MaxStep 的步长，否则返回 ErrInvalidRate；SetLimits 要求下限小于上限且基准值落在新的上下限内，否则返回 ErrInvalidLimits，当前值随即被夹到新的范围内。
9. Reset 把当前值与目标值都拉回基准值、清零死区帧数并置为稳定；SwitchCamera 只把当前值拉回基准值并保留原目标值，清零死区帧数后从基准值重新收敛；相机切换在收敛过程中发生时，切换当帧输出基准值，下一帧才重新收敛，切换帧不消耗步长。
10. Explain 给出该视图最近一帧的裁决理由：推进、死区、稳定、被钳制或锁定，裁决理由与帧号一一对应，读取理由不会推进任何状态；快照覆盖所有视图的当前值、目标值、帧号、死区帧数与锁定标记，恢复后 Value 与 State 一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：曝光只按帧号推进，不读系统时钟，也不依赖真实显示设备；每帧变化量不超过当前步长；当前值始终落在上下限内；稳定必须由连续死区帧数达到阈值确认，单帧回到目标附近不算稳定。

交付时给出同一视图连续若干帧的当前值、目标值与裁决理由三列，并标出第一帧被钳制、连续死区达到阈值、以及相机切换当帧这三处的位置。

## 运行方式

```bash
go test ./...
```
