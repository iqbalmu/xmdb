package tui

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/iqbalmu/xmdb/internal/providers"
	"github.com/iqbalmu/xmdb/internal/state"
)

type docCollectionInfo struct {
	Name  string `json:"name"`
	Count int64  `json:"count"`
}

type numberKind uint8

const (
	numberNone numberKind = iota
	numberInt
	numberFloat
	numberDecimal
)

// gridColumn is the metadata the data grid and the row editor need for one
// column of a SQL table.
type gridColumn struct {
	name          string
	dataType      string // declared type as the engine reports it
	nullable      bool
	defVal        string // DEFAULT expression, "" when the column has none
	serverDefault bool   // the column has a DEFAULT, including expression defaults
	key           string // "PK", "PK,FK", "FK", "UNI", "IDX" or ""
	unique        bool
	autoVal       bool // serial, identity or auto_increment: the database fills it
	generated     bool // computed by the database, never written
	binary        bool
	json          bool
	boolean       bool
	number        numberKind
}

type tableDetail struct {
	tableName  string
	kind       providers.EngineKind
	schemaCols []string
	schemaRows [][]string
	rawText    string
	totalRows  int64
	page       int
	pageSize   int
	filter     string
	sortCol    string
	sortDesc   bool

	// SQL data grid. rows keeps the driver's typed values (nil is SQL NULL) so
	// writes can address a row with the exact values that were read; cells is
	// the plain display text built from them.
	cols      []gridColumn
	rows      [][]any
	cells     [][]string
	colWidths []int
	keyCols   []int // PK, else unique columns; nil when the table has no key
	isView    bool
	readonly  string // reason the rows cannot be written, "" when they can
	loadTime  time.Duration
}

type tableColumnInfo struct {
	name     string
	dataType string
	nullable bool
	key      string // "PK", "FK", "PK,FK", "UNI", or ""
	unique   bool
	defVal   string
}

type tableRelation struct {
	fromTable  string
	fromCol    string
	toTable    string
	toCol      string
	isOneToOne bool
}

type tableOverview struct {
	name    string
	columns []tableColumnInfo
}

type tableSchemaGraph struct {
	tables    []tableOverview
	byName    map[string]*tableOverview
	relations []tableRelation
}

type sqlQueryResult struct {
	query     string
	cols      []string
	rows      [][]string
	affected  int64
	isSelect  bool
	rawOutput string
	duration  time.Duration
}

func openDBConn(dbState *state.Database) (providers.SQLProvider, *sql.DB, error) {
	prov, err := providers.For(dbState.Provider)
	if err != nil {
		return nil, nil, err
	}
	sqlProv, ok := providers.AsSQL(prov)
	if !ok {
		return nil, nil, fmt.Errorf("provider '%s' does not support SQL connections", dbState.Provider)
	}
	conn, err := sqlProv.Connect(&providers.DBConfig{
		Host:         "127.0.0.1",
		Port:         dbState.Port,
		RootPassword: dbState.RootPassword,
		DatabaseName: dbState.DatabaseName,
	})
	if err != nil {
		return nil, nil, err
	}
	return sqlProv, conn, nil
}

func fetchMongoCollections(ctx context.Context, _ string, dbState *state.Database, _ providers.DocumentProvider) ([]docCollectionInfo, error) {
	return fetchMongoCollectionsDirect(ctx, dbState)
}

func executeQuickQuery(ctx context.Context, runtimeMode string, dbState *state.Database, query string) (*sqlQueryResult, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, fmt.Errorf("empty query")
	}

	prov, err := providers.For(dbState.Provider)
	if err != nil {
		return nil, err
	}
	adminCfg := &providers.DBConfig{
		Host:         "127.0.0.1",
		Port:         dbState.Port,
		RootPassword: dbState.RootPassword,
		DatabaseName: dbState.DatabaseName,
	}

	if kvProv, ok := providers.AsKV(prov); ok {
		out, dur, err := kvProv.ExecKV(ctx, adminCfg, q)
		if err != nil {
			return nil, err
		}
		return &sqlQueryResult{
			query:     q,
			rawOutput: out,
			duration:  dur,
		}, nil
	}

	if _, ok := providers.AsDocument(prov); ok {
		start := time.Now()
		text, err := evalMongoQueryDirect(ctx, dbState, q)
		dur := time.Since(start)
		if err != nil {
			return nil, err
		}
		if text == "" {
			text = "(ok)"
		}
		return &sqlQueryResult{
			query:     q,
			rawOutput: text,
			duration:  dur,
		}, nil
	}

	return executeQuickSQL(ctx, dbState, q)
}

