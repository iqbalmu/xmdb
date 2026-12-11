package tui

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/iqbalmu/xmdb/internal/providers"
	"github.com/iqbalmu/xmdb/internal/state"
)

// gridDialect carries the per-engine quoting the grid and the row writes need.
type gridDialect struct {
	provider string
}

func gridDialectFor(provider string) gridDialect {
	return gridDialect{provider: provider}
}

func (d gridDialect) isClickHouse() bool {
	return d.provider == "clickhouse"
}

func (d gridDialect) ident(name string) string {
	switch {
	case providers.IsMySQLFamily(d.provider):
		return providers.QuoteIdentMySQL(name)
	case d.isClickHouse():
		return providers.QuoteIdentClickHouse(name)
	default:
		return providers.QuoteIdentPG(name)
	}
}

func (d gridDialect) table(name string) string {
	switch {
	case providers.IsMySQLFamily(d.provider):
		return providers.QuoteIdentMySQL(name)
	case d.isClickHouse():
		return providers.QuoteIdentClickHouse(name)
	default:
		return providers.QuoteTablePG(name)
	}
}

func (d gridDialect) placeholder(n int) string {
	if d.provider == "postgres" {
		return "$" + strconv.Itoa(n)
	}
	return "?"
}

// numberText is an integer too large for int64. It is bound as text and the
// server parses it.
type numberText string

// literal renders a typed value as SQL text, for the statement preview and
// for ClickHouse, whose driver interpolates arguments client side. The second
// result is false for value types this does not know; those stay bound.
func (d gridDialect) literal(v any) (string, bool) {
	switch x := v.(type) {
	case nil:
		return "NULL", true
	case bool:
		return strconv.FormatBool(x), true
	case []byte:
		switch {
		case d.isClickHouse():
			return d.quote(string(x)), true
		case providers.IsMySQLFamily(d.provider):
			return "X'" + hex.EncodeToString(x) + "'", true
		default:
			return "'\\x" + hex.EncodeToString(x) + "'::bytea", true
		}
	case string:
		return d.quote(x), true
	case numberText:
		return string(x), true
	case time.Time:
		return d.timeLiteral(x), true
	case float64:
		return d.floatLiteral(x, 64), true
	case float32:
		return d.floatLiteral(float64(x), 32), true
	}
	if s, ok := formatNumber(v); ok {
		return s, true
	}
	return "", false
}

func (d gridDialect) floatLiteral(f float64, bits int) string {
	switch {
	case math.IsNaN(f):
		if d.isClickHouse() {
			return "nan"
		}
		return "'NaN'"
	case math.IsInf(f, 1):
		if d.isClickHouse() {
			return "inf"
		}
		return "'Infinity'"
	case math.IsInf(f, -1):
		if d.isClickHouse() {
			return "-inf"
		}
		return "'-Infinity'"
	}
	return strconv.FormatFloat(f, 'g', -1, bits)
}

func (d gridDialect) timeLiteral(t time.Time) string {
	switch {
	case d.isClickHouse():
		// full precision, in the zone the value was read
		return fmt.Sprintf("toDateTime64('%s', 9, '%s')", t.Format("2006-01-02 15:04:05.000000000"), t.Format("-07:00"))
	case providers.IsMySQLFamily(d.provider):
		return d.quote(t.Format("2006-01-02 15:04:05.999999"))
	default:
		return d.quote(t.Format(time.RFC3339Nano))
	}
}

