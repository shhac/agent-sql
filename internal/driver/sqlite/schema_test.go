package sqlite

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"testing"

	"github.com/shhac/agent-sql/internal/driver"
)

func schemaFixture(t *testing.T, ddl ...string) driver.Connection {
	t.Helper()
	path := filepath.Join(t.TempDir(), "schema.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range ddl {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	_ = db.Close()
	conn, err := Connect(Opts{Path: path, Readonly: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// A composite key's columns come back in key order, which is not the order
// the table declares them in.
func TestCompositePrimaryKeyKeepsKeyOrder(t *testing.T) {
	conn := schemaFixture(t, "CREATE TABLE m (a INTEGER, b INTEGER, c INTEGER, PRIMARY KEY (c, a))")
	constraints, err := conn.GetConstraints(context.Background(), "m")
	if err != nil {
		t.Fatal(err)
	}
	var keys [][]string
	for _, c := range constraints {
		if c.Type == driver.ConstraintPrimaryKey {
			keys = append(keys, c.Columns)
		}
	}
	if len(keys) != 1 || !slices.Equal(keys[0], []string{"c", "a"}) {
		t.Errorf("primary key columns = %v, want [[c a]]", keys)
	}
}

// A UNIQUE constraint is reported as one; the index a primary key creates for
// itself is not reported a second time as unique.
func TestUniqueConstraintsLeaveOutThePrimaryKeysIndex(t *testing.T) {
	conn := schemaFixture(t,
		"CREATE TABLE u (id TEXT PRIMARY KEY, email TEXT UNIQUE, org INTEGER, slug TEXT, UNIQUE (org, slug))",
		"CREATE TABLE parent (id INTEGER PRIMARY KEY)",
		"CREATE TABLE child (id INTEGER PRIMARY KEY, parent_id INTEGER REFERENCES parent(id))",
	)
	ctx := context.Background()

	constraints, err := conn.GetConstraints(ctx, "u")
	if err != nil {
		t.Fatal(err)
	}
	var unique [][]string
	for _, c := range constraints {
		if c.Type == driver.ConstraintUnique {
			unique = append(unique, c.Columns)
		}
	}
	slices.SortFunc(unique, func(a, b []string) int { return len(a) - len(b) })
	if len(unique) != 2 || !slices.Equal(unique[0], []string{"email"}) || !slices.Equal(unique[1], []string{"org", "slug"}) {
		t.Errorf("unique constraints = %v, want [[email] [org slug]]", unique)
	}

	all, err := conn.GetConstraints(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	foundFK := slices.ContainsFunc(all, func(c driver.ConstraintInfo) bool {
		return c.Type == driver.ConstraintForeignKey && c.Table == "child" && c.ReferencedTable == "parent" &&
			slices.Equal(c.Columns, []string{"parent_id"}) && slices.Equal(c.ReferencedColumns, []string{"id"})
	})
	if !foundFK {
		t.Errorf("no foreign key child.parent_id -> parent.id in %+v", all)
	}
}

func TestSearchSchemaMatchesColumnsWithoutRegardToCase(t *testing.T) {
	conn := schemaFixture(t, "CREATE TABLE Orders (OrderID INTEGER, note TEXT)")
	result, err := conn.SearchSchema(context.Background(), "order")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Tables) != 1 || result.Tables[0].Name != "Orders" {
		t.Errorf("tables = %+v", result.Tables)
	}
	if len(result.Columns) != 1 || result.Columns[0].Column != "OrderID" {
		t.Errorf("columns = %+v", result.Columns)
	}
}
