# batch57-go-safety-sys-02 / credential_open_pin

模块路径：`gsb/batch57-go-safety-sys-02`
包名：`task`
实现文件：`credential_open_pin.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-sys-02` 导入实现）

## 题面

一个敏感凭据文件在打开与复查之间被替换：句柄仍按旧的索引节点返回内容，属主已经改变却没有任何告警；同一索引节点的另一条路径绕过了隔离，隔离期还没到却被提前解除；一次并发打开让两条路径同时拿到句柄。请把打开后的身份复查与隔离记账补齐。

在模块 `gsb/batch57-go-safety-sys-02` 的文件 `credential_open_pin.go` 中实现包名 `task`、核心类型 `CredentialOpenPin`，负责敏感文件的登记、打开后身份复查、句柄关闭与路径隔离。公开方法签名如下：

NewCredentialOpenPin(cfg PinConfig) *CredentialOpenPin
Config() PinConfig
SetTick(tick int64) error
Tick() int64
Register(path string, meta FileMeta) error
Open(path string, opened, current FileMeta) (OpenResult, error)
Recheck(handleID string, pathMeta FileMeta) (OpenResult, error)
Close(handleID string) error
HandleOf(handleID string) (OpenHandle, bool)
PathStateOf(path string) (PathState, bool)
Differences(path string) []string
Release(path string) (PathState, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 路径登记要求非空且唯一，元数据的设备号与索引节点不得为零、属主不得为空；重复登记返回 ErrPathExists，数量到上限返回 ErrPathLimit。
2. 打开与复查必须在同一次调用内完成：先用打开对象的元数据与登记身份逐项比对，再用路径复查元数据与打开对象比对，任一不一致都不返回可用句柄。
3. 身份比对覆盖设备号、索引节点、属主、模式与大小五项；模式位单独变化同样构成差异，差异项按固定次序返回。
4. 打开对象与登记身份不一致返回 ErrBaselineMismatch；打开后路径元数据发生变化返回 ErrIdentityMismatch，两种失败都立即隔离该路径且不返回内容。
5. 隔离按对象身份记账：同一索引节点通过不同路径访问时按同一对象处理，不重复隔离。
6. 隔离期内同一路径的打开一律返回 ErrPathQuarantined；隔离截止点按逻辑 tick 加固定隔离期计算，tick 只能单调增加。
7. 已打开的句柄可以再次复查；复查发现差异时句柄立即关闭并隔离，返回差异项与隔离截止点；已关闭句柄的复查返回 ErrHandleClosed。
8. 关闭句柄是显式动作，重复关闭返回 ErrHandleClosed；未知句柄的复查与关闭返回 ErrHandleNotFound。
9. 解除隔离只能在截止点到达之后进行，未到期返回 ErrQuarantineActive 且保留隔离；到期但未显式解除时，该路径的打开按正常处理。
10. 两条身份不同的路径互不影响：一条被隔离时，另一条的句柄与打开不受牵连。
11. 打开与复查的判定必须原子：并发打开同一路径时只允许一个调用完成隔离，其余调用看到隔离并拒绝。
12. 快照保存路径身份、句柄状态、隔离截止点、差异记录与逻辑 tick；恢复原子生效，损坏载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：打开与复查在同一临界区内完成，不允许检查与使用分离；隔离按对象身份记账且期限只由逻辑 tick 决定；未知或已关闭句柄一律拒绝；恢复后未到期的隔离不得解除，未完成的句柄状态不得被补成已打开。

交回实现时，请把一次替换前后的五项身份差异与隔离截止点并列给出，差异项必须与句柄状态对应；`go test ./...` 应全部通过，不得修改用例、跳过检查或按固定输入写死。

## 运行方式

```bash
go test ./...
```
