# batch57-go-game-other-03 / locale_fallback_chain

模块路径：`gsb/batch57-go-game-other-03`
包名：`task`
实现文件：`locale_fallback_chain.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-other-03` 导入实现）

## 题面

游戏客户端本地化发布后，玩家在繁体中文界面看到法文条目，另一些键直接显示空白；同一份语言包在切换语言后条目数量对不上，缺键统计每次刷新都在增长。追查发现查找只做了单级命中，缺失的键没有继续回退，占位符不一致的条目也被直接渲染，游戏内文本缺键时返回空串导致界面看起来像加载失败。请在模块 `gsb/batch57-go-game-other-03` 的文件 `locale_fallback_chain.go` 中实现包名 `task`、核心类型 `LocaleFallbackChain` 的本地化回退链。

公开方法签名：
NewLocaleFallbackChain(cfg LocaleConfig) *LocaleFallbackChain
Config() LocaleConfig
SetChain(languages []string) error
Chain() []string
LoadPack(language string, entries map[string]string) (PackStatus, error)
SealPack(language string) (PackStatus, error)
InvalidatePack(language string) (PackStatus, error)
PackState(language string) (PackStatus, bool)
Lookup(key string) (ResolvedText, error)
Explain(key string) ([]LookupStep, error)
ValidatePlaceholders(key string) (PlaceholderReport, error)
Missing(key string) (string, bool)
MissingCount() int
MissingKeys() []string
Snapshot() ([]byte, error)
Restore(data []byte) error

需要落地的行为：
1. 回退链是有序语言序列，链首是精确语言、链尾是默认语言，最多三级；空序列与空元素都返回 ErrInvalidChain，超过上限返回 ErrChainTooLong；同一语言出现两次视为链会自我引用，返回 ErrChainCycle，拒绝设置时保留旧链。换链会清空已记录的缺键，并丢弃不在新链内的语言包。
2. 语言包只能加载链内语言，否则返回 ErrUnknownLanguage；LoadPack 后包处于 partial，SealPack 才进入 complete；对未加载的包封包返回 ErrPackState；InvalidatePack 把包置为 invalid 并保留链位置。包状态取值为 missing、partial、complete、invalid。
3. 只有 partial 与 complete 参与查找；missing 与 invalid 跳过但保留链位置，查找步骤记为 pack_unavailable。
4. Lookup 从链首开始逐级取键，访问顺序与 SetChain 给出的顺序完全一致；某级没有该键记 key_absent 并继续下一级；命中即返回该级语言与文本。
5. 命中条目先与默认语言（链尾）的同键条目比较占位符集合；集合不一致时该条目不采用，记 placeholder_mismatch 并继续回退；默认语言没有该键时没有可比参照，按一致处理。占位符写成花括号名字，重复名字只算一个。
6. 全链都无法给出条目时返回 Found=false、Missing=true、Text 为配置的缺键标记；标记默认 `[missing]`，可由 LocaleConfig.Marker 覆盖；空键返回 ErrInvalidKey。
7. 缺键计数按不同键去重：同一个键反复查找只计一次，MissingKeys 按字典序返回全部缺键。
8. Explain 按链序返回每一步的语言、包状态与结果，不改变缺键计数；结果只能取 hit、key_absent、placeholder_mismatch、pack_unavailable；步骤数量等于实际访问过的语言数，没有访问的语言不进入结果。
9. ValidatePlaceholders 返回键、参照语言、命中条目的占位符集合、参照集合与是否一致；不一致时 Reason 为 placeholder_mismatch。
10. 空字符串是一条有效译文：命中后立即返回空串，不再继续回退；它既不算缺失，也不进入缺键标记。
11. 占位符顺序不同但集合相同视为一致，不做顺序比较。
12. 快照覆盖链、每个包的状态与条目、已记录的缺键；Restore 先整体校验再替换，损坏载荷返回 ErrBadSnapshot 且现有内容不变；快照与恢复不依赖外部文件或系统时钟；查找过程中包被置为失效时，本次查找按已加载的包内容完成。

硬约束：链最多三级且同一语言不得重复；占位符集合必须与默认语言一致才可采用；缺键标记必须可见且同键计数幂等；包状态迁移只允许 missing、partial、complete、invalid 四种取值。交付时给出三级链上一组键的 Explain 步骤和缺键计数，逐步对得上。

## 运行方式

```bash
go test ./...
```
