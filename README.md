# batch57-go-safety-sys-04 / subreaper_scope

模块路径：`gsb/batch57-go-safety-sys-04`
包名：`task`
实现文件：`subreaper_scope.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-sys-04` 导入实现）

## 题面

沙箱内的作业进程在退出后出现孤儿漂移：子进程被外层挂到了错误的作用域，终止请求又越过隔离边界，把同机另一组作业里的进程一起收走。这些进程原本只是被标记为收养点，接管记录里也没有代际，排查时无法判断某个孤儿究竟被第几层接管，回收过的进程还会在快照恢复之后重新出现在终止结果里。请在模块 `gsb/batch57-go-safety-sys-04` 的文件 `subreaper_scope.go` 里实现包名 `task`、核心类型 `SubreaperScope` 的进程树与终止作用域管理，只用标准库。

公开方法签名：
NewSubreaperScope() *SubreaperScope
RegisterProcess(pid int) (ProcessNode, error)
AttachChild(parentPID, childPID int) (ProcessNode, error)
MarkSubreaper(pid int) (ProcessNode, error)
Exit(pid int) (ExitResult, error)
Reap(pid int) (ProcessNode, error)
OpenScope(scopeID string, rootPID, maxDepth int) (Scope, error)
FreezeScope(scopeID string) (Scope, error)
Terminate(scopeID string) (TerminationReport, error)
TreeNode(pid int) (ProcessNode, bool)
Adoptions() []AdoptionRecord
ScopeState(scopeID string) (Scope, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 进程号必须为正，重复登记返回 ErrProcessExists；新建进程处于 running、父进程为 0、代际为 0。
2. AttachChild 要求父进程存在且仍在运行，否则分别返回 ErrProcessNotFound 与 ErrProcessExited；新子进程号不得已登记，也不得与父进程相同；挂载成功后边立即生效。
3. MarkSubreaper 只作用于运行中的进程，可重复调用；已退出进程返回 ErrProcessExited。
4. Exit 把进程置为 exited，为它的每个直接子进程挑选接管的进程：优先取最近的、仍在运行且被标记为收养点的祖先，没有这样的祖先就取最近的在世祖先；一次接管把子进程的代际加一并写一条收养记录，记录包含序号、原子进程、原父进程、新父进程与新代际。
5. 没有任何在世祖先时子进程保持原父指针且不产生收养记录；重复 Exit 同一进程返回首次结果并把 Repeated 置真，收养记录只产生一次。
6. Reap 只接受已退出进程，运行中返回 ErrProcessState；已回收进程再次 Reap 返回原记录。
7. OpenScope 要求标识非空、代际上限不小于零、根进程存在且运行；重复标识返回 ErrScopeExists，根进程已退出返回 ErrProcessExited。
8. FreezeScope 只在根进程与代际上限内捕获仍存活的成员，按进程号升序记录；重复冻结返回同一成员集合；已关闭作用域返回 ErrScopeState。
9. Terminate 对尚未冻结的作用域先冻结再传播；冻结时的成员按进程号升序处理，运行中的成员转 exited 并进入 Killed，已经不存活的成员进入 Survived。
10. 终止只覆盖冻结成员，作用域外的进程保持运行；被终止成员留下的作用域外子进程按第 4 条的规则改挂到最近的在世祖先。
11. 作用域关闭后再次 Terminate 返回首次报告并把 Repeated 置真，不会二次传播；快照保存进程、收养记录、退出结果与作用域，恢复后父子关系、代际与成员集合逐项一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。
12. 并发调用 Exit 与 Terminate 必须串行：同一进程的并发退出只产生一份收养结果，同一作用域的并发终止只产生一份报告。

硬约束：父子边只能指向运行中的进程，接管与回收在同一临界区内完成；终止传播严格限制在冻结成员的代际内，越界一律不处理；收养与终止都必须幂等。交付时请给出一次终止前后的进程表，标明哪些进程被接管、接管到哪一层、代际是多少，与报告里的 Killed 与 Survived 两列逐行对应。

## 运行方式

```bash
go test ./...
```
