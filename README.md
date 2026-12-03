# batch57-go-safety-sys-01 / sandbox_path_resolver

模块路径：`gsb/batch57-go-safety-sys-01`
包名：`task`
实现文件：`sandbox_path_resolver.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-sys-01` 导入实现）

## 题面

沙箱隔离内的相对路径解析出现了两次越界：一次是符号链接指向沙箱外的目录，解析仍然成功并打开了外部对象；另一次是路径解析完成、真正打开之前，目标被替换成另一个对象，打开操作没有察觉。还有一个更细的故障：多级符号链接串联时展开次数没有累计，预算形同虚设；末尾带分隔符的路径指向普通文件时，也被当作目录放行。请在模块 `gsb/batch57-go-safety-sys-01` 的文件 `sandbox_path_resolver.go` 里实现包名 `task`、核心类型 `SandboxPathResolver` 的沙箱路径解析库：逐段解析、按预算限制符号链接展开与父目录上跳，并在打开时点复查对象身份。

关键方法签名：
NewSandboxPathResolver(cfg SandboxConfig) *SandboxPathResolver
Config() SandboxConfig
AddRoot(rootID string) (RootHandle, error)
RootOf(rootID string) (RootHandle, bool)
AddDirectory(rootID, path string) (ObjectRef, error)
AddFile(rootID, path string) (ObjectRef, error)
AddSymlink(rootID, path, target string) (ObjectRef, error)
AddHardlink(rootID, path, existingPath string) (ObjectRef, error)
Resolve(rootID, path string) (Resolution, error)
Open(res Resolution) (OpenedObject, error)
ReplaceObject(rootID, path, objectID string) (ObjectRef, error)
Reason(rootID, path string) (RejectReason, bool)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 根登记：标识非空（ErrInvalidRoot），重复返回 ErrRootExists；每个根自动带一个根目录对象；未知根上的解析返回 ErrRootNotFound。
2. 对象登记路径必须是以斜杠开头的规范路径，含点段、上跳段、空段或末尾斜杠返回 ErrInvalidPath；父路径必须存在（ErrNotFound）且为目录（ErrNotDirectory）；同一路径重复返回 ErrObjectExists；每个根的对象数达到 MaxObjects 返回 ErrObjectLimit。
3. 目录、普通文件、符号链接分别登记；符号链接目标必须非空，可以是根内绝对路径，也可以是相对链接所在目录的路径；硬链接别名与目标共享同一对象标识。
4. 解析从根目录开始逐段推进：空段与点段跳过，普通段查对象，文件只能作为最后一段，目录压栈，上跳段弹栈。
5. 上跳段不能在根目录之上执行，否则返回 ErrEscape；上跳次数超过 MaxUpLevels 返回 ErrUpLevelBudget，未超限时按实际次数记账。
6. 符号链接按目标继续解析；每次展开都计数，超过 MaxSymlinkExpansions 返回 ErrSymlinkBudget；绝对目标从根重新开始，链接不得越出根。
7. 处理段数超过 MaxPathSegments 返回 ErrPathSegments；请求末尾带分隔符时最终对象必须是目录，否则返回 ErrTypeMismatch。
8. 解析结果给出规范路径、对象标识、类型、展开次数与上跳次数；失败的解析在 Reason 中记录根标识、请求路径与原因码，成功解析清除该路径的旧记录。
9. Open 只接受解析结果：对象仍在且标识与类型都一致才打开；对象缺失返回 ErrNotFound，标识或类型变化返回 ErrIdentityChanged，不得打开替换后的对象。
10. ReplaceObject 把指定路径背后的对象标识换掉并保留类型，解析失败时不改动任何对象；空标识返回 ErrInvalidObject。
11. 快照覆盖全部根与对象表；恢复后解析、打开、替换与新增照常工作且标识不冲突；损坏载荷返回 ErrBadSnapshot 且现有内容不变。

硬约束：解析逐段进行，符号链接展开与父目录上跳各有独立预算，任一超限立即拒绝（上限/预算）；打开时点必须复查对象身份，解析与打开之间被替换的对象不得打开（并发/原子）；快照整体替换且恢复后预算与对象表一致（快照/恢复）。交付时给出两条路径的解析记录：一条含两级符号链接，一条在上跳预算边界上；两条都要列出规范路径、展开次数与上跳次数，并标出拒绝发生在哪一段。

## 运行方式

```bash
go test ./...
```
