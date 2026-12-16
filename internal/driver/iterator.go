package driver

// RowIterator streams query results row by row.
// Follows the Go scanner pattern: call Next() in a loop, then check Err().
type RowIterator struct {
	columns []string
	scanFn  func() (map[string]any, error)
	nextFn  func() bool
	errFn   func() error
	closeFn func() error
}

// NewRowIterator creates a RowIterator from function callbacks.
func NewRowIterator(columns []string, next func() bool, scan func() (map[string]any, error), err func() error, close func() error) *RowIterator {
	return &RowIterator{columns: columns, nextFn: next, scanFn: scan, errFn: err, closeFn: close}
}

// Columns returns the column names.
func (r *RowIterator) Columns() []string { return r.columns }

// Next advances to the next row. Returns false when done.
func (r *RowIterator) Next() bool { return r.nextFn() }

// Scan returns the current row as a map.
func (r *RowIterator) Scan() (map[string]any, error) { return r.scanFn() }

// Err returns any error from iteration.
func (r *RowIterator) Err() error { return r.errFn() }

// Close releases the underlying resources.
func (r *RowIterator) Close() error { return r.closeFn() }

// SliceIterator wraps a pre-collected slice as a RowIterator (for non-streaming drivers).
func SliceIterator(columns []string, rows []map[string]any) *RowIterator {
	idx := -1
	return NewRowIterator(
		columns,
		func() bool { idx++; return idx < len(rows) },
		func() (map[string]any, error) { return rows[idx], nil },
		func() error { return nil },
		func() error { return nil },
	)
}

// Collect drains a RowIterator into a QueryResult.
func Collect(iter *RowIterator) (*QueryResult, error) {
	defer func() { _ = iter.Close() }()
	var rows []map[string]any
	for iter.Next() {
		row, err := iter.Scan()
		if err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	if err := iter.Err(); err != nil {
		return nil, err
	}
	return &QueryResult{Columns: iter.Columns(), Rows: rows}, nil
}

// CollectStream buffers a streaming result, so a driver can write QueryStream
// once and have Query follow from it. It takes QueryStream's two return values
// directly. A row error met while collecting comes back as the driver gave it;
// the caller classifies it.
func CollectStream(stream *StreamingResult, err error) (*QueryResult, error) {
	if err != nil {
		return nil, err
	}
	if stream.Iterator == nil {
		return &QueryResult{RowsAffected: stream.RowsAffected, Command: stream.Command}, nil
	}
	return Collect(stream.Iterator)
}