func (d gridDialect) quote(s string) string {
	switch {
	case d.isClickHouse():
		// ClickHouse reads backslashes in string literals, and a raw NUL or
		// line break must not reach the query text.
		var b strings.Builder
		b.WriteByte('\'')
		for i := 0; i < len(s); i++ {
			c := s[i]
			switch c {
			case '\\':
				b.WriteString(`\\`)
			case '\'':
				b.WriteString(`\'`)
			case '\n':
				b.WriteString(`\n`)
			case '\r':
				b.WriteString(`\r`)
			case '\t':
				b.WriteString(`\t`)
			case 0:
				b.WriteString(`\0`)
			default:
				if c < 0x20 || c == 0x7f {
					fmt.Fprintf(&b, `\x%02x`, c)
				} else {
					b.WriteByte(c)
				}
			}
		}
		b.WriteByte('\'')
		return b.String()
	case providers.IsMySQLFamily(d.provider):
		return providers.QuoteLiteralMySQL(s)
	default:
		return providers.QuoteLiteralPG(s)
	}
}

// sqlEmitter writes a statement. Values go out as bound parameters, or as
// literals when the statement is meant to be read (preview, copy as SQL) or
// when the driver binds client side (ClickHouse).
type sqlEmitter struct {
	dialect gridDialect
	inline  bool // write literals instead of parameters
	visible bool // inline, for the screen: a break or tab inside a string is a symbol
	buf     strings.Builder
	args    []any
}

func (e *sqlEmitter) raw(s string) {
	e.buf.WriteString(s)
}

func (e *sqlEmitter) value(v any) {
	lit, ok := e.dialect.literal(v)
	if !ok || (!e.inline && !e.dialect.isClickHouse()) {
		e.args = append(e.args, v)
		e.buf.WriteString(e.dialect.placeholder(len(e.args)))
		return
	}
	if s, isText := v.(string); e.visible && isText {
		// every engine is shown alike, and a line break does not split the statement
		lit = "'" + sanitizeDisplay(strings.ReplaceAll(s, "'", "''")) + "'"
	}
	e.buf.WriteString(lit)
}

// keyCondition writes the WHERE that addresses one row. A key column is
// compared with "="; a table without a key matches every column, NULL-safe.
// ClickHouse has no NULL-safe comparison outside JOIN ON, so a NULL column
// is matched with IS NULL and the rest with "=".
func (e *sqlEmitter) keyCondition(cols []gridColumn, key []int, all bool, old []any) {
	e.raw("\nWHERE ")
	for n, j := range key {
		if n > 0 {
			e.raw(" AND ")
		}
		e.raw(e.dialect.ident(cols[j].name))
		if all && old[j] == nil {
			e.raw(" IS NULL")
			continue
		}
		switch {
		case !all, e.dialect.isClickHouse():
			e.raw(" = ")
		case providers.IsMySQLFamily(e.dialect.provider):
			e.raw(" <=> ")
		default:
			e.raw(" IS NOT DISTINCT FROM ")
		}
		e.value(old[j])
	}
}

func (e *sqlEmitter) nameList(names []string) {
	for n, name := range names {
		if n > 0 {
			e.raw(", ")
		}
		e.raw(e.dialect.ident(name))
	}
}

// rowStatement is a built write: the SQL to run and the condition that
// addresses the row, so the result can be checked against it.
type rowStatement struct {
	op           string // "update", "insert" or "delete"
	sql          string
	args         []any
	preview      string // the same statement with literals instead of parameters
	display      string // preview for the screen, with breaks and tabs inside strings as symbols
	matchSQL     string // counts the rows the statement addresses
	matchArgs    []any
	countFirst   bool // the engine reports no affected rows: the match count is the result
	noopPossible bool // the engine reports changed rows, so 0 can mean "already equal"
}

// rowChange is one column written with a value (nil is SQL NULL).
type rowChange struct {
	col int // index into the column list
	val any
}

func allColumns(n int) []int {
	all := make([]int, n)
	for i := range all {
		all[i] = i
	}
	return all
}

func (st *rowStatement) withMatch(d gridDialect, table string, cols []gridColumn, key []int, all bool, old []any) {
	e := &sqlEmitter{dialect: d}
	e.raw("SELECT COUNT(*) FROM " + d.table(table))
	e.keyCondition(cols, key, all, old)
	st.matchSQL, st.matchArgs = e.buf.String(), e.args
}

