# batch57-go-game-av-10 / resample_phase_continuity

模块路径：`gsb/batch57-go-game-av-10`
包名：`task`
实现文件：`resample_phase_continuity.go`
用例目录：`tests/`（`package task`，经 `gsb/batch57-go-game-av-10` 导入实现）

## 题面

连续播放一段音乐时，块与块之间出现规律性的咔哒声：每个块开始时相位被重新算成零，上一块的最后一个输入样本没有带过来；有人在块中间改了重采样比，同一块内前后样本步长不一致；切换比之后的第一个块又跳回旧相位，输出样本数也和约定对不上。请在模块 gsb/batch57-go-game-av-10 的文件 resample_phase_continuity.go 里实现包名 task、核心类型 ResamplePhaseContinuity 的块式重采样器，只用内存中的样本切片，按逻辑块号推进。

公开接口：
NewResamplePhaseContinuity(cfg ResampleConfig) (*ResamplePhaseContinuity, error)
Config() ResampleConfig
SetRatio(ratio float64) error
ProcessBlock(input []float64) ([]float64, error)
Phase() float64
BlockIndex() int
Stats() ResampleStats
Residual() int
Flush() ([]float64, error)
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. 初始比必须为正且落在 MinRatio 与 MaxRatio 之间，上下界本身也必须为正且下界不大于上界，否则构造返回 ErrInvalidConfig。
2. SetRatio 只登记待生效比，不改变当前块的比；非有限值或非正数返回 ErrInvalidRatio，超出配置区间返回 ErrRatioRange；成功登记后 Stats 的 PendingRatio 反映新值而 Ratio 保持旧值。
3. ProcessBlock 在每个块开始时应用待生效比；块内所有输出都使用同一个比，块内不切换。
4. 每个块的输出样本数由块内可用输入区间数与当前比决定，块首输出从当前相位起算，输出位置每前进一步消耗一个输入样本的 1/ratio；块末剩余相位写入下一块，不得归零。
5. 插值使用跨块保留的上一输入样本作为块首基准，块内第零个输出可以落在上一块末样本与当前块首样本之间；第二块的首个输出值必须是这两点的线性插值。
6. 相位始终落在零到一个输入样本步长之间，块与块之间不得累积超过一个输入样本的误差；块号只在非空块处理后加一。
7. 比恰好为一比一时按直通处理，输出与输入逐样本相同，同时相位仍按输入样本推进，不得跳过相位维护。
8. 零长度输入块不产出样本、不消耗相位、不改变块号，也不改变总输入与总输出计数。
9. 首个块就登记了新的比时，从构造时的初始相位开始计算，不借用不存在的上一块末尾相位；首个块没有上一输入样本，以本块首样本作为插值锚点。
10. Stats 返回当前比、待生效比、相位、块号、累计输入样本数、累计输出样本数与关闭标记，同一状态下多次读取结果一致。
11. Residual 返回 Flush 将要产出的样本数；Flush 在相位大于零时补出一个等于最后输入样本的收尾样本，否则返回空切片，随后流关闭；关闭后 ProcessBlock 与再次 Flush 都返回 ErrStreamClosed。
12. 快照保存比、待生效比、相位、上一输入样本、块号与累计计数，恢复后下一块从同一相位继续并产出相同样本；损坏载荷返回 ErrBadSnapshot 且不改动现有状态。

硬约束：重采样比只在块边界生效，块内输出使用同一个比；相位与上一输入样本必须跨块保留；每块输出计数必须精确，相位误差不超过一个输入样本；块号单调，同一状态下重复读取与重复快照结果一致。交付时给出连续三个块的起始相位、输出样本数与末相位，并让第二块首样本的插值结果能与第一块末样本逐值对上。

## 运行方式

```bash
go test ./...
```
