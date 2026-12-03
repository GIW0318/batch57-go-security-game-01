# batch57-go-safety-sys-03 / cap_exec_matrix

模块路径：`gsb/batch57-go-safety-sys-03`
包名：`task`
实现文件：`cap_exec_matrix.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-sys-03` 导入实现）

## 题面

进程在执行边界上的四组权限集合出现了不该有的增长：一次带文件能力的执行把环境能力也一并带了进来，执行失败后旧集合只恢复了两组，另外两组停在半途；还有一次先收窄了允许集，同一次执行里又按请求把它放宽回去，调用方却收到了成功。请在模块 `gsb/batch57-go-safety-sys-03` 的文件 `cap_exec_matrix.go` 内实现包名 `task`、核心类型 `CapExecMatrix` 的能力转移矩阵。

关键方法签名：
NewCapExecMatrix(decl CapDeclaration, initial CapSnapshot) (*CapExecMatrix, error)
Declaration() CapDeclaration
Current() CapSnapshot
RegisterFile(fileID string, caps []FileCap) error
FileCaps(fileID string) ([]FileCap, bool)
Execute(req ExecRequest) (ExecOutcome, error)
Narrow(set string, caps []string) error
UpdateDeclaration(decl CapDeclaration) error
Stats() ExecStats
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 四个集合分别记作 inheritable、permitted、effective、ambient，固定按此顺序求值与输出；初始每组都必须落在声明对应组内，ambient 还必须同时是 permitted 与 inheritable 的子集，声明里的 ambient 也必须是声明 permitted 与 inheritable 交集的子集，否则返回 ErrInvalidState。
2. 文件能力按名称登记，每条带 permitted 与 inheritable 两个布尔位；空白文件标识与空白能力名返回 ErrInvalidFile，重复登记返回 ErrFileExists，读取不存在的文件返回 false。
3. 执行入口先执行请求里的收窄：丢弃当前未持有的能力返回 ErrDropUnknown 且整次执行不生效；同一执行内对已经收窄的集合再声明放宽返回 ErrReWiden。
4. 文件能力在 exec 时并入 permitted 与 inheritable，并集超出声明对应组返回 ErrOverrun 并指出越界集合；有效集默认清空，只有请求要求保留有效位时才取新的 permitted。
5. 环境能力的提升要求该能力同时存在于执行前的 permitted 与 inheritable，否则返回 ErrAmbientNotEligible；提升后的 ambient 仍须落在声明内。
6. 同一次执行里，如果文件能力会带来 permitted 增长、请求又要求提升 ambient，按互斥直接返回 ErrAmbientConflict，不按优先级择一，也不提交任何一组。
7. exec 结束后 ambient 与新的 permitted、inheritable 求交，不在交集内的环境能力自动丢弃，不计为越界也不报错。
8. 收窄入口只允许把某一组收窄为当前集合的子集，出现新增能力返回 ErrWiden；集合名只接受四个固定值，其余返回 ErrInvalidSet。
9. 声明更新只影响之后的执行：新声明容不下当前各组时返回 ErrDeclaredViolation 且声明与状态都不变，成功时立即生效但不改写当前集合。
10. 每次执行单次提交，接受时按四个固定组名给出每组增减明细：拒绝时四组整体回到执行前状态，已改写的组也必须回滚；已接受的请求标识重复提交返回首次结果且不重复收窄。
11. 并发执行与收窄必须串行，任意时刻当前状态只能看到某次执行前或执行后的完整四元组。
12. 统计汇总接受、拒绝、回滚与越界次数，并按四个固定组名分别累计；快照保留声明、四组集合、文件表与已提交请求，恢复原子，损坏载荷返回 ErrBadSnapshot 且现有状态不变。

硬约束：四组集合只能单次提交，失败无副作用；收窄只许在声明范围内进行且同一次执行内不得重新放宽；任何一组出现超出声明上限的增长都整次拒绝；环境能力在 exec 后必须与新的允许、可继承集合求交，结果供审计核对。

## 运行方式

```bash
go test ./...
```
