# batch57-go-safety-sys-12 / link_escape_guard

模块路径：`gsb/batch57-go-safety-sys-12`
包名：`task`
实现文件：`link_escape_guard.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-sys-12` 导入实现）

## 题面

沙箱挂载点下的整理作业在预检通过后仍把边界外内容带了进来：一条硬链接指向允许子树之外的文件，一次目录改名把越界后代一起搬进可写区域；另有一次预检与提交之间源文件被替换，提交仍按旧路径落地，事后只见两条矛盾的目录项。请在模块 gsb/batch57-go-safety-sys-12 的文件 link_escape_guard.go 里实现包名 task、类型 LinkEscapeGuard 的链接与重命名裁决器，只用标准库，目录项全部在内存建模，不接触真实文件系统。

关键方法签名：
NewLinkEscapeGuard(cfg GuardConfig) *LinkEscapeGuard
Config() GuardConfig
SetStep(step int)
RegisterSubtree(subtreeID, rootPath string, readOnly bool) (Subtree, error)
AddNode(path, inode, kind string) (Node, error)
AddOutsideInode(inode string) (InodeRecord, error)
PreflightRename(txID, srcPath, dstPath string) (RenamePlan, error)
PreflightHardLink(txID, targetPath, dstPath string) (LinkPlan, error)
CommitRename(txID string) (RenameResult, error)
CommitLink(txID string) (LinkResult, error)
Abort(txID string) error
ExpandDescendants(path string) ([]string, error)
InodeOf(path string) (InodeRecord, bool)
SubtreeOf(path string) (Subtree, bool)
Audit() []GuardAuditEvent
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 子树标识与根路径非空，根路径必须是已登记的目录节点；两个子树的根不能互相包含，违反返回 ErrSubtreeOverlap；子树数达到 MaxSubtrees 返回 ErrSubtreeLimit；只读子树在登记时标记，作为硬链接目标父目录一律返回 ErrReadOnly。
2. 节点路径与 inode 非空，种类只能是 file 或 dir；路径重复返回 ErrNodeExists；父路径不存在或不是目录返回 ErrNodeNotFound；节点个数超过 MaxNodes 返回 ErrNodeLimit；同一 inode 可挂在多条路径上，链接计数按路径条数统计。
3. AddOutsideInode 把 inode 标记为边界之外；边界外的 inode 不得作为重命名源，也不得作为硬链接目标进入子树，判定只看 inode 归属，不看路径前缀。
4. 预检重命名要求源存在且属于已登记子树，否则返回 ErrNodeNotFound 或 ErrOutsideBoundary；目标父目录须存在且为目录，否则返回 ErrTargetParent；源与目标父目录必须同属一个子树，否则返回 ErrCrossSubtree；目标路径已存在返回 ErrTargetExists。
5. 目录重命名展开全部后代，任一后代不属于同一子树或属于边界外，整次返回 ErrDescendantEscape；后代数量超过 MaxDescendants 返回 ErrDescendantBudget；把目录改名到自己的后代之下返回 ErrTargetParent；上述情况一条目录项都不动。
6. 预检硬链接要求目标 inode 不在边界外，目标父目录是可写子树中的目录且路径不存在；链接计数达到 MaxLinksPerInode 返回 ErrLinkLimit。
7. 预检只记录源 inode、目标父目录 inode 与步号，不改任何目录项；计划在预检步号加 MaxPlanSteps 内有效，晚于该步号提交返回 ErrPlanExpired 且目录项保持原样。
8. 提交重命名前重新读取源路径与目标父目录：源路径消失返回 ErrSourceGone，源 inode 与预检记录不一致返回 ErrSourceReplaced，目标父目录 inode 不一致返回 ErrTargetRemounted；任一不符整次拒绝，后代一条都不移动。
9. 提交后整棵子树一次性迁移，新路径到 inode 的映射整体生效，旧路径不再可查；重复提交返回首次结果与相同 inode；已中止的计划提交返回 ErrPlanState。
10. 硬链接提交后目标路径指向目标 inode，链接计数加一；重复提交返回首次结果且链接计数只加一；中止后的计划不得再提交。
11. 同一计划的并发提交只能一个生效，其余调用拿到同一份已提交结果；快照覆盖子树、节点、边界外标记、未决计划与审计，恢复后计划仍按原步号判定有效期，损坏载荷返回 ErrBadSnapshot 且现有内容不变。
12. 登记、预检、提交、中止与拒绝都写入审计事件，带事务号与递增序号；ExpandDescendants 返回按路径升序的直接与间接后代，不含自身。

硬约束：预检与提交之间以 inode 锚点校验，提交整体成功或整次不落地；计划有效期、节点个数、子树数、后代展开数与单 inode 链接数均设上限，超限拒绝且不执行前缀操作；重复提交按事务号幂等，并发提交只产生一个结果。

交付时给出一次目录整体改名与一次硬链接提交前后的路径对照：哪些后代被一起搬走、链接计数从几变到几、被拒绝的那次留下什么，逐条对得上。

## 运行方式

```bash
go test ./...
```
