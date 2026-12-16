package sqlite

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/shhac/agent-sql/internal/driver"
)

func (c *sqliteConn) GetTables(ctx context.Context, includeSystem bool) ([]driver.TableInfo, error) {
	query := "SELECT name, type FROM sqlite_master WHERE type IN ('table', 'view') ORDER BY name"
	rows, err := c.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var tables []driver.TableInfo
	for rows.Next() {
		var name, typ string
		if err := rows.Scan(&name, &typ); err != nil {
			return nil, err
		}
		if !includeSystem && strings.HasPrefix(name, "sqlite_") {
			continue
		}
		t := "table"
		if typ == "view" {
			t = "view"
		}
		tables = append(tables, driver.TableInfo{Name: name, Type: t})
	}
	return tables, rows.Err()
}

func (c *sqliteConn) DescribeTable(ctx context.Context, table string) ([]driver.ColumnInfo, error) {
	info, err := c.tableInfo(ctx, table)
	if err != nil {
		return nil, err
	}
	var columns []driver.ColumnInfo
	for _, col := range info {
		columns = append(columns, driver.ColumnInfo{
			Name:         col.name,
			Type:         col.typ,
			Nullable:     !col.notNull && col.pk == 0,
			PrimaryKey:   col.pk > 0,
			DefaultValue: col.dflt,
		})
	}
	return columns, nil
}

func (c *sqliteConn) GetIndexes(ctx context.Context, table string) ([]driver.IndexInfo, error) {
	tables, err := c.tablesToScan(ctx, table)
	if err != nil {
		return nil, err
	}

	var indexes []driver.IndexInfo
	for _, tbl := range tables {
		entries, err := c.indexList(ctx, tbl)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			cols, err := c.indexColumns(ctx, entry.name)
			if err != nil {
				return nil, err
			}
			indexes = append(indexes, driver.IndexInfo{Name: entry.name, Table: tbl, Columns: cols, Unique: entry.unique})
		}
	}
	return indexes, nil
}

func (c *sqliteConn) GetConstraints(ctx context.Context, table string) ([]driver.ConstraintInfo, error) {
	tables, err := c.tablesToScan(ctx, table)
	if err != nil {
		return nil, err
	}

	var constraints []driver.ConstraintInfo
	for _, tbl := range tables {
		pkCols, err := c.primaryKeyCols(ctx, tbl)
		if err != nil {
			return nil, err
		}
		if len(pkCols) > 0 {
			constraints = append(constraints, driver.ConstraintInfo{
				Name:    tbl + "_pkey",
				Table:   tbl,
				Type:    driver.ConstraintPrimaryKey,
				Columns: pkCols,
			})
		}

		foreignKeys, err := c.foreignKeys(ctx, tbl)
		if err != nil {
			return nil, err
		}
		constraints = append(constraints, foreignKeys...)

		unique, err := c.uniqueConstraints(ctx, tbl)
		if err != nil {
			return nil, err
		}
		constraints = append(constraints, unique...)
	}
	return constraints, nil
}

func (c *sqliteConn) SearchSchema(ctx context.Context, pattern string) (*driver.SearchResult, error) {
	tables, err := c.tablesLike(ctx, "%"+pattern+"%")
	if err != nil {
		return nil, err
	}

	allTables, err := c.userTableNames(ctx)
	if err != nil {
		return nil, err
	}
	var columns []driver.ColumnMatch
	lowerPattern := strings.ToLower(pattern)
	for _, tbl := range allTables {
		info, err := c.tableInfo(ctx, tbl)
		if err != nil {
			return nil, err
		}
		for _, col := range info {
			if strings.Contains(strings.ToLower(col.name), lowerPattern) {
				columns = append(columns, driver.ColumnMatch{Table: tbl, Column: col.name})
			}
		}
	}

	return &driver.SearchResult{Tables: tables, Columns: columns}, nil
}

func (c *sqliteConn) GetDDL(ctx context.Context, table string) (string, error) {
	var sql string
	err := c.db.QueryRowContext(ctx,
		"SELECT sql FROM sqlite_master WHERE type IN ('table', 'view') AND name = ?", table,
	).Scan(&sql)
	if err != nil {
		return "", err
	}
	if !strings.HasSuffix(strings.TrimSpace(sql), ";") {
		sql = sql + ";"
	}
	return sql, nil
}

func (c *sqliteConn) tablesToScan(ctx context.Context, table string) ([]string, error) {
	if table != "" {
		return []string{table}, nil
	}
	return c.userTableNames(ctx)
}

