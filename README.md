# batch57-go-safety-auth-29 / login_flow_coordinator

模块路径：`gsb/batch57-go-safety-auth-29`
包名：`task`
实现文件：`login_flow_coordinator.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-auth-29` 导入实现）

## 题面

一次需要第二因子的登录流程在切换页签后出现三处不一致：主因子已经通过，刷新页面却回到了流程起点；重启后旧流程的主因子凭据仍被新流程沿用；两个页签同时对同一流程提交第二因子，结果建立了两个会话。请在模块 `gsb/batch57-go-safety-auth-29` 的文件 `login_flow_coordinator.go` 里实现包名 `task`、核心类型 `LoginFlowCoordinator` 的多步认证编排。

关键方法签名：
NewLoginFlowCoordinator(cfg FlowConfig) *LoginFlowCoordinator
Config() FlowConfig
SetNow(now time.Time)
CreateFlow(ctx BrowserContext, subjectID, targetAction string) (LoginFlow, error)
SubmitPrimary(flowID, assertion string) (StepResult, error)
PrepareSecond(flowID, method string) (LoginFlow, error)
SubmitSecond(flowID, assertion string) (StepResult, error)
SwitchMethod(flowID, method string) (LoginFlow, error)
RestartFlow(flowID string) (LoginFlow, error)
CancelFlow(flowID string) (LoginFlow, error)
StateOf(flowID string) (LoginFlow, bool)
ActiveFlow(contextID string) (LoginFlow, bool)
ExpireDue() int
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 流程标识、主体标识与目标操作都不能为空；空浏览器上下文返回 ErrInvalidContext，空主体返回 ErrInvalidSubject，空目标返回 ErrInvalidFlow；流程总数到配置上限返回 ErrFlowLimit。
2. 一个浏览器上下文只能有一个活跃流程；同一上下文的第二个页签再创建时返回 ErrContextBusy，不能出现两个活跃流程。
3. 新流程状态为 created，代际为 1，创建时刻与到期时刻由逻辑时钟给出；流程只从创建推进到主因子通过、第二因子待决、已完成，已作废是旁路终态。
4. 主因子只允许在 created 状态提交：断言为空返回 ErrInvalidAssertion；首次成功把流程推进到 primary_passed 并记录步骤结果。
5. 同一步骤重复提交返回首次结果，Outcome 为 replayed，不重复推进流程、不产生第二条步骤记录；同一流程用不同断言重提主因子返回 ErrStepConflict。
6. 第二因子方法只允许 totp、push、webauthn；在 created 状态准备第二因子返回 ErrFlowState，未知方法返回 ErrMethodNotAllowed，准备成功后状态为 second_pending。
7. 第二因子只能在 second_pending 提交；成功后流程进入 completed 并一次性交出登录结论，步骤记录恰好两条；已完成流程再次提交第二因子返回 ErrFlowUsed，不建立第二个会话。
8. 重启流程会作废旧流程并把 VoidReason 记为 restarted，同时创建同一上下文、同一主体与目标的新流程，代际加一；旧流程的主因子结果不迁移，新流程必须重新走主因子；已到期流程的重启请求按已到期处理，不生成新流程。
9. 切换因子会作废旧流程并把 VoidReason 记为 switched，同时以新方法创建新流程，代际加一；旧流程已通过的步骤不迁移，切换只能在主因子通过之后、完成之前进行。
10. 取消流程把活跃流程置为 voided 并把 VoidReason 记为 cancelled，重复取消返回同一条记录；取消后该上下文可以创建新流程；已作废流程提交第二因子返回 ErrFlowVoided 且不完成流程。
11. 并发提交同一流程的第二因子只能有一个成功：其余返回 ErrFlowUsed，最终步骤记录只有一条第二因子结果。
12. 流程超过到期时刻后，查询与推进都要先把它置为 voided 并把 VoidReason 记为 expired；ExpireDue 只处理活跃流程并返回处理条数；快照保存流程、步骤、代际、时钟与作废原因，恢复后逐项一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：同一流程的步骤推进与完成是原子操作，并发第二因子只能有一个赢家；重复提交按步骤幂等，重启与切换让旧流程整体作废；单上下文活跃流程数为一，流程总数有上限；快照与恢复必须保留步骤结果和作废状态。

交付时按同一条流程列出四个阶段的状态迁移与步骤记录：主因子首次提交、同一步骤重复提交、重启后旧流程与新流程各自的步骤数，以及并发第二因子的成功与拒绝条数，四项必须与代码行为逐项对上。

## 运行方式

```bash
go test ./...
```
