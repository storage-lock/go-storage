package storage

import "time"

// yearOutOfRange 返回一个 JSON 时间编码会失败的 time.Time。
func yearOutOfRange() time.Time {
	return time.Date(0, 0, 0, 0, 0, 0, 0, time.FixedZone("bad", 0))
}
