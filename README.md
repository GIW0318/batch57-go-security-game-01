# batch57-go-safety-sys-13 / creation_mode_deriver

模块路径：`gsb/batch57-go-safety-sys-13`
包名：`task`
实现文件：`creation_mode_deriver.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-safety-sys-13` 导入实现）

## 题面

新建对象的有效权限在落地时与预期不符：父目录只声明了用户位，组位却被当成全允许补齐；带 setgid 的目录创建出的子项丢了组归属；umask 与默认项的先后顺序写反，本来就该收窄的结果反而放宽。另一批创建请求在父目录默认项换代过程中读到了半新半旧的默认项。请在模块 `gsb/batch57-go-safety-sys-13` 的文件 `creation_mode_deriver.go` 中实现包名 `task`、核心类型 `CreationModeDeriver` 的新建对象权限推导器。

关键方法签名：
NewCreationModeDeriver() *CreationModeDeriver
RegisterParent(spec ParentSpec) (Parent, error)
SetUmask(mode Mode) error
Umask() Mode
LookupParent(parentID string) (Parent, bool)
Derive(req CreateRequest) (DerivedMode, error)
DeriveWithKey(key string, req CreateRequest) (DerivedMode, error)
LookupRecord(seq uint64) (DeriveRecord, bool)
Records() []DeriveRecord
SpecialBitsOf(parentID string) (SpecialBits, error)
RotateDefaults(parentID string, defaults DefaultSpec) (Parent, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 父目录标识与组名非空且唯一，重复注册返回 ErrParentExists，空标识返回 ErrInvalidParent；默认项的三个类别用 Has 标记是否声明，声明值超过 7 返回 ErrInvalidMode。
2. 请求必须给出父目录、名称、类别 file 或 dir、请求模式；名称空白返回 ErrInvalidRequest，未知类别返回 ErrInvalidKind，请求模式任一分量超过 7 返回 ErrInvalidMode，父目录不存在返回 ErrParentNotFound。
3. 推导只允许收窄：每个类别先取请求模式与父目录默认项的交集，再扣除 umask 的对应位；父目录该类别未声明时按零权限处理，不允许用请求值或全允许补齐。
4. umask 通过 SetUmask 设置，三个分量都必须在 0 到 7 之间，非法返回 ErrInvalidMode；Umask 返回当前值。
5. 父目录标记只读时拒绝创建并返回 ErrParentReadOnly，同时留下一条 Denied 记录与原因，已推导模式为零值。
6. 父目录带 setgid 时，子项的组归属取父目录组名，不再用请求里的组名；新建目录继承 setgid 位，新建文件不带 setgid；sticky 位从不向子项传递。
7. SpecialBitsOf 返回父目录的 setgid 与 sticky 判定，未知父目录返回 ErrParentNotFound；父目录的 setgid 与 sticky 同时存在时，子项只继承 setgid，sticky 不传递。
8. RotateDefaults 替换父目录默认项并把代递增；换代只影响之后的创建，已有推导记录的模式与代保持不变；记录里的父目录代用于重放。
9. DeriveWithKey 以键做幂等：同键同请求返回第一次的序号与模式，不新增记录；同键不同请求返回 ErrKeyConflict；空键返回 ErrInvalidKey。
10. 每条推导（含被拒绝的尝试）按序号写入记录，LookupRecord 按序号查询，Records 按序号返回全部记录；被拒绝记录带 Denied 与原因，不产生派生模式。
11. 快照覆盖 umask、父目录（含代与默认项）、推导记录与幂等键；恢复后查询结果与键绑定一致，损坏载荷返回 ErrBadSnapshot 且现有内容不变。
12. 推导与父目录默认项换代并发时按同一份父目录快照隔离：每条记录携带的父目录代必须与所用默认项同代，不能读到半新半旧的默认项。

硬约束：任意类别的有效位不得同时超过请求模式、父目录默认项与 umask 三者中的任一项；同一推导键的结果唯一；父目录换代只向前推进，推导记录只追加、不因换代或恢复被改写。交付时请给出「默认项缺类别」与「父目录换代前后」两组推导结果，逐一列出三源各自的位和最终位，必须能互相对上，不得修改测试或按固定输入写死。

## 运行方式

```bash
go test ./...
```
