package spanner

import (
	"database/sql"
	"encoding/hex"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	_ "modernc.org/sqlite" // sqlite driver registered as "sqlite" with database/sql
)

// engine manages one in-memory SQLite database per Spanner database path
// (projects/P/instances/I/databases/D). It mirrors bigquery's ":memory:"
// pattern: a single connection per database so in-memory state survives
// across queries on the same handle.
type engine struct {
	mu   sync.Mutex
	dbs  map[string]*sql.DB
	ddls map[string][]string // DDL log per database
}

var validIdent = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func newEngine() *engine {
	return &engine{dbs: make(map[string]*sql.DB), ddls: make(map[string][]string)}
}

// dbFor returns the SQLite handle for a Spanner database path, creating it
// if needed. Unknown databases are created on demand (matching the emulator,
// which auto-creates on first use) except where callers check first.
func (e *engine) dbFor(database string) (*sql.DB, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if db, ok := e.dbs[database]; ok {
		return db, nil
	}
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return nil, err
	}
	// One connection per in-memory database keeps all tables and rows in
	// the same shared state (":memory:" is per-connection otherwise).
	db.SetMaxOpenConns(1)
	e.dbs[database] = db
	return db, nil
}

// hasDatabase reports whether the database was explicitly created.
func (e *engine) hasDatabase(database string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	_, ok := e.dbs[database]
	return ok
}

// createDatabase registers a new database. Returns AlreadyExists-shaped
// error if present.
func (e *engine) createDatabase(database string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, ok := e.dbs[database]; ok {
		return errAlreadyExists("Database already exists: %s", database)
	}
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return errInternal("%v", err)
	}
	db.SetMaxOpenConns(1)
	e.dbs[database] = db
	return nil
}

// execDDL applies a parsed DDL statement to the database's SQLite schema.
func (e *engine) execDDL(database string, stmt ddlStatement) error {
	db, err := e.dbFor(database)
	if err != nil {
		return err
	}
	switch stmt.kind {
	case ddlCreateTable:
		if err := e.checkTableExists(db, stmt.table, true); err != nil {
			return err
		}
		cols, pk := sqliteColumns(stmt)
		// SQLite requires the PRIMARY KEY table-constraint inside the parens.
		q := fmt.Sprintf("CREATE TABLE %s (%s)", quoteIdent(stmt.table), strings.Join(cols, ", "))
		if len(pk) > 0 {
			q = fmt.Sprintf("CREATE TABLE %s (%s, PRIMARY KEY (%s))", quoteIdent(stmt.table), strings.Join(cols, ", "), strings.Join(pk, ", "))
		}
		if _, err := db.Exec(q); err != nil {
			return errInternal("creating table %s: %v", stmt.table, err)
		}
		return nil
	case ddlAlterTable:
		for _, col := range stmt.addColumn {
			q := fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s", quoteIdent(stmt.table), col)
			if _, err := db.Exec(q); err != nil {
				return errInternal("alter table %s: %v", stmt.table, err)
			}
		}
		return nil
	case ddlDropTable:
		if err := e.checkTableExists(db, stmt.table, false); err != nil {
			return err
		}
		if _, err := db.Exec(fmt.Sprintf("DROP TABLE %s", quoteIdent(stmt.table))); err != nil {
			return errInternal("drop table %s: %v", stmt.table, err)
		}
		return nil
	}
	return errInvalidArgument("unsupported DDL kind")
}

func (e *engine) checkTableExists(db *sql.DB, table string, wantMissing bool) error {
	row := db.QueryRow("SELECT name FROM sqlite_master WHERE type='table' AND name=?", strings.ToLower(table))
	var name string
	err := row.Scan(&name)
	exists := err == nil
	if wantMissing && exists {
		return errAlreadyExists("Table already exists: %s", table)
	}
	if !wantMissing && !exists {
		return errNotFound("Table not found: %s", table)
	}
	return nil
}

// dropDatabase removes a database and its DDL log. An unknown database is
// NotFound, matching the real service.
func (e *engine) dropDatabase(database string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	db, ok := e.dbs[database]
	if !ok {
		return errNotFound("Database not found: %s", database)
	}
	_ = db.Close()
	delete(e.dbs, database)
	delete(e.ddls, database)
	return nil
}

// recordDDL appends a successful DDL statement to the database's log.
func (e *engine) recordDDL(database, stmt string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.ddls[database] = append(e.ddls[database], stmt)
}

