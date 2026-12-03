# batch57-go-game-render-13 / instance_visible_compactor

模块路径：`gsb/batch57-go-game-render-13`
包名：`task`
实现文件：`instance_visible_compactor.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-render-13` 导入实现）

## 题面

实例化渲染的可见表在同一帧内被压缩两次后，绘制顺序与上一帧对不上：一批已经隐藏的实例仍出现在绘制参数里，另一批实例的稳定编号对应的槽位悄悄换了位置，回收过的槽位再也没有被重新分配。实例编号与槽位之间的映射在多轮注册、释放之后仍然保持稳定，是这条链路的底线。未设置移动预算时，一帧里搬动过多实例造成帧耗时尖峰；设置预算后，又出现同一帧两次压缩结果不同、部分可见项被漏画的情况。请在模块 `gsb/batch57-go-game-render-13` 的文件 `instance_visible_compactor.go` 中实现包名 `task`、核心类型 `InstanceVisibleCompactor` 的实例可见表压缩器。

关键方法签名：
NewInstanceVisibleCompactor(cfg CompactorConfig) *InstanceVisibleCompactor
Config() CompactorConfig
Register(id string, params DrawParams) (Slot, error)
SetVisible(id string, visible bool) (Slot, error)
BeginFrame(frame uint64) error
Compact() (CompactResult, error)
DrawArgs() []DrawArg
Release(id string) error
SetBudget(maxMoves int) error
Lookup(id string) (Slot, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 实例标识非空且全局唯一；注册分配稳定编号与最小空闲槽位，槽位代从 1 起算，重复注册同一标识直接返回原槽，槽位代不变，也不占用新槽位。
2. Release 清空槽位并递增该槽的槽位代，标识随即不可查；新实例注册可复用该槽位并获得递增后的代；释放未知标识返回 ErrInstanceNotFound。
3. SetVisible 只改可见位并记录当前帧号，不移动槽位；未知标识返回 ErrInstanceNotFound。
4. BeginFrame 的帧号必须严格递增，违反返回 ErrFrameOrder；未开帧就压缩返回 ErrNoFrame；开帧把本帧已移动次数清零。
5. Compact 把可见实例压到槽位数组前段，前段可见项按稳定标识升序，隐藏项留在后段；每次移动只发生在目标槽位与当前槽位之间。
6. 预算按移动次数计；预算不足时已完成的移动生效，剩余可见项保持原槽并计入 Remaining，Complete 为 false，未移动项在结果里标记为未压缩。
7. 预算足够时 Complete 为 true、Remaining 为 0；同一帧再次压缩移动 0 次，绘制参数与第一次一致。
8. DrawArgs 只输出可见实例，按槽位下标升序给出槽位号、稳定标识、槽位代与绘制参数；隐藏实例一律不出现。
9. 同一帧内先隐藏再显示同一实例时，槽位与槽位代保持不变；零可见实例时压缩不改动任何槽位，绘制参数为空。
10. SetBudget 接受非负整数，负数返回 ErrInvalidBudget；下调只影响之后的移动，不回收已经发生的移动。
11. 快照保存槽位占用、稳定标识、槽位代、可见位、最后可见帧与当前帧；恢复后标识到槽位的映射、槽位代与绘制参数完全一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。
12. 并发注册、释放与可见位变更必须串行；同一标识的并发注册只能占一个槽位，所有调用看到同一个槽位代。

硬约束：可见表前段按稳定标识升序、槽位代只在释放时递增、每帧移动次数受预算限制、同一帧重复压缩幂等；所有推进只由整数帧号驱动，不依赖系统时钟。交付时请并排给出「释放后重注册」前后的槽位表和「预算不足」时的移动计数，两列必须逐项对上，不得修改测试或按固定输入写死。

## 运行方式

```bash
go test ./...
```
