# batch57-go-game-render-06

## 题面

缓冲块在围栏还没推进时就被第二次签发，上一帧的绘制仍在读同一块显存，画面出现随相机移动的条纹污染；另一处故障是同一租约被交回两次，待回收表里出现两条记录，回收时把已经重新签发的块又放回空闲表。模块把签发、交回、推进围栏、回收拆成四步，并用围栏帧号与在飞帧数决定一块显存何时可以再次使用。

范围：模块路径 gsb/batch57-go-game-render-06，文件 gpu_buffer_lease_registry.go，包名 task，核心类型 GpuBufferLeaseRegistry，缓冲块 BufferBlock，租约 Lease，回收结果 ReclaimResult，统计 RegistryStats，解释 LeaseExplanation，配置 GpuRegistryConfig。只使用标准库，帧号是调用方传入的逻辑帧号，不读墙钟，也不依赖真实图形设备。

公开接口：
NewGpuBufferLeaseRegistry(cfg GpuRegistryConfig) *GpuBufferLeaseRegistry
Config() GpuRegistryConfig
SetInFlight(n int64) error
Acquire(leaseID string, sizeClass int, usageBits uint32, frame int64) (Lease, error)
Release(leaseID string, frame int64) (Lease, error)
AdvanceFence(frame int64) (int64, error)
Reclaim() (ReclaimResult, error)
Stats() RegistryStats
ExplainLease(leaseID string) (LeaseExplanation, bool)
BufferOf(bufferID string) (BufferBlock, bool)
LeaseOf(leaseID string) (Lease, bool)
PendingReclaim() []string
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. Acquire 要求租约编号非空且未被使用、尺寸类为正、用途位非零、帧号非负；编号重复返回 ErrLeaseExists，参数不合法分别返回 ErrInvalidLease、ErrInvalidSize、ErrInvalidUsage、ErrInvalidFrame。
2. 申请帧号早于当前已完成帧号时返回 ErrFrameOrder；有效租约数达到 MaxActiveLeases 时返回 ErrLeaseLimit，且不创建缓冲块。
3. 复用只发生在空闲块上，且尺寸类与用途位必须同时相等；按缓冲块创建顺序取第一块匹配的空闲块；没有匹配块时在缓冲块总数未达 MaxBuffers 前新建，达到上限返回 ErrBufferLimit。
4. 新块首次签发的租约代为 1，之后每次复用把该块的租约代加一；租约、解释与快照都携带这个租约代。
5. Release 只接受活跃租约，帧号不得早于申请帧，否则返回 ErrFrameOrder；未知租约返回 ErrLeaseNotFound；交回把块置为已交回并记录释放帧，但块不立即变为空闲。
6. 同一租约重复交回返回第一次交回后的记录，不报错、不改写释放帧、不新增待回收项；已回收并再次签发的块，旧租约代再次交回视为无效，不得进入待回收表。
7. AdvanceFence 只允许前进，帧号为负返回 ErrInvalidFrame，倒退返回 ErrFenceRegression；推进围栏本身不回收任何块。
8. SetInFlight 只接受 0 到 MaxInFlightFrames 之间（含两端）的值，否则返回 ErrInvalidInFlight；在飞帧数只影响之后的回收判定，不改写已交回块的释放帧。
9. Reclaim 的回收条件是已完成帧号大于等于释放帧加在飞帧数；满足条件的块按释放帧升序、再按缓冲块编号升序处理，单次最多回收 MaxReclaimPerCall 块，仍有候选时 LimitHit 为真；回收后块回到空闲态并清空释放帧。
10. ExplainLease 对活跃租约返回原因 leased 与回收帧 -1；对已交回租约返回释放帧、回收帧与 waiting_fence 或 ready；未知租约第二返回值为假。
11. Stats 的缓冲块总数、空闲、已签发、待回收、活跃租约、围栏与在飞帧数必须与各查询一致；BufferOf 与 LeaseOf 返回记录副本，PendingReclaim 按释放帧与编号排序。
12. 快照包含全部缓冲块（含租约代、状态与释放帧）、全部租约、围栏、在飞帧数与编号计数；恢复后已交回未回收的块仍受围栏条件约束，不得提前变为空闲；非法字节返回 ErrBadSnapshot。

硬约束：回收判定只由围栏帧号、释放帧与在飞帧数三者决定，同一输入重复调用得到同一结果；交回幂等，重复交回不产生第二个待回收项；单次回收数量受上限约束；缓冲块复用必须尺寸类与用途位双匹配，租约代随复用递增。

验收：交回 gpu_buffer_lease_registry.go 与一份回收时序表，按释放帧列出租约代、在飞帧数、回收帧与上限命中情况，并注明尺寸类与用途位双匹配的复用块；tests 下 15 条用例须全部通过，时序表与 Reclaim 实际输出不一致即判为不合格。

## 运行方式

模块路径：`gsb/batch57-go-game-render-06`  
包名：`task`  
实现文件：`gpu_buffer_lease_registry.go`  
测试目录：`tests/`

```bash
go test ./...
```
