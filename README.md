# batch57-go-game-render-10 / render_target_alias_planner

模块路径：`gsb/batch57-go-game-render-10`
包名：`task`
实现文件：`render_target_alias_planner.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-render-10` 导入实现）

## 题面

某帧的瞬态渲染目标在通道之间共用后，画面出现残留：两个使用区间重叠的目标被塞进同一个物理槽位，后写入的内容盖住了先写入的内容；尺寸或格式不同的目标也被判为可共用；被标记保留的目标在下一帧被别的目标复用；通道图变化后，旧计划仍被拿去绑定，槽位编号和当帧通道对不上。请在模块 gsb/batch57-go-game-render-10 的文件 render_target_alias_planner.go 里实现包名 task、核心类型 RenderTargetAliasPlanner 的瞬态目标别名规划器，所有状态都在内存中推进，帧号显式传入。

公开接口：
NewRenderTargetAliasPlanner(cfg AliasConfig) *RenderTargetAliasPlanner
Config() AliasConfig
DeclareTarget(name string, width, height int, format string, fromPass, toPass int, reserved bool) (TargetDecl, error)
RemoveTarget(name string) error
UpdatePassGraph(activePasses []int) (int, error)
SetBudget(maxSlots int) error
Plan() (AliasPlan, error)
Assign(target string, planVersion int) (Binding, error)
ReleaseFrame(frame int) error
ExplainAlias(target string) (AliasExplanation, bool)
ValidatePlan(plan AliasPlan) error
TargetOf(name string) (TargetDecl, bool)
BindingOf(target string) (Binding, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. 目标名与格式必须非空白，宽高必须为正，首末通道从 1 开始且末通道不得小于首通道；非法声明返回 ErrInvalidTarget，重名返回 ErrTargetExists，数量超过 MaxTargets 返回 ErrTargetLimit。
2. 每次声明、移除、通道图变化或预算调整都会让计划版本递增，并让已经生成的计划失效；计划版本与当前版本不一致时 Assign 返回 ErrStalePlan，且不写入绑定。
3. Plan 按首通道升序、再按目标名升序排列后逐个定址，槽位从 1 开始编号；同一组声明无论登记次序如何，都必须得到相同的槽位分配。
4. 只有使用区间完全不重叠、宽高相等、格式相同、且双方都不是保留目标的两个目标，才允许共用同一个物理槽位；区间端点相接按重叠处理，不得共用。
5. 保留目标独占一个槽位，既不复用别的槽位，也不允许后来的目标复用它的槽位；零长度区间只覆盖一个通道点，只允许自用。
6. 所需槽位数超过当前预算时 Plan 返回 ErrBudgetExceeded 且不产出计划；SetBudget 传入非正数返回 ErrInvalidBudget，调低预算后下一次 Plan 必须重新核算。
7. UpdatePassGraph 接收非空的通道编号集合，编号必须为正且不重复，否则返回 ErrInvalidPassGraph；它返回新的计划版本。被禁用通道上使用过的目标仍保留在声明里并参与区间计算。
8. Assign 只在计划存在且版本一致时生效；同一目标在同一帧内重复绑定返回同一个绑定记录；不同目标绑定到同一槽位时按计划给出的槽位返回，不得临时改址。
9. ReleaseFrame 只接受当前帧号，帧号不匹配返回 ErrFrameOrder；当前帧号从 1 开始，结算后当前帧号加一，本帧绑定全部清空，计划与版本保留供下一帧继续使用。
10. ExplainAlias 返回目标所在槽位、同槽目标清单与原因码：独占槽位为 reserved，与其它目标共用为 reuse，新建槽位为 new_slot；未知目标返回 false。
11. ValidatePlan 校验版本、目标覆盖、槽位复用条件与保留位约束，任何一条不满足都返回 ErrInvalidPlan；合法的计划必须原样通过。
12. 快照覆盖声明、通道图、预算、计划版本、当前帧与绑定，恢复后计划与绑定一致；损坏载荷返回 ErrBadSnapshot 且不改动现有状态。

硬约束：同一槽位内的目标区间必须两两不重叠，端点相接也不算不重叠；尺寸与格式必须完全一致才可共用；单帧物理槽位数量受预算约束；保留目标不参与任何共用。交付时给出两组目标的槽位分配表，标明每一对共用目标的区间关系与共用理由。

## 运行方式

```bash
go test ./...
```
