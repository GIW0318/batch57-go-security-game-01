# batch57-go-safety-sys-15 / mount_option_inheritance

模块路径：`gsb/batch57-go-safety-sys-15`
包名：`task`
实现文件：`mount_option_inheritance.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-sys-15` 导入实现）

## 题面

一次收紧父挂载之后，新建的子挂载没有继承新的只读标志，已存在的子挂载却被悄悄改写；有人拿旧代际的凭据把父级要求的只读清掉，重挂载记录里只剩一条笼统的成功。请在模块 gsb/batch57-go-safety-sys-15 的文件 mount_option_inheritance.go 里实现包名 task、核心类型 MountOptionInheritance 的挂载选项继承与重挂载收紧；只做内存状态机，不接触真实挂载点。

关键方法签名：
NewMountOptionInheritance(cfg InheritanceConfig) *MountOptionInheritance
Config() InheritanceConfig
CreateMount(mountID, parentID string, declared MountFlags) (MountPoint, error)
Tighten(mountID string, add MountFlags) (MountPoint, error)
EffectiveOptions(mountID string) (MountFlags, bool)
MountInfo(mountID string) (MountPoint, bool)
Children(mountID string) []MountPoint
IssueCredential(mountID string, relax MountFlags) (Credential, error)
Remount(credentialID string) (RemountOutcome, error)
RevokeCredential(credentialID string) error
AuditEvents() []AuditEvent
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 标志只有四类：只读、禁止设备、禁止执行、禁止设置位。每个挂载声明自己需要的标志，有效选项等于父挂载有效选项与自身声明按位并集，合成只允许收紧，子级声明不能减去父级已有的标志。
2. CreateMount 的标识去空白后必须非空且唯一，父标识为空表示根挂载；父必须存在，挂载数不得超过配置上限，深度不得超过配置上限，根深度为 0、子深度为父深度加一；空白、重复、未知父分别返回 ErrInvalidMount、ErrMountExists、ErrMountNotFound，超限返回 ErrMountLimit 或 ErrDepthLimit。
3. 子挂载创建时快照父级当时的有效选项；父级之后收紧或放宽只影响新建子挂载，已存在的子挂载有效选项不因父级变化而改写，也不回退。
4. Tighten 把标志并入声明并重算有效选项，该挂载代际加一；传入零标志返回 ErrNoFlags；所给标志已全部存在时是幂等空操作，代际不变，也不写审计。
5. EffectiveOptions 返回有效选项与是否存在；MountInfo 返回挂载记录副本；Children 只返回直接子挂载，按标识升序排列。
6. IssueCredential 为挂载签发一次性放宽凭据，凭据记录挂载标识、当前代际与放宽标志集合；放宽标志为零返回 ErrNoFlags，挂载不存在返回 ErrMountNotFound；任一放宽标志出现在父级有效选项里时返回 ErrInheritedFlag。
7. 凭据一经提交即作废，不论放宽是否被接受；未知、已提交或已撤销的凭据返回 ErrCredentialInvalid，撤销不存在的凭据返回 ErrCredentialNotFound。
8. Remount 成功时只清除自身声明中的放宽标志，有效选项按父级并集重算并保留继承标志，代际加一，返回接受结果、前后有效选项与实际放宽标志。
9. Remount 拒绝的情形：凭据代际与挂载当前代际不一致返回原因码 stale_generation；放宽集合与自身声明交集为空返回原因码 nothing_to_relax；放宽集合含继承标志返回原因码 inherited_flag_locked。三种情形都不改挂载、有效选项与代际。
10. Remount 结果包含挂载标识、是否接受、前后有效选项、实际放宽标志、原因码与代际；拒绝时前后有效选项相同，实际放宽标志为空。
11. 创建、收紧、签发凭据、提交凭据与撤销凭据按发生顺序编号写入审计，AuditEvents 返回副本；快照覆盖挂载、凭据、审计与代际，恢复整体生效，损坏载荷返回 ErrBadSnapshot 且现有内容不变。
12. 同一挂载的并发 Tighten 必须串行，最终有效选项是各次标志的并集，代际按实际发生变更的次数递增；同一凭据的并发 Remount 只能有一个成功，其余返回 ErrCredentialInvalid。

硬约束：有效选项只能沿父级并集方向收紧，继承来的标志不得通过重挂载清除；父级变化只影响新建子挂载，已有子挂载的有效选项保持创建时快照；凭据与挂载代际绑定且一次性使用；同一挂载的并发变更必须原子。交回时给出父子两级在收紧前后的有效选项对照、一次被旧代际凭据拒绝的完整结果，以及并发收紧后的代际与并集。

## 运行方式

```bash
go test ./...
```