// emit builds a statement three times: with parameters for execution, with
// literals to copy, and for the screen. The copies cannot drift from what runs.
func emit(d gridDialect, write func(e *sqlEmitter)) (string, []any, string, string) {
	run := &sqlEmitter{dialect: d}
	write(run)
	show := &sqlEmitter{dialect: d, inline: true}
	write(show)
	screen := &sqlEmitter{dialect: d, inline: true, visible: true}
	write(screen)
	return run.buf.String(), run.args, show.buf.String(), screen.buf.String()
}

func buildRowUpdate(provider, table string, cols []gridColumn, key []int, all bool, old []any, changes []rowChange) rowStatement {
	d := gridDialectFor(provider)
	st := rowStatement{op: "update", noopPossible: providers.IsMySQLFamily(provider)}
	st.sql, st.args, st.preview, st.display = emit(d, func(e *sqlEmitter) {
		if d.isClickHouse() {
			// a synchronous mutation: the grid is truthful again when this returns
			e.raw("ALTER TABLE " + d.table(table) + "\nUPDATE ")
		} else {
			e.raw("UPDATE " + d.table(table) + "\nSET ")
		}
		for n, c := range changes {
			if n > 0 {
				e.raw(", ")
			}
			e.raw(d.ident(cols[c.col].name) + " = ")
			e.value(c.val)
		}
		e.keyCondition(cols, key, all, old)
		if d.isClickHouse() {
			e.raw("\nSETTINGS mutations_sync = 2")
		}
	})
	st.withMatch(d, table, cols, key, all, old)
	st.countFirst = d.isClickHouse()
	return st
}

func buildRowInsert(provider, table string, cols []gridColumn, changes []rowChange) rowStatement {
	d := gridDialectFor(provider)
	st := rowStatement{op: "insert"}
	st.sql, st.args, st.preview, st.display = emit(d, func(e *sqlEmitter) {
		e.raw("INSERT INTO " + d.table(table))
		switch {
		case len(changes) == 0 && d.isClickHouse():
			// ClickHouse has no DEFAULT VALUES form: name the column most
			// likely to take a default and let it apply.
			e.raw(" (" + d.ident(defaultableColumn(cols).name) + ")\nVALUES (DEFAULT)")
		case len(changes) == 0:
			if d.provider == "postgres" {
				e.raw(" DEFAULT VALUES")
			} else {
				e.raw(" () VALUES ()")
			}
		default:
			names := make([]string, len(changes))
			for n, c := range changes {
				names[n] = cols[c.col].name
			}
			e.raw(" (")
			e.nameList(names)
			e.raw(")\nVALUES (")
			for n, c := range changes {
				if n > 0 {
					e.raw(", ")
				}
				e.value(c.val)
			}
			e.raw(")")
		}
	})
	return st
}

// defaultableColumn picks the writable column most likely to take a DEFAULT.
func defaultableColumn(cols []gridColumn) gridColumn {
	best := gridColumn{}
	for _, col := range cols {
		if col.generated {
			continue
		}
		if col.serverDefault || col.autoVal {
			return col
		}
		if best.name == "" || (col.nullable && !best.nullable) {
			best = col
		}
	}
	return best
}

func buildRowDelete(provider, table string, cols []gridColumn, key []int, all bool, old []any) rowStatement {
	d := gridDialectFor(provider)
	st := rowStatement{op: "delete"}
	st.sql, st.args, st.preview, st.display = emit(d, func(e *sqlEmitter) {
		e.raw("DELETE FROM " + d.table(table))
		e.keyCondition(cols, key, all, old)
		if d.isClickHouse() {
			e.raw("\nSETTINGS lightweight_deletes_sync = 2")
		}
	})
	st.withMatch(d, table, cols, key, all, old)
	st.countFirst = d.isClickHouse()
	return st
}

