# batch57-go-safety-sys-07 / privilege_drop_ladder

模块路径：`gsb/batch57-go-safety-sys-07`
包名：`task`
实现文件：`privilege_drop_ladder.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-sys-07` 导入实现）

## 题面

服务进程启动完成后，附加组仍然留在进程里，用户标识却已经换掉；一次被中止的降权又在下一轮从中间状态直接跳到非特权，审计记录里看不出哪一步已经不可逆，重启后这类状态又被当成新的起点。请在模块 `gsb/batch57-go-safety-sys-07` 的文件 `privilege_drop_ladder.go` 里实现包名 `task`、核心类型 `PrivilegeDropLadder` 的分步降权梯。

关键方法签名：
NewPrivilegeDropLadder() *PrivilegeDropLadder
RegisterStep(stepID string) (DropStep, error)
Steps() []DropStep
StepStateOf(stepID string) (DropStep, bool)
RequestDrop() (DropState, error)
ExecuteStep(stepID string) (DropStep, error)
ConfirmStep(stepID string) (DropStep, error)
FailStep(stepID string, reason string) (DropState, error)
Abort(reason string) (DropState, error)
Resume() (DropState, error)
Level() string
IrreversibleSteps() []string
Status() DropState
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 步骤只能按 supplementary_groups、primary_group、user_id、capabilities、no_new_privs 的固定顺序登记；未知标识返回 ErrInvalidStep，重复返回 ErrStepExists，跳过前一步返回 ErrStepOrder。每个步骤初始待执行，登记完成后步骤集合只读，不能在中间插入新步骤。
2. 降权请求只在未开始时接受一次；一个步骤都没有登记时返回 ErrDropState；开始后状态为进行中。
3. 只有当前第一个未不可逆的步骤可以执行；执行其它步骤返回 ErrStepOrder，未知步骤返回 ErrStepNotFound，未开始降权时执行返回 ErrDropState，状态为失败的步骤必须先恢复才能执行。
4. 执行成功的步骤进入已执行；重复执行同一步返回首次执行序号，不再改写任何记录，也不会自动确认。
5. 确认只能作用于已执行步骤，待执行或失败步骤返回 ErrStepState；确认后写入不可逆序号，重复确认返回首次结果。
6. 权限状态只由不可逆集合推导：没有不可逆步骤为特权，全部不可逆为非特权，两者之间为部分降权；执行但未确认的步骤不计入，同一时刻只存在一个部分降权的状态。
7. 其中一步失败时整条序列中止，失败步骤记为失败并写入原因，权限状态停在最近一次确认的步骤；已经不可逆的步骤不回退。
8. 显式中止同样把状态置为中止并累加中止次数，权限状态与不可逆集合保持不变；中止之后确认或执行都被拒绝。
9. 中止后重新开始必须从第一个未不可逆步骤继续，不能跳到非特权，也不能跳过失败步骤。
10. 步骤执行成功但确认回执丢失时，重新执行只返回首次结果，不产生第二个执行序号，也不会自动确认。
11. 降权进行中再次请求降权返回 ErrDropState，不重置任何步骤或序号。
12. 快照保存状态、中止信息、序号与全部步骤；恢复后权限状态与不可逆集合一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：顺序与幂等，前一步未不可逆不得推进后一步，同一步重复执行与重复确认只返回首次结果；并发执行同一步只允许产生一个执行序号；快照与恢复必须保留不可逆集合，权限状态只能取特权、部分降权、非特权三种字符串之一。错误码除上面列出的以外不再增加。交付时给出五个步骤的执行序号与不可逆序号对照，并说明中止后权限状态停在哪一层，每一步都要能追溯到序号。

## 运行方式

```bash
go test ./...
```
