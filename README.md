# batch57-go-game-other-04 / setting_scope_committer

模块路径：`gsb/batch57-go-game-other-04`
包名：`task`
实现文件：`setting_scope_committer.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-other-04` 导入实现）

## 题面

对局内切换画质时出现设置回弹：同一作用域里只有一部分键生效，另一部分仍停在待提交，回退时又误伤了其它作用域已应用的项；依赖条件已经失效的键照样被写入，依赖顺序也经常颠倒，先应用了下游再检查上游。排查时还发现，等值提交被算成一次真实应用，跨作用域的依赖读到了对方尚未提交的值。请在模块 `gsb/batch57-go-game-other-04` 的文件 `setting_scope_committer.go` 里实现包名 `task`、核心类型 `SettingScopeCommitter` 的设置项提交器，只用标准库。

公开方法签名：
NewSettingScopeCommitter() *SettingScopeCommitter
Define(key, scope string, deps []Dependency) (Setting, error)
SetPending(key string, value int) (Setting, error)
ClearPending(key string) (Setting, error)
Commit(scope string) (CommitReport, error)
Rollback(scope string) (CommitReport, error)
Applied(key string) (int, bool)
Pending(key string) (int, bool)
SettingState(key string) (Setting, bool)
ScopeKeys(scope string) []string
Explain(key string) (Explanation, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. Define 的键不得为空、作用域只能是 global、profile、match 三者之一，重复键返回 ErrSettingExists；新项的已应用值与待提交值都为零，依赖按声明原样保存。
2. SetPending 与 ClearPending 只接受已定义的键，未知键返回 ErrSettingNotFound；ClearPending 把待提交标记与待提交值一起清掉。
3. Commit 只看指定作用域的待提交项，没有待提交项返回 ErrNoPending，作用域非法返回 ErrInvalidScope；其它作用域的待提交值一律不动。
4. 提交前先做一次全图环检测，任何依赖成环都让本次提交整体拒绝并返回 ErrDependencyCycle，不进入逐项校验，也不改动任何值。
5. 提交时只对待提交键做依赖拓扑排序，同级按键名升序；依赖只在本作用域内的待提交键之间产生先后，跨作用域的依赖不改变顺序。
6. 逐项校验所依赖的键：依赖键不存在返回 ErrDependencyNotFound；依赖键的有效值小于声明下限返回 ErrDependencyCondition；跨作用域只读对方的已应用值。
7. 同作用域内任意一项校验失败时，把本作用域所有已应用值恢复到提交前，待提交值与待提交标记保持不变，其它作用域不受影响；成功后待提交标记清除。
8. 待提交值等于已应用值的项不写入应用列表，也不改变取值，但依赖它的项仍按它的当前值重新校验；一个作用域内全部待提交项都等值时，提交返回 NoOp 为真且应用列表为空。
9. 成功提交的应用列表按实际应用顺序给出；Explain 返回键的作用域、已应用值、待提交值与阻塞它的依赖键，没有阻塞时为空。
10. Rollback 只丢弃指定作用域的待提交值并返回被丢弃的键，未知作用域返回 ErrInvalidScope，没有待提交项返回 ErrNoPending。
11. 快照保存全部设置、依赖与两种取值，恢复后作用域、依赖与待提交标记逐项一致；损坏载荷返回 ErrBadSnapshot 且现有内容不变。
12. 并发提交同一作用域只能成功一次，其余调用返回 ErrNoPending；同一次提交中不得让任何键处于应用了一半的状态。

硬约束：同作用域整体原子应用，失败只回退本作用域；依赖必须按拓扑序处理且成环整体拒绝；跨作用域只读已应用值；等值提交为无操作。交付时请给出一次提交前后的作用域取值表，标出应用顺序、每个键的取值来源与阻塞键，并与提交报告的 Applied 列表逐行对应。

## 运行方式

```bash
go test ./...
```
