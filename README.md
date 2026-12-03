# batch57-go-game-other-01 / input_keymap_resolver

模块路径：`gsb/batch57-go-game-other-01`
包名：`task`
实现文件：`input_keymap_resolver.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-other-01` 导入实现）

## 题面

键盘与手柄两套设备接入后，同一份按键方案里出现了互相抢键的情况：同一个组合键上挂了两个动作，谁生效全看注册顺序；改为按优先级裁决之后，优先级相同的两条又谁生效说不清；保留组合键还能被成功绑定，应用整份方案时中途失败却留下了半套新绑定。请在模块 `gsb/batch57-go-game-other-01` 的文件 `input_keymap_resolver.go` 里实现包名 `task`、核心类型 `InputKeymapResolver` 的输入映射解析器：绑定由设备域与规范化组合键定位，组合键内按键顺序不影响相等判断，同一设备域同一组合键只能有一个生效动作，整份方案的应用是原子的。

公开方法签名：
NewInputKeymapResolver(cfg KeymapConfig) *InputKeymapResolver
Config() KeymapConfig
MapAction(bindingID, action, scope string, keys []string, priority int) (Binding, error)
SetChord(bindingID string, keys []string) (Binding, error)
RemoveChord(bindingID string) (Binding, error)
Resolve(scope string, keys []string) (Resolution, error)
NormalizeChord(keys []string) (string, error)
SetReserved(keys []string) ([]string, error)
Reserved() []string
DisableScope(scope string) (int, error)
EnableScope(scope string) (int, error)
ApplyPreset(presetID string, specs []BindingSpec) (Preset, error)
Binding(bindingID string) (Binding, bool)
Bindings(scope string) []Binding
Explain(bindingID string) (Explanation, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 绑定标识唯一，动作与设备域非空，优先级为非负整数；组合键按键先做去空白、转小写、去重，修饰键按 ctrl、alt、shift、meta 固定顺序排在前，其余键按字典序排列；空组合键或含分隔符的键返回 ErrInvalidChord。
2. MapAction 成功时绑定序号按注册顺序递增，重复标识返回 ErrBindingExists，超过绑定上限返回 ErrBindingLimit，参数非法返回 ErrInvalidBinding。
3. 同一设备域内，规范化后相同的组合键只允许一个生效动作：先比显式优先级，高者生效；优先级相同再比绑定序号，序号大者生效，另一条转为 suppressed。
4. 不同设备域各自独立，同一组合键在两域可以各有一条生效绑定，停用其中一域不影响另一域。
5. 保留组合键只拒绝新的绑定与改键，命中返回 ErrReservedChord，被拒绝的绑定保持原来的组合键；SetReserved 返回按规范化顺序排列的保留集合，空组合键返回 ErrInvalidChord。
6. SetChord 修改已有绑定的组合键并重新裁决该域冲突，未知标识返回 ErrBindingNotFound，已停用的绑定返回 ErrBindingDisabled；重绑到当前已生效的同一条绑定视为无操作，不改变序号。
7. RemoveChord 把绑定转为 unbound 并清空组合键，同域同键的次优绑定随即恢复生效；重复解绑幂等。
8. Resolve 只返回该设备域当前生效的绑定，没有匹配或整域已停用返回 Found 为 false，设备域从未出现同样返回未找到，组合键非法返回 ErrInvalidChord。
9. DisableScope 与 EnableScope 成对使用：停用把该域全部未解绑的绑定转为 disabled 并返回条数，启用把它们转回候选、重新裁决冲突后返回条数，未知设备域返回 ErrScopeNotFound。
10. ApplyPreset 先用待应用集整体校验再一次性替换：标识重复、动作为空、组合键非法或命中保留集合都返回 ErrInvalidPreset，任何一条失败时已应用集、绑定序号与保留集合都不变；成功时旧绑定全部作废，新绑定序号从 1 连续排列。
11. 仅修饰键组成的组合键按独立键位归一，不与空组合键等同，也不与任何单键组合相等。
12. 快照保存绑定、序号、保留集合与方案标记，恢复后 Resolve、Bindings、Explain 与保存时一致，损坏载荷返回 ErrBadSnapshot 且现有状态不变；同一设备域并发的绑定登记必须串行，序号不得重复或跳号。

硬约束：组合键规范化后按键顺序无关且去重；同一设备域同一组合键至多一个生效动作，裁决只看优先级与序号；方案应用原子，失败时全部保持旧值；保留组合键一律拒绝；快照与恢复逐字段一致。交付时给出同一组合键在三条不同优先级绑定下的生效者与停用者两列，以及一份含保留键的方案被拒绝前后的绑定表，逐行对照。

## 运行方式

```bash
go test ./...
```