// rowWriteResult says what a write did to the table.
type rowWriteResult struct {
	op       string
	affected int64 // rows the statement changed
	matched  int64 // rows the key addressed before the statement ran
	noop     bool  // update matched a row that already held every value
	missing  bool  // the row changed or vanished since it was loaded
}

// execRowStatement runs one row write. Update and delete first count the rows
// the key addresses, so a row that was changed or deleted by someone else is
// reported instead of silently skipped.
func execRowStatement(ctx context.Context, dbState *state.Database, st rowStatement) (*rowWriteResult, error) {
	_, conn, err := openDBConn(dbState)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	res := &rowWriteResult{op: st.op}
	if st.op != "insert" {
		if err := conn.QueryRowContext(ctx, st.matchSQL, st.matchArgs...).Scan(&res.matched); err != nil {
			return nil, fmt.Errorf("checking the row: %w", err)
		}
		if res.matched == 0 {
			res.missing = true
			return res, nil
		}
	}

	execRes, err := conn.ExecContext(ctx, st.sql, st.args...)
	if err != nil {
		return nil, err
	}
	affected, _ := execRes.RowsAffected()
	switch {
	case st.op == "insert":
		res.affected = 1
	case st.countFirst:
		res.affected = res.matched
	default:
		res.affected = affected
		if affected == 0 {
			if st.noopPossible {
				res.noop = true
			} else {
				res.missing = true
			}
		}
	}
	return res, nil
}

var (
	integerPattern   = regexp.MustCompile(`^[+-]?[0-9]+$`)
	decimalPattern   = regexp.MustCompile(`^[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]+)?$`)
	binaryHexPattern = regexp.MustCompile(`^(\\x|0x)[0-9a-fA-F]*$`)
)

// bindValue turns field text into the value a statement binds, checking what
// can be checked before the server sees it.
func bindValue(col *gridColumn, text string) (any, error) {
	trimmed := strings.TrimSpace(text)
	switch {
	case col.boolean:
		switch strings.ToLower(trimmed) {
		case "true", "t", "yes", "on", "1":
			return true, nil
		case "false", "f", "no", "off", "0":
			return false, nil
		}
		return nil, fmt.Errorf("%s must be true or false", col.name)

	case col.number == numberInt:
		if !integerPattern.MatchString(trimmed) {
			return nil, fmt.Errorf("%s must be an integer", col.name)
		}
		if n, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
			return n, nil
		}
		return numberText(trimmed), nil

	case col.number == numberFloat:
		f, err := strconv.ParseFloat(trimmed, 64)
		if err != nil {
			return nil, fmt.Errorf("%s must be a number", col.name)
		}
		return f, nil

	case col.number == numberDecimal:
		if !decimalPattern.MatchString(trimmed) {
			return nil, fmt.Errorf("%s must be a decimal number", col.name)
		}
		return trimmed, nil

	case col.binary:
		return decodeBinary(col.name, trimmed)
	}
	return text, nil
}

func decodeBinary(name, text string) ([]byte, error) {
	if binaryHexPattern.MatchString(text) {
		if data, err := hex.DecodeString(strings.TrimPrefix(strings.TrimPrefix(text, `\x`), "0x")); err == nil {
			return data, nil
		}
	}
	for _, encoding := range []*base64.Encoding{
		base64.StdEncoding, base64.URLEncoding,
		base64.RawStdEncoding, base64.RawURLEncoding,
	} {
		if data, err := encoding.DecodeString(text); err == nil {
			return data, nil
		}
	}
	return nil, fmt.Errorf("%s must be base64 (or 0x hex)", name)
}

// orderClause is the ORDER BY the page query uses: the chosen sort, else the
// key so paging stays stable.
func (d *tableDetail) orderClause(dialect gridDialect) string {
	switch {
	case d.sortCol != "":
		dir := "ASC"
		if d.sortDesc {
			dir = "DESC"
		}
		return " ORDER BY " + dialect.ident(d.sortCol) + " " + dir
	case len(d.keyCols) > 0:
		return " ORDER BY " + joinColumnNames(d.cols, d.keyCols, dialect.ident)
	}
	return ""
}

