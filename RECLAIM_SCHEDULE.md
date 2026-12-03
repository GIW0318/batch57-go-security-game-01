# 回收时序表 (Reclaim Schedule)

配置：`MaxBuffers=6, MaxActiveLeases=8, MaxReclaimPerCall=2, MaxInFlightFrames=3`，运行中 `SetInFlight(2)`。
回收判定：`fence >= 释放帧 + 在飞帧数`；同帧按缓冲块编号升序；单次最多回收 2 块。

## 签发与交回

| 租约 | 缓冲块 | 租约代 | 尺寸类 | 用途位 | 申请帧 | 释放帧 | 可回收帧(释放+在飞2) |
|------|--------|--------|--------|--------|--------|--------|----------------------|
| L1 | buffer-1 | 1 | 1024 | 1 | 0 | 3 | 5 |
| L2 | buffer-2 | 1 | 1024 | 1 | 0 | 3 | 5 |
| L5 | buffer-5 | 1 | 1024 | 1 | 0 | 3 | 5 |
| L3 | buffer-3 | 1 | 2048 | 1 | 0 | 4 | 6 |
| L4 | buffer-4 | 1 | 1024 | 2 | 0 | 5 | 7 |

交回后待回收表（释放帧升序、再按编号升序）：`[buffer-1 buffer-2 buffer-5 buffer-3 buffer-4]`

## 围栏推进与回收（Reclaim 实际输出）

| 步骤 | 围栏帧 | 在飞帧数 | 满足条件的候选 | 本次回收 | LimitHit | 剩余待回收 |
|------|--------|----------|----------------|----------|----------|------------|
| 1 | 4 | 2 | 无（最早可回收帧为 5） | `[]` | false | `[buffer-1 buffer-2 buffer-5 buffer-3 buffer-4]` |
| 2 | 5 | 2 | buffer-1, buffer-2, buffer-5（释放帧3+2） | `[buffer-1 buffer-2]` | true（单次上限 2，仍有候选） | `[buffer-5 buffer-3 buffer-4]` |
| 3 | 5 | 2 | buffer-5 | `[buffer-5]` | false | `[buffer-3 buffer-4]` |
| 4 | 6 | 2 | buffer-3（释放帧4+2） | `[buffer-3]` | false | `[buffer-4]` |
| 5 | 7 | 2 | buffer-4（释放帧5+2） | `[buffer-4]` | false | `[]` |

## 复用（尺寸类与用途位双匹配）

| 租约 | 申请(尺寸类, 用途位) | 结果缓冲块 | 租约代 | 说明 |
|------|----------------------|------------|--------|------|
| L6 | (1024, 1) @帧7 | buffer-1 | 2 | 双匹配，按创建顺序取第一块空闲块 |
| L7 | (1024, 2) @帧7 | buffer-4 | 2 | 双匹配；buffer-2/buffer-5 用途位为 1 不匹配 |
| L8 | (2048, 2) @帧7 | buffer-6 | 1 | 无双匹配空闲块（buffer-3 用途位为 1），新建块 |

## 幂等交回与旧租约代

| 步骤 | 操作 | 结果 |
|------|------|------|
| 1 | L6(buffer-1 gen2) 于帧8交回，围栏推进到 10 | Reclaim 回收 `[buffer-1]`，LimitHit=false |
| 2 | L9 (1024,1) @帧10 签发 | 复用 buffer-1，租约代升为 3 |
| 3 | 旧租约 L6 再次交回 | 返回首次交回记录（releasedFrame=8），不报错、不改写、不新增待回收项；待回收表保持 `[]` |

最终统计：`Buffers=6 Free=3 Leased=3 AwaitingReclaim=0 ActiveLeases=3 Fence=10 InFlight=2`