// ddlLog returns the recorded DDL statements for a database.
func (e *engine) ddlLog(database string) []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]string, len(e.ddls[database]))
	copy(out, e.ddls[database])
	return out
}

// ---------------------------------------------------------------------------
// Read-only console accessors
// ---------------------------------------------------------------------------

// dbInfo is the console projection of one database.
type dbInfo struct {
	name          string
	tables        int
	ddlStatements int
}

// consoleTable is one table with its row count for the console.
type consoleTable struct {
	name string
	rows int
}

// dbIfPresent returns the handle only when the path is already in dbs.
// Console callers must use this (or hasDatabase) instead of dbFor, which
// auto-creates on lookup and would turn a 404 decision into a create.
func (e *engine) dbIfPresent(database string) (*sql.DB, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	db, ok := e.dbs[database]
	return db, ok
}

// listDatabases snapshots paths, handles, and DDL counts under the lock,
// then counts tables on each handle outside it.
func (e *engine) listDatabases() []dbInfo {
	e.mu.Lock()
	paths := make([]string, 0, len(e.dbs))
	handles := make(map[string]*sql.DB, len(e.dbs))
	ddlCounts := make(map[string]int, len(e.dbs))
	for path, db := range e.dbs {
		paths = append(paths, path)
		handles[path] = db
		ddlCounts[path] = len(e.ddls[path])
	}
	e.mu.Unlock()
	sort.Strings(paths)
	out := make([]dbInfo, 0, len(paths))
	for _, path := range paths {
		out = append(out, dbInfo{
			name:          path,
			tables:        countTables(handles[path]),
			ddlStatements: ddlCounts[path],
		})
	}
	return out
}

// countTables runs one COUNT over sqlite_master outside the engine lock.
func countTables(db *sql.DB) int {
	if db == nil {
		return 0
	}
	var n int
	q := "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'"
	if err := db.QueryRow(q).Scan(&n); err != nil {
		return 0
	}
	return n
}

// tables returns each user table with its row count, sorted by name. The
// caller checks existence first; unknown databases return nil.
func (e *engine) tables(database string) []consoleTable {
	db, ok := e.dbIfPresent(database)
	if !ok {
		return nil
	}
	rows, err := db.Query("SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'")
	if err != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]consoleTable, 0, len(names))
	for _, name := range names {
		var n int
		_ = db.QueryRow(fmt.Sprintf("SELECT COUNT(*) FROM %s", quoteIdent(name))).Scan(&n)
		out = append(out, consoleTable{name: name, rows: n})
	}
	return out
}

// ---------------------------------------------------------------------------
// Snapshot / restore
// ---------------------------------------------------------------------------

// snapshotDatabase returns a one-shot SQL dump of the user tables in database:
// the CREATE TABLE statements from sqlite_master followed by row-wise INSERT
// statements in stable rowid order, with values quoted for SQLite. Pure
// function of current state; safe to call while the Service lock is held.
func (e *engine) snapshotDatabase(database string) (string, error) {
	db, ok := e.dbIfPresent(database)
	if !ok {
		return "", errNotFound("Database not found: %s", database)
	}
	tables, err := e.userTableNames(db)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, table := range tables {
		create, err := e.storedCreateTable(db, table)
		if err != nil {
			return "", err
		}
		b.WriteString(create)
		b.WriteString(";\n")
		cols, err := e.columnNames(db, table)
		if err != nil {
			return "", err
		}
		rows, err := db.Query(fmt.Sprintf("SELECT * FROM %s ORDER BY rowid", quoteIdent(table)))
		if err != nil {
			return "", errInternal("snapshot %s: %v", table, err)
		}
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				_ = rows.Close()
				return "", errInternal("snapshot %s: %v", table, err)
			}
			_, _ = fmt.Fprintf(&b, "INSERT INTO %s (%s) VALUES (%s);\n",
				quoteIdent(table), strings.Join(quotedIdents(cols), ", "), quoteDumpValues(vals))
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return "", errInternal("snapshot %s: %v", table, err)
		}
		_ = rows.Close()
	}
	return b.String(), nil
}