func executeQuickSQL(ctx context.Context, dbState *state.Database, query string) (*sqlQueryResult, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, fmt.Errorf("empty query")
	}

	_, conn, err := openDBConn(dbState)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	upper := strings.ToUpper(q)
	isSelect := strings.HasPrefix(upper, "SELECT") ||
		strings.HasPrefix(upper, "SHOW") ||
		strings.HasPrefix(upper, "DESCRIBE") ||
		strings.HasPrefix(upper, "DESC ") ||
		strings.HasPrefix(upper, "EXPLAIN") ||
		strings.HasPrefix(upper, "WITH")

	res := &sqlQueryResult{
		query:    q,
		isSelect: isSelect,
	}
	start := time.Now()

	if isSelect {
		rows, err := conn.QueryContext(ctx, q)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		res.cols, res.rows, err = scanAllRows(rows, 200)
		if err != nil {
			return nil, err
		}
		res.duration = time.Since(start)
		return res, nil
	}

	execRes, err := conn.ExecContext(ctx, q)
	if err != nil {
		return nil, err
	}
	affected, _ := execRes.RowsAffected()
	res.affected = affected
	res.duration = time.Since(start)
	return res, nil
}

func scanAllRows(rows *sql.Rows, maxRows int) ([]string, [][]string, error) {
	cols, err := rows.Columns()
	if err != nil {
		return nil, nil, err
	}
	var out [][]string
	for rows.Next() {
		if maxRows > 0 && len(out) >= maxRows {
			break
		}
		vals := make([]sql.RawBytes, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, nil, err
		}
		row := make([]string, len(cols))
		for i, v := range vals {
			if v == nil {
				row[i] = "NULL"
			} else {
				s := strings.ReplaceAll(string(v), "\n", " ")
				s = strings.ReplaceAll(s, "\r", "")
				row[i] = s
			}
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return cols, out, nil
}

func formatCompactTable(cols []string, rows [][]string, maxWidth int) string {
	out, _ := formatCompactTableWithOffset(cols, rows, maxWidth, 0)
	return out
}

func formatCompactTableWithOffset(cols []string, rows [][]string, maxWidth, xOffset int) (string, int) {
	if len(cols) == 0 {
		return styleMutedText.Render("(no columns)"), 0
	}
	widths := make([]int, len(cols))
	for i, c := range cols {
		widths[i] = lipgloss.Width(c)
	}
	for _, r := range rows {
		for i := range cols {
			if i < len(r) {
				if w := lipgloss.Width(r[i]); w > widths[i] {
					widths[i] = w
				}
			}
		}
	}
	const maxColW = 28
	for i := range widths {
		if widths[i] > maxColW {
			widths[i] = maxColW
		}
		if widths[i] < 3 {
			widths[i] = 3
		}
	}

	renderRow := func(cells []string) string {
		parts := make([]string, len(cols))
		for i := range cols {
			val := ""
			if i < len(cells) {
				val = cells[i]
			}
			if lipgloss.Width(val) > widths[i] {
				val = ansi.Truncate(val, widths[i]-1, "…")
			}
			pad := widths[i] - lipgloss.Width(val)
			if val == "NULL" {
				val = styleNullValue.Render(val)
			}
			if pad > 0 {
				val += strings.Repeat(" ", pad)
			}
			parts[i] = val
		}
		return strings.Join(parts, " │ ")
	}

	sliceLine := func(line string) string {
		if maxWidth <= 0 {
			return line
		}
		total := lipgloss.Width(line)
		if xOffset <= 0 && total <= maxWidth {
			return line
		}
		start := max(0, xOffset)
		if start >= total {
			return ""
		}
		end := start + maxWidth
		sliced := ansi.Cut(line, start, end)
		if end < total && maxWidth > 1 {
			sliced = ansi.Cut(line, start, end-1) + "…"
		}
		return sliced
	}

	headerLine := renderRow(cols)
	totalWidth := lipgloss.Width(headerLine)

	var b strings.Builder
	b.WriteString(lipgloss.NewStyle().Bold(true).Foreground(colorPrimary).Render(sliceLine(headerLine)) + "\n")

	sepParts := make([]string, len(cols))
	for i, w := range widths {
		sepParts[i] = strings.Repeat("─", w)
	}
	sep := strings.Join(sepParts, "─┼─")
	b.WriteString(styleMutedText.Render(sliceLine(sep)) + "\n")

	if len(rows) == 0 {
		b.WriteString(styleMutedText.Render("(0 rows)") + "\n")
		return b.String(), totalWidth
	}
	for _, r := range rows {
		b.WriteString(sliceLine(renderRow(r)) + "\n")
	}
	return b.String(), totalWidth
}
