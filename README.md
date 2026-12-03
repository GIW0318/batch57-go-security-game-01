# batch57-go-game-dev-05

## 题面

配对成功后，同一个席位被重复确认，入房计数涨到二；一个席位在确认窗口到期后整间房被重置为初始状态，其余已确认席位一起丢失；被拒绝的席位过一轮又绑给了同一个玩家。席位保留是房间内的临时状态，确认窗口按 tick 计，不依赖系统时间。请重做房间席位保留与确认模块，路径 gsb/batch57-go-game-dev-05，文件 match_room_seat_guard.go，包名 task，核心类型 MatchRoomSeatGuard，只用标准库。

公开接口如下：
- NewMatchRoomSeatGuard(cfg SeatGuardConfig) *MatchRoomSeatGuard
- (g *MatchRoomSeatGuard) Config() SeatGuardConfig
- (g *MatchRoomSeatGuard) SetTick(tick int) error
- (g *MatchRoomSeatGuard) Tick() int
- (g *MatchRoomSeatGuard) ReserveSeat(roomID, playerID, matchID string) (Seat, error)
- (g *MatchRoomSeatGuard) ConfirmSeat(roomID, playerID string) (Seat, error)
- (g *MatchRoomSeatGuard) DeclineSeat(roomID, playerID string) (Seat, error)
- (g *MatchRoomSeatGuard) SeatOf(roomID, playerID string) (Seat, bool)
- (g *MatchRoomSeatGuard) RoomState(roomID string) (Room, bool)
- (g *MatchRoomSeatGuard) SweepExpired() int
- (g *MatchRoomSeatGuard) Snapshot() ([]byte, error)
- (g *MatchRoomSeatGuard) Restore(data []byte) error

行为与边界：
1. 保留席位必须带房间、玩家与非空对局标识，任一为空分别返回 ErrInvalidRoom、ErrInvalidPlayer、ErrInvalidMatch；房间不存在时按配置创建，房间数达到上限返回 ErrRoomLimit，房间编号与玩家编号按原样保存。
2. 同一房间内一个玩家只能有一条席位记录：已有保留或已确认席位返回 ErrSeatExists，已拒绝或已到期的席位不允许同一玩家再次保留，返回 ErrSeatState；拒绝与到期都是终态，不提供恢复入口。
3. 房间内处于保留或已确认状态的席位数达到上限时返回 ErrRoomFull；已拒绝与已到期的席位不占上限，其他玩家可以补位，上限只统计活跃席位。
4. 保留时按当前 tick 与窗口长度算出到期 tick，tick 达到到期 tick 的保留席位视为到期；此时确认返回 ErrSeatLapsed 并把该席位置为已到期，到期判定与清扫共用同一口径。
5. 确认是幂等的：已确认席位再次确认返回同一条记录，入房计数保持为一，房间就绪后的重复确认同样不改变就绪判定；确认只改变本席位，重复确认不重置到期 tick。
6. 拒绝只能作用于保留席位，已确认或已到期席位拒绝返回 ErrSeatState；重复拒绝返回同一条已拒绝记录，拒绝不改变房间席位上限。
7. 房间就绪当且仅当处于保留或已确认的席位数等于上限且全部为已确认；任一席位被拒绝或到期后房间回到填充态，房间本身不被解散，房间状态每次按席位记录重新推导。
8. 同一玩家可以在不同房间各保留一个席位，对某个房间的确认、拒绝与到期只作用于该房间的席位；房间就绪后再有玩家保留返回 ErrRoomReady，不同房间的席位数量各自独立计算。
9. SweepExpired 只把已到期的保留席位置为到期并返回数量，已确认席位不受影响，重复清扫返回零；RoomState 返回房间状态、席位上限、确认数与按玩家编号升序的席位列表，清扫不改变已确认计数与席位上限。
10. 时钟只能前进，回退返回 ErrTickRegression；确认、拒绝与清扫在同一临界区内完成，同一席位并发确认只产生一条已确认记录，清扫与确认同时到达时按先进入临界区的结果生效，时钟推进只影响到期判定，不自动清扫。

实现完成后直接跑 go test ./...，全部通过再交付。

## 运行方式

模块路径：`gsb/batch57-go-game-dev-05`
包名：`task`
实现文件：`match_room_seat_guard.go`
测试文件：`tests/test_match_room_seat_guard_test.go`

在模块根目录执行：

```
go test ./...
```

只使用标准库，测试不依赖网络、系统时钟或外部服务。