// restoreSnapshot executes the dump produced by snapshotDatabase against a
// fresh database. Row order is preserved because dumps are emitted in rowid
// order; the whole restore runs in one transaction.
func (e *engine) restoreSnapshot(database, snapshot string) error {
	db, ok := e.dbIfPresent(database)
	if !ok {
		return errNotFound("Database not found: %s", database)
	}
	tx, err := db.Begin()
	if err != nil {
		return errInternal("restore %s: %v", database, err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, stmt := range splitDump(snapshot) {
		if strings.TrimSpace(stmt) == "" {
			continue
		}
		if _, err := tx.Exec(stmt); err != nil {
			return errInternal("restore %s: %v", database, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return errInternal("restore %s: %v", database, err)
	}
	return nil
}

func (e *engine) userTableNames(db *sql.DB) ([]string, error) {
	rows, err := db.Query("SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name")
	if err != nil {
		return nil, errInternal("snapshot: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, errInternal("snapshot: %v", err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		return nil, errInternal("snapshot: %v", err)
	}
	return names, nil
}

func (e *engine) storedCreateTable(db *sql.DB, table string) (string, error) {
	var create string
	err := db.QueryRow("SELECT sql FROM sqlite_master WHERE type='table' AND name=?", table).Scan(&create)
	if err != nil {
		return "", errInternal("snapshot: %v", err)
	}
	return create, nil
}

func (e *engine) columnNames(db *sql.DB, table string) ([]string, error) {
	rows, err := db.Query(fmt.Sprintf("PRAGMA table_info(%s)", quoteIdent(table)))
	if err != nil {
		return nil, errInternal("snapshot: %v", err)
	}
	defer func() { _ = rows.Close() }()
	type col struct {
		cid  int
		name string
	}
	var cols []col
	for rows.Next() {
		var cid, notNull, pk int
		var name, typ string
		var dflt any
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			return nil, errInternal("snapshot: %v", err)
		}
		cols = append(cols, col{cid, name})
	}
	if err := rows.Err(); err != nil {
		return nil, errInternal("snapshot: %v", err)
	}
	sort.Slice(cols, func(i, j int) bool { return cols[i].cid < cols[j].cid })
	out := make([]string, 0, len(cols))
	for _, c := range cols {
		out = append(out, c.name)
	}
	return out, nil
}

// splitDump splits a snapshot dump into statements on top-level semicolons,
// honoring single- and double-quoted regions.
func splitDump(dump string) []string {
	var stmts []string
	var cur strings.Builder
	inSingle, inDouble := false, false
	for i := 0; i < len(dump); i++ {
		c := dump[i]
		if inSingle {
			cur.WriteByte(c)
			if c == '\'' {
				if i+1 < len(dump) && dump[i+1] == '\'' {
					cur.WriteByte(dump[i+1])
					i++
					continue
				}
				inSingle = false
			}
			continue
		}
		if inDouble {
			cur.WriteByte(c)
			if c == '"' {
				inDouble = false
			}
			continue
		}
		switch c {
		case '\'':
			inSingle = true
			cur.WriteByte(c)
		case '"':
			inDouble = true
			cur.WriteByte(c)
		case ';':
			if strings.TrimSpace(cur.String()) != "" {
				stmts = append(stmts, cur.String())
			}
			cur.Reset()
		default:
			cur.WriteByte(c)
		}
	}
	if strings.TrimSpace(cur.String()) != "" {
		stmts = append(stmts, cur.String())
	}
	return stmts
}

// quoteDumpValues renders one row's values as a comma-separated SQLite literal list.
func quoteDumpValues(vals []any) string {
	parts := make([]string, 0, len(vals))
	for _, v := range vals {
		parts = append(parts, quoteDumpValue(v))
	}
	return strings.Join(parts, ", ")
}

func quoteDumpValue(v any) string {
	switch v := v.(type) {
	case nil:
		return "NULL"
	case int64:
		return strconv.FormatInt(v, 10)
	case int:
		return strconv.Itoa(v)
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			// SQLite stores no NaN/Infinity reals; keep the text form the data
			// path emits for them instead of corrupting the value.
			return quoteDumpString(strconv.FormatFloat(v, 'g', -1, 64))
		}
		return strconv.FormatFloat(v, 'g', -1, 64)
	case string:
		return quoteDumpString(v)
	case []byte:
		return "x'" + hex.EncodeToString(v) + "'"
	case bool:
		if v {
			return "1"
		}
		return "0"
	default:
		return quoteDumpString(fmt.Sprintf("%v", v))
	}
}

func quoteDumpString(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}