func (c *sqliteConn) userTableNames(ctx context.Context) ([]string, error) {
	rows, err := c.db.QueryContext(ctx,
		"SELECT name FROM sqlite_master WHERE type IN ('table', 'view') AND name NOT LIKE 'sqlite_%' ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

func (c *sqliteConn) primaryKeyCols(ctx context.Context, table string) ([]string, error) {
	info, err := c.tableInfo(ctx, table)
	if err != nil {
		return nil, err
	}
	keyed := slices.DeleteFunc(info, func(col pragmaColumn) bool { return col.pk == 0 })
	// pk is the column's position within the key, not within the table.
	slices.SortFunc(keyed, func(a, b pragmaColumn) int { return cmp.Compare(a.pk, b.pk) })

	var names []string
	for _, col := range keyed {
		names = append(names, col.name)
	}
	return names, nil
}

// pragmaColumn is one row of PRAGMA table_info.
type pragmaColumn struct {
	name    string
	typ     string
	notNull bool
	dflt    string
	pk      int
}

func (c *sqliteConn) tableInfo(ctx context.Context, table string) ([]pragmaColumn, error) {
	rows, err := c.db.QueryContext(ctx, fmt.Sprintf("PRAGMA table_info(%s)", c.QuoteIdent(table)))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var columns []pragmaColumn
	for rows.Next() {
		var cid, notnull int
		var dflt *string
		col := pragmaColumn{}
		if err := rows.Scan(&cid, &col.name, &col.typ, &notnull, &dflt, &col.pk); err != nil {
			return nil, err
		}
		col.notNull = notnull != 0
		if dflt != nil {
			col.dflt = *dflt
		}
		columns = append(columns, col)
	}
	return columns, rows.Err()
}

// pragmaIndex is one row of PRAGMA index_list. origin says how the index came
// to exist: "c" for CREATE INDEX, "u" for a UNIQUE constraint, "pk" for a
// primary key.
type pragmaIndex struct {
	name   string
	unique bool
	origin string
}

func (c *sqliteConn) indexList(ctx context.Context, table string) ([]pragmaIndex, error) {
	rows, err := c.db.QueryContext(ctx, fmt.Sprintf("PRAGMA index_list(%s)", c.QuoteIdent(table)))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var indexes []pragmaIndex
	for rows.Next() {
		var seq, unique, partial int
		idx := pragmaIndex{}
		if err := rows.Scan(&seq, &idx.name, &unique, &idx.origin, &partial); err != nil {
			return nil, err
		}
		idx.unique = unique == 1
		indexes = append(indexes, idx)
	}
	return indexes, rows.Err()
}

func (c *sqliteConn) indexColumns(ctx context.Context, index string) ([]string, error) {
	rows, err := c.db.QueryContext(ctx, fmt.Sprintf("PRAGMA index_info(%s)", c.QuoteIdent(index)))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var columns []string
	for rows.Next() {
		var seqno, cid int
		var name string
		if err := rows.Scan(&seqno, &cid, &name); err != nil {
			return nil, err
		}
		columns = append(columns, name)
	}
	return columns, rows.Err()
}

func (c *sqliteConn) foreignKeys(ctx context.Context, table string) ([]driver.ConstraintInfo, error) {
	rows, err := c.db.QueryContext(ctx, fmt.Sprintf("PRAGMA foreign_key_list(%s)", c.QuoteIdent(table)))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var constraints []driver.ConstraintInfo
	for rows.Next() {
		var id, seq int
		var refTable, from, to, onUpdate, onDelete, match string
		if err := rows.Scan(&id, &seq, &refTable, &from, &to, &onUpdate, &onDelete, &match); err != nil {
			return nil, err
		}
		constraints = append(constraints, driver.ConstraintInfo{
			Name:              fmt.Sprintf("%s_%s_fkey", table, from),
			Table:             table,
			Type:              driver.ConstraintForeignKey,
			Columns:           []string{from},
			ReferencedTable:   refTable,
			ReferencedColumns: []string{to},
		})
	}
	return constraints, rows.Err()
}

// uniqueConstraints reads UNIQUE constraints off the indexes that enforce
// them. A primary key's own index is left out; it is reported as the key.
func (c *sqliteConn) uniqueConstraints(ctx context.Context, table string) ([]driver.ConstraintInfo, error) {
	indexes, err := c.indexList(ctx, table)
	if err != nil {
		return nil, err
	}
	var constraints []driver.ConstraintInfo
	for _, idx := range indexes {
		if !idx.unique || idx.origin == "pk" {
			continue
		}
		cols, err := c.indexColumns(ctx, idx.name)
		if err != nil {
			return nil, err
		}
		constraints = append(constraints, driver.ConstraintInfo{
			Name: idx.name, Table: table, Type: driver.ConstraintUnique, Columns: cols,
		})
	}
	return constraints, nil
}

func (c *sqliteConn) tablesLike(ctx context.Context, like string) ([]driver.TableInfo, error) {
	rows, err := c.db.QueryContext(ctx,
		"SELECT name FROM sqlite_master WHERE type IN ('table', 'view') AND name NOT LIKE 'sqlite_%' AND name LIKE ? COLLATE NOCASE",
		like)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var tables []driver.TableInfo
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		tables = append(tables, driver.TableInfo{Name: name})
	}
	return tables, rows.Err()
}
