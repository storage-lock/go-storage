package storage

import (
	"database/sql"

	"github.com/golang-infrastructure/go-iterator"
)

// SqlRowsIterator 把 sql.Rows 包装为一个迭代器。
//
// 错误处理约定（List 的实现方请对照实现）：
//   - Next 只推进游标。某一行扫描/反序列化失败时 Next 仍返回 true，
//     由 ValueE 返回该行的错误；Value 在这种情况下返回 nil。这样按 ErrorableIterator
//     用 NextE/ValueE 的调用方能定位到具体哪一行坏了，而不会"跳过一行却不知道"。
//   - rows 本身中途出错（连接断、游标失效）：遍历停止，错误记到 Err()。
//     调用方必须检查 Err()，否则会把"中途失败"误认为"正常遍历结束"
//     —— 这是此前的缺陷：只看了 scanErr，SQL 中途出错会被当成遍历完。
//   - 遍历结束或 Close 时释放 rows，避免连接泄露。
type SqlRowsIterator struct {
	rows *sql.Rows
	// rowErr 是最近一行扫描/解码的错误。
	rowErr error
	// rowsErr 是 rows 级错误。
	rowsErr error
	// finished 表示底层 rows 已经走到末尾（正常结束或出错结束）。
	finished bool
	closed   bool
}

var _ iterator.Iterator[*LockInformation] = &SqlRowsIterator{}
var _ iterator.ErrorableIterator[*LockInformation] = &SqlRowsIterator{}

func NewSqlRowsIterator(rows *sql.Rows) *SqlRowsIterator {
	return &SqlRowsIterator{
		rows: rows,
	}
}

// Next 推进到下一行。
func (x *SqlRowsIterator) Next() bool {
	ok, _ := x.NextE()
	return ok
}

// NextE 推进到下一行并返回 rows 级错误（不包括当前行的扫描/解码错误，
// 那些在 ValueE 里返回）。这样按 iterator 接口用 NextE 的调用方不会
// 因为一条坏记录而中断整轮列出。
func (x *SqlRowsIterator) NextE() (bool, error) {
	x.rowErr = nil
	if x.rowsErr != nil {
		return false, x.rowsErr
	}
	if x.rows.Next() {
		return true, nil
	}
	// rows.Next() 返回 false：要么遍历完，要么中途出错，必须区分。
	if err := x.rows.Err(); err != nil {
		x.rowsErr = err
	}
	x.finished = true
	x.closeRows()
	return false, x.rowsErr
}

func (x *SqlRowsIterator) closeRows() {
	if x.closed {
		return
	}
	x.closed = true
	_ = x.rows.Close()
}

// Close 提前结束遍历并释放底层 rows。重复调用安全。
func (x *SqlRowsIterator) Close() error {
	x.finished = true
	x.closeRows()
	return nil
}

// Value 返回当前行的锁信息；当前行不可用时返回 nil。
func (x *SqlRowsIterator) Value() *LockInformation {
	r, _ := x.ValueE()
	return r
}

// ValueE 返回当前行的锁信息和扫描/解码错误。
// 在遍历结束之后调用返回 sql.ErrNoRows（与 database/sql 的约定一致）。
func (x *SqlRowsIterator) ValueE() (*LockInformation, error) {
	if x.rowErr != nil {
		return nil, x.rowErr
	}
	if x.rowsErr != nil {
		return nil, x.rowsErr
	}
	if x.finished {
		return nil, sql.ErrNoRows
	}
	var jsonString string
	if err := x.rows.Scan(&jsonString); err != nil {
		x.rowErr = err
		return nil, err
	}
	info, err := LockInformationFromJsonString(jsonString)
	if err != nil {
		x.rowErr = err
		return nil, err
	}
	if info == nil {
		// JSON null：记录不存在，按空信息处理。
		x.rowErr = ErrEmptyLockInformation
		return nil, x.rowErr
	}
	return info, nil
}

// Err 返回遍历中遇到的第一个错误。
// 按先发生的顺序返回：rows 级错误优先于单行错误（rows 出错后单行错误不再更新）；
// 没有真实错误且已遍历结束时返回 sql.ErrNoRows。
func (x *SqlRowsIterator) Err() error {
	if x.rowsErr != nil {
		return x.rowsErr
	}
	if x.rowErr != nil {
		return x.rowErr
	}
	if x.finished {
		return sql.ErrNoRows
	}
	return nil
}