// exportGridRows writes every row that matches the grid's filter and sort to
// a CSV or JSON file, streaming so large tables never sit in memory.
func exportGridRows(ctx context.Context, dbState *state.Database, d *tableDetail, format, outPath string) (int64, string, error) {
	trimmed := strings.TrimSpace(outPath)
	if trimmed == "" {
		return 0, "", fmt.Errorf("output path cannot be empty")
	}
	absPath, err := filepath.Abs(trimmed)
	if err != nil {
		return 0, "", fmt.Errorf("invalid output path: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
		return 0, "", fmt.Errorf("creating output directory: %w", err)
	}
	format = strings.ToLower(format)
	if format != "csv" && format != "json" {
		return 0, "", fmt.Errorf("unsupported export format %q (use csv or json)", format)
	}

	_, conn, err := openDBConn(dbState)
	if err != nil {
		return 0, "", err
	}
	defer conn.Close()

	dialect := gridDialectFor(dbState.Provider)
	query := "SELECT * FROM " + dialect.table(d.tableName)
	if d.filter != "" {
		query += " WHERE " + d.filter
	}
	query += d.orderClause(dialect)

	rows, err := conn.QueryContext(ctx, query)
	if err != nil {
		return 0, "", fmt.Errorf("querying table rows: %w", err)
	}
	defer rows.Close()

	cols, err := resultGridColumns(rows, d.cols, dbState.Provider)
	if err != nil {
		return 0, "", err
	}
	names := make([]string, len(cols))
	for i := range cols {
		names[i] = cols[i].name
	}

	f, err := os.OpenFile(absPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, "", fmt.Errorf("creating %s file: %w", strings.ToUpper(format), err)
	}
	var written int64
	if format == "csv" {
		written, err = writeGridCSV(f, names, cols, rows)
	} else {
		written, err = writeGridJSON(f, cols, rows)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return written, "", err
	}
	return written, absPath, nil
}

func writeGridCSV(f *os.File, names []string, cols []gridColumn, rows *sql.Rows) (int64, error) {
	w := csv.NewWriter(f)
	if err := w.Write(names); err != nil {
		return 0, fmt.Errorf("writing CSV header: %w", err)
	}
	var n int64
	err := scanGridValues(rows, func(row []any) bool {
		line := make([]string, len(cols))
		for i := range cols {
			if i < len(row) {
				line[i] = valueText(&cols[i], row[i])
			}
		}
		n++
		return w.Write(line) == nil
	})
	if err == nil {
		w.Flush()
		err = w.Error()
	}
	if err != nil {
		return n, fmt.Errorf("writing CSV file: %w", err)
	}
	return n, nil
}

func writeGridJSON(f *os.File, cols []gridColumn, rows *sql.Rows) (int64, error) {
	if _, err := f.WriteString("[\n"); err != nil {
		return 0, fmt.Errorf("writing JSON file: %w", err)
	}
	var n int64
	var writeErr error
	err := scanGridValues(rows, func(row []any) bool {
		obj := make(map[string]any, len(cols))
		for i := range cols {
			if i < len(row) {
				obj[cols[i].name] = jsonValue(&cols[i], row[i])
			}
		}
		data, err := json.Marshal(obj)
		if err == nil {
			if n > 0 {
				data = append([]byte(","), data...)
			}
			_, err = f.Write(append(data, '\n'))
			if err == nil {
				n++
			}
		}
		writeErr = err
		return err == nil
	})
	if err == nil {
		err = writeErr
	}
	if _, endErr := f.WriteString("]\n"); err == nil {
		err = endErr
	}
	if err != nil {
		return n, fmt.Errorf("writing JSON file: %w", err)
	}
	return n, nil
}
