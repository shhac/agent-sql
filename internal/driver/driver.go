// Package driver defines the shared interface that all database drivers implement.
package driver

import (
	"context"
)

// Driver identifies a database driver type.
type Driver string

const (
	DriverPG          Driver = "pg"
	DriverCockroachDB Driver = "cockroachdb"
	DriverMySQL       Driver = "mysql"
	DriverMariaDB     Driver = "mariadb"
	DriverSQLite      Driver = "sqlite"
	DriverDuckDB      Driver = "duckdb"
	DriverSnowflake   Driver = "snowflake"
	DriverMSSQL       Driver = "mssql"
)

// AllDrivers lists all supported driver names for error messages and help text.
var AllDrivers = []Driver{
	DriverPG, DriverCockroachDB, DriverSQLite, DriverDuckDB,
	DriverMySQL, DriverMariaDB, DriverSnowflake, DriverMSSQL,
}

// QueryOpts controls query execution behavior.
type QueryOpts struct {
	Write bool
}

// QueryResult holds the result of a SQL query.
type QueryResult struct {
	Columns      []string
	Rows         []map[string]any
	RowsAffected int64
	Command      string // e.g. "INSERT", empty for SELECT
}

// TableInfo describes a database table or view.
type TableInfo struct {
	Name   string `json:"name"`
	Schema string `json:"schema,omitempty"`
	Type   string `json:"type,omitempty"` // "table" or "view"
}

// ColumnInfo describes a table column.
type ColumnInfo struct {
	Name         string `json:"name"`
	Type         string `json:"type"`
	Nullable     bool   `json:"nullable"`
	DefaultValue string `json:"default_value,omitempty"`
	PrimaryKey   bool   `json:"primary_key,omitempty"`
}

// IndexInfo describes a database index.
type IndexInfo struct {
	Name    string   `json:"name"`
	Table   string   `json:"table"`
	Schema  string   `json:"schema,omitempty"`
	Columns []string `json:"columns"`
	Unique  bool     `json:"unique"`
}

// ConstraintType classifies a constraint.
type ConstraintType string

const (
	ConstraintPrimaryKey ConstraintType = "primary_key"
	ConstraintForeignKey ConstraintType = "foreign_key"
	ConstraintUnique     ConstraintType = "unique"
	ConstraintCheck      ConstraintType = "check"
)

// ConstraintInfo describes a database constraint.
type ConstraintInfo struct {
	Name              string         `json:"name"`
	Table             string         `json:"table"`
	Schema            string         `json:"schema,omitempty"`
	Type              ConstraintType `json:"type"`
	Columns           []string       `json:"columns"`
	ReferencedTable   string         `json:"referenced_table,omitempty"`
	ReferencedColumns []string       `json:"referenced_columns,omitempty"`
	Definition        string         `json:"definition,omitempty"`
}

// SearchResult holds schema search results.
type SearchResult struct {
	Tables  []TableInfo   `json:"tables"`
	Columns []ColumnMatch `json:"columns"`
}

// ColumnMatch is a column that matched a search pattern.
type ColumnMatch struct {
	Table  string `json:"table"`
	Column string `json:"column"`
}

// Connection is the core driver interface. Every database driver implements this.
// All methods that perform I/O take context.Context for timeout and cancellation.
type Connection interface {
	// Query executes a SQL statement and returns the result.
	Query(ctx context.Context, sql string, opts QueryOpts) (*QueryResult, error)

	// GetTables lists tables and views. When includeSystem is false, system tables are excluded.
	GetTables(ctx context.Context, includeSystem bool) ([]TableInfo, error)

	// DescribeTable returns column information for a table.
	DescribeTable(ctx context.Context, table string) ([]ColumnInfo, error)

	// GetIndexes returns indexes. If table is empty, returns indexes for all tables.
	GetIndexes(ctx context.Context, table string) ([]IndexInfo, error)

	// GetConstraints returns constraints. If table is empty, returns all constraints.
	GetConstraints(ctx context.Context, table string) ([]ConstraintInfo, error)

	// SearchSchema searches table and column names by pattern.
	SearchSchema(ctx context.Context, pattern string) (*SearchResult, error)

	// QuoteIdent quotes an identifier for safe use in SQL.
	QuoteIdent(name string) string

	// BuildSampleSelect composes `SELECT * FROM <quotedTable>[ WHERE ...] LIMIT n`
	// in the dialect's native form. Most drivers delegate to SuffixLimitSelect;
	// MSSQL overrides to emit `SELECT TOP n * FROM ...` instead. Used by
	// `query sample` — the CLI owns every byte of the input here, so dialect
	// composition stays inside the driver and never touches user SQL.
	BuildSampleSelect(quotedTable, whereClause string, n int) string

	// Close releases the connection resources.
	Close() error
}

// StreamingResult holds either a streaming iterator or a write result.
type StreamingResult struct {
	Iterator     *RowIterator // nil for write results
	RowsAffected int64
	Command      string
}

// StreamingQuerier is an optional interface for drivers that support streaming.
// The CLI prefers this over Query() for read operations.
type StreamingQuerier interface {
	QueryStream(ctx context.Context, sql string, opts QueryOpts) (*StreamingResult, error)
}

// DDLDumper is an optional interface for drivers that can produce CREATE TABLE DDL.
// Used by `schema dump --format sql`.
type DDLDumper interface {
	GetDDL(ctx context.Context, table string) (string, error)
}
