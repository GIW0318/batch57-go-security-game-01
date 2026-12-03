# batch57-go-safety-sys-08

## 题面

进程在切换根目录时出现了两个问题：根外目录句柄在切换后仍能访问旧根，工作目录没有随根一起切换，相对路径直接逃逸；另外切换被阻止后，已经关闭的外部句柄又被重新打开。需要把沙箱隔离建立时的句柄审计与切换后的归属确认合成一次提交。

范围：模块 gsb/batch57-go-safety-sys-08，文件 root_switch_guard.go，包名 task，核心类型 RootSwitchGuard。路径只做字符串层面的归一与归属判定，不访问真实文件系统。

公开接口：
NewRootSwitchGuard(cfg GuardConfig) *RootSwitchGuard
Config() GuardConfig
Root() string
WorkDir() string
OpenHandle(handleID, path, kind string) (Handle, error)
CloseHandle(handleID string) (Handle, error)
RequestSwitch(requestID, newRoot, workDir string) (Request, error)
CheckOwnership(requestID string) (OwnershipReport, error)
CloseExternalHandles(requestID string) (int, error)
CommitSwitch(requestID string) (SwitchResult, error)
AbortSwitch(requestID string) (Request, error)
RequestOf(requestID string) (Request, bool)
HandleOf(handleID string) (Handle, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. 进程初始根与工作目录都是 /。OpenHandle 只接受以 / 开头的绝对路径，出现 . 或 .. 段返回 ErrInvalidPath；段数超过 MaxPathDepth 返回 ErrPathDepth；空标识或未知类型返回 ErrInvalidHandle；重复标识返回 ErrHandleExists；数量超过 MaxHandles 返回 ErrHandleLimit。
2. CloseHandle 只关闭处于打开状态的句柄，重复关闭返回 ErrHandleState，未知标识返回 ErrHandleNotFound。
3. RequestSwitch 要求新根非空且为绝对路径，否则返回 ErrInvalidRequest；重复请求标识返回 ErrRequestExists；同一时刻只允许一个未结请求，否则返回 ErrRequestBusy；新根归一化后记录，请求状态为 requested。
4. CheckOwnership 逐个检查打开状态的句柄：路径等于新根或以新根加斜杠开头算根内，其余算根外；任一根外句柄都把请求置为 blocked 并记入阻止项；报告同时给出根内与根外两组标识。
5. CloseExternalHandles 关闭全部根外打开句柄并返回关闭数量，之后请求回到 checked；已关闭的句柄不参与归属判定。
6. CommitSwitch 重新做一次归属检查：仍有根外句柄时返回 ErrExternalHandles，结果带回阻止项，根不变；工作目录为空时校正为新根，非空且不在新根内时返回 ErrWorkDirOutside；两种情况都不改动根与工作目录。
7. 提交成功时一次性完成：旧根记录在结果中，根与工作目录同时更新，请求状态变为 committed，结果带回当前已关闭句柄数；再次提交返回 ErrRequestState。
8. AbortSwitch 把未结请求置为 aborted 且不动根；已提交或已中止的请求再次中止返回 ErrRequestState，未知请求返回 ErrRequestNotFound。
9. 通过已删除目录打开的句柄仍按打开时的路径判定归属；切换失败后已关闭的外部句柄不会被恢复；新根位于当前根之内时按嵌套切换拒绝。
10. 只有目录句柄和文件句柄参与归属判定，两种句柄一视同仁；未知请求标识在检查、提交、中止时都返回 ErrRequestNotFound。
11. RequestOf、HandleOf、Root、WorkDir 只读，不得改动任何状态。

硬约束：
- 并发与原子：同一请求的 CommitSwitch 只能有一个成功者，其余返回 ErrRequestState；提交要么整体生效要么完全不动。
- 快照与恢复：Snapshot 保存根、工作目录、句柄与请求；Restore 必须拒绝非法路径与非法类型，并且不得把被阻止的请求恢复成已完成，损坏输入返回 ErrBadSnapshot 且原状态不变。

验收：交回可运行的 go test ./...，覆盖句柄归属、阻止项、外部句柄关闭、工作目录校正、并发提交与快照恢复；保持测试原样，不得针对固定标识写死判定。

## 运行方式

```
cd batch57-go-safety-sys-08
go test ./...
```

## 模块与包

- 模块路径：`gsb/batch57-go-safety-sys-08`
- 包名：`task`
- 实现文件：`root_switch_guard.go`
- 测试文件：`tests/test_root_switch_guard_test.go`
