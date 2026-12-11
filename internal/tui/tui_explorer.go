package tui

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/iqbalmu/xmdb/internal/providers"
	"github.com/iqbalmu/xmdb/internal/state"
)

const defaultExplorerPageSize = 50

// tableExplorerOpts controls pagination, filtering, and sorting in the data grid.
type tableExplorerOpts struct {
	Page     int
	PageSize int
	Filter   string
	SortCol  string
	SortDesc bool
}

func (o tableExplorerOpts) normalizedPageSize() int {
	if o.PageSize <= 0 {
		return defaultExplorerPageSize
	}
	return o.PageSize
}

// fetchTableDetailWithOpts loads one page of a table, key or collection.
// graph supplies the key and relation marks when the schema is loaded.
func fetchTableDetailWithOpts(ctx context.Context, dbState *state.Database, tableName string, opts tableExplorerOpts, graph *tableSchemaGraph) (*tableDetail, error) {
	pageSize := opts.normalizedPageSize()
	if opts.Page < 0 {
		opts.Page = 0
	}
	offset := opts.Page * pageSize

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
		kvDetail, err := kvProv.GetKeyDetail(ctx, adminCfg, tableName)
		if err != nil {
			return nil, err
		}
		ttlStr := "no expiry"
		if kvDetail.TTL >= 0 {
			ttlStr = fmt.Sprintf("%ds", kvDetail.TTL)
		} else if kvDetail.TTL == -2 {
			ttlStr = "missing"
		}
		var b strings.Builder
		fmt.Fprintf(&b, "Key:   %s\n", kvDetail.Key)
		fmt.Fprintf(&b, "Type:  %s\n", kvDetail.Type)
		fmt.Fprintf(&b, "TTL:   %s\n", ttlStr)
		fmt.Fprintf(&b, "Size:  %d\n\n", kvDetail.Size)
		b.WriteString("Value:\n")
		b.WriteString(prettyMaybeJSON(kvDetail.Value))
		return &tableDetail{
			tableName: tableName,
			kind:      providers.EngineKV,
			rawText:   b.String(),
		}, nil
	}

	if _, ok := providers.AsDocument(prov); ok {
		total, rawText, err := sampleMongoCollectionDirect(ctx, dbState, tableName, pageSize, offset, opts.Filter)
		if err != nil {
			return nil, err
		}
		return &tableDetail{
			tableName: tableName,
			kind:      providers.EngineDocument,
			page:      opts.Page,
			pageSize:  pageSize,
			filter:    opts.Filter,
			totalRows: total,
			rawText:   rawText,
		}, nil
	}

	return fetchGridPage(ctx, dbState, tableName, opts, pageSize, offset, graph)
}

// fetchGridPage loads one page of a SQL table together with the column
// metadata the grid and the row editor need.
func fetchGridPage(ctx context.Context, dbState *state.Database, tableName string, opts tableExplorerOpts, pageSize, offset int, graph *tableSchemaGraph) (*tableDetail, error) {
	_, conn, err := openDBConn(dbState)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	start := time.Now()
	detail := &tableDetail{
		tableName: tableName,
		kind:      providers.EngineSQL,
		page:      opts.Page,
		pageSize:  pageSize,
		filter:    strings.TrimSpace(opts.Filter),
		sortCol:   opts.SortCol,
		sortDesc:  opts.SortDesc,
	}

	cols, schemaRows, isView, readonly, err := describeGridColumns(ctx, conn, dbState.Provider, dbState.DatabaseName, tableName)
	if err != nil {
		return nil, fmt.Errorf("describing table: %w", err)
	}
	applyKeyFlags(cols, graph, tableName)
	// the structure table leads with the key so it stays visible in a narrow pane
	detail.schemaCols = []string{"Column", "Key", "Type", "Null", "Default"}
	for i, r := range schemaRows {
		if len(r) == 5 && i < len(cols) {
			schemaRows[i] = []string{r[0], cols[i].key, r[1], r[2], r[3]}
		}
	}
	detail.schemaRows = schemaRows
	detail.isView = isView
	detail.readonly = readonly
	detail.cols = cols
	detail.keyCols = rowKeyColumns(cols)

	dialect := gridDialectFor(dbState.Provider)
	whereClause := ""
	if detail.filter != "" {
		whereClause = " WHERE " + detail.filter
	}
	orderClause := detail.orderClause(dialect)

	countQ := "SELECT COUNT(*) FROM " + dialect.table(tableName) + whereClause
	if err := conn.QueryRowContext(ctx, countQ).Scan(&detail.totalRows); err != nil {
		if detail.filter != "" {
			return nil, fmt.Errorf("filter error: %w", err)
		}
	}

	pageQ := fmt.Sprintf("SELECT * FROM %s%s%s LIMIT %d OFFSET %d", dialect.table(tableName), whereClause, orderClause, pageSize, offset)
	pRows, err := conn.QueryContext(ctx, pageQ)
	if err != nil {
		return nil, fmt.Errorf("querying table rows: %w", err)
	}
	resultCols, rows, err := scanGridRows(pRows, cols, dbState.Provider, pageSize)
	pRows.Close()
	if err != nil {
		return nil, err
	}

	detail.cols = resultCols
	detail.rows = rows
	detail.cells, detail.colWidths = buildGridCells(resultCols, rows)
	detail.keyCols = rowKeyColumns(resultCols)
	detail.loadTime = time.Since(start)
	return detail, nil
}

// resultGridColumns lines the described metadata up with the columns a query
// returned.
func resultGridColumns(rows *sql.Rows, described []gridColumn, provider string) ([]gridColumn, error) {
	names, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	types, err := rows.ColumnTypes()
	if err != nil {
		return nil, err
	}
	cols := make([]gridColumn, len(names))
	for i, name := range names {
		cols[i] = gridColumn{name: name}
		if idx := slices.IndexFunc(described, func(c gridColumn) bool { return c.name == name }); idx >= 0 {
			cols[i] = described[idx]
			continue
		}
		// a column the describe query did not list: only its type is known
		if dt := types[i].DatabaseTypeName(); dt != "" {
			traits := typeTraits(provider, dt)
			traits.name = name
			traits.dataType = dt
			cols[i] = traits
		}
	}
	return cols, nil
}

// scanGridRows reads up to maxRows rows with the driver's typed values (nil
// is SQL NULL), so a write can address a row with the values that were read.
func scanGridRows(rows *sql.Rows, described []gridColumn, provider string, maxRows int) ([]gridColumn, [][]any, error) {
	cols, err := resultGridColumns(rows, described, provider)
	if err != nil {
		return nil, nil, err
	}
	var out [][]any
	err = scanGridValues(rows, func(row []any) bool {
		out = append(out, row)
		return maxRows <= 0 || len(out) < maxRows
	})
	return cols, out, err
}

// scanGridValues calls fn with each row of an open result as a freshly
// allocated slice of typed values, until fn returns false or the rows run out.
func scanGridValues(rows *sql.Rows, fn func([]any) bool) error {
	names, err := rows.Columns()
	if err != nil {
		return err
	}
	vals := make([]any, len(names))
	ptrs := make([]any, len(names))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	for rows.Next() {
		for i := range vals {
			vals[i] = nil
		}
		if err := rows.Scan(ptrs...); err != nil {
			return err
		}
		row := make([]any, len(names))
		copy(row, vals)
		if !fn(row) {
			break
		}
	}
	return rows.Err()
}

func describeGridColumns(ctx context.Context, conn *sql.DB, provider, dbName, table string) ([]gridColumn, [][]string, bool, string, error) {
	switch {
	case providers.IsMySQLFamily(provider):
		return describeMySQLColumns(ctx, conn, provider, dbName, table)
	case provider == "clickhouse":
		return describeClickHouseColumns(ctx, conn, dbName, table)
	default:
		return describePostgresColumns(ctx, conn, table)
	}
}

func describePostgresColumns(ctx context.Context, conn *sql.DB, table string) ([]gridColumn, [][]string, bool, string, error) {
	schema, tbl := providers.SplitTablePG(table)
	const columns = `
		SELECT column_name, data_type, is_nullable, COALESCE(column_default, ''), is_identity, is_generated
		FROM information_schema.columns
		WHERE table_schema = $1 AND table_name = $2
		ORDER BY ordinal_position`
	rows, err := conn.QueryContext(ctx, columns, schema, tbl)
	hasGenerated := true
	if err != nil {
		// PostgreSQL 11 and older have no is_generated column.
		rows, err = conn.QueryContext(ctx, `
			SELECT column_name, data_type, is_nullable, COALESCE(column_default, ''), is_identity, ''
			FROM information_schema.columns
			WHERE table_schema = $1 AND table_name = $2
			ORDER BY ordinal_position`, schema, tbl)
		hasGenerated = false
		if err != nil {
			return nil, nil, false, "", err
		}
	}
	defer rows.Close()

	var cols []gridColumn
	var schemaRows [][]string
	for rows.Next() {
		var name, dataType, nullable, defVal, identity, generated string
		if err := rows.Scan(&name, &dataType, &nullable, &defVal, &identity, &generated); err != nil {
			return nil, nil, false, "", err
		}
		col := typeTraits("postgres", dataType)
		col.name = name
		col.dataType = dataType
		col.nullable = strings.EqualFold(nullable, "YES")
		col.defVal = defVal
		col.autoVal = identity == "YES" || strings.Contains(strings.ToLower(defVal), "nextval(")
		col.generated = hasGenerated && generated == "ALWAYS"
		col.serverDefault = defVal != ""
		cols = append(cols, col)
		schemaRows = append(schemaRows, []string{name, dataType, nullable, defVal, ""})
	}
	err = rows.Err()
	return cols, schemaRows, false, "", err
}

func describeMySQLColumns(ctx context.Context, conn *sql.DB, provider, dbName, table string) ([]gridColumn, [][]string, bool, string, error) {
	rows, err := conn.QueryContext(ctx, `
		SELECT column_name, column_type, is_nullable, COALESCE(column_default, ''), column_key, extra
		FROM information_schema.columns
		WHERE table_schema = ? AND table_name = ?
		ORDER BY ordinal_position`, dbName, table)
	if err != nil {
		return nil, nil, false, "", err
	}
	var cols []gridColumn
	var schemaRows [][]string
	for rows.Next() {
		var name, columnType, nullable, defVal, columnKey, extra string
		if err := rows.Scan(&name, &columnType, &nullable, &defVal, &columnKey, &extra); err != nil {
			rows.Close()
			return nil, nil, false, "", err
		}
		col := typeTraits(provider, columnType)
		col.name = name
		col.dataType = columnType
		col.nullable = strings.EqualFold(nullable, "YES")
		col.defVal = defVal
		switch columnKey {
		case "PRI":
			col.key, col.unique = "PK", true
		case "UNI":
			col.key, col.unique = "UNI", true
		case "MUL":
			col.key = "IDX"
		}
		col.autoVal = strings.Contains(extra, "auto_increment")
		col.generated = strings.HasSuffix(extra, "GENERATED") && extra != "DEFAULT_GENERATED"
		// MySQL 8 keeps expression defaults out of column_default and marks them here
		col.serverDefault = defVal != "" || strings.Contains(extra, "DEFAULT_GENERATED")
		cols = append(cols, col)
		schemaRows = append(schemaRows, []string{name, columnType, nullable, defVal, col.key})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, nil, false, "", err
	}
	rows.Close()

	// SHOW TABLES lists views next to base tables.
	var tableType string
	err = conn.QueryRowContext(ctx, `
		SELECT COALESCE(MAX(table_type), '')
		FROM information_schema.tables
		WHERE table_schema = ? AND table_name = ?`, dbName, table).Scan(&tableType)
	if err != nil {
		return nil, nil, false, "", err
	}
	if tableType == "VIEW" {
		return cols, schemaRows, true, "view: read-only", nil
	}
	return cols, schemaRows, false, "", nil
}

func describeClickHouseColumns(ctx context.Context, conn *sql.DB, dbName, table string) ([]gridColumn, [][]string, bool, string, error) {
	dbLit, tblLit := providers.QuoteLiteralClickHouse(dbName), providers.QuoteLiteralClickHouse(table)
	rows, err := conn.QueryContext(ctx, fmt.Sprintf(`
		SELECT name, type, if(startsWith(type,'Nullable('),'YES','NO'),
		       if(default_kind='DEFAULT', default_expression, ''),
		       default_kind, is_in_primary_key
		FROM system.columns
		WHERE database = %s AND table = %s
		ORDER BY position`, dbLit, tblLit))
	if err != nil {
		return nil, nil, false, "", err
	}
	var cols []gridColumn
	var schemaRows [][]string
	for rows.Next() {
		var name, dataType, nullable, defVal, defaultKind string
		var inPK int
		if err := rows.Scan(&name, &dataType, &nullable, &defVal, &defaultKind, &inPK); err != nil {
			rows.Close()
			return nil, nil, false, "", err
		}
		col := typeTraits("clickhouse", dataType)
		col.name = name
		col.dataType = dataType
		col.nullable = nullable == "YES"
		col.defVal = defVal
		if inPK == 1 {
			col.key = "PK"
		}
		col.generated = defaultKind == "MATERIALIZED" || defaultKind == "ALIAS"
		col.serverDefault = defaultKind == "DEFAULT"
		cols = append(cols, col)
		schemaRows = append(schemaRows, []string{name, dataType, nullable, defVal, col.key})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, nil, false, "", err
	}
	rows.Close()

	var engine string
	err = conn.QueryRowContext(ctx, fmt.Sprintf(
		"SELECT engine FROM system.tables WHERE database = %s AND name = %s", dbLit, tblLit)).Scan(&engine)
	if err != nil {
		return nil, nil, false, "", err
	}
	readonly := ""
	switch {
	case strings.HasSuffix(engine, "View"):
		readonly = "view: read-only"
	case !clickHouseWritableEngine(engine):
		readonly = fmt.Sprintf("%s table: read-only", engine)
	}
	return cols, schemaRows, strings.HasSuffix(engine, "View"), readonly, nil
}

// clickHouseWritableEngine reports whether the table engine takes row
// updates (mutations) and lightweight deletes. On 25.3 only the MergeTree
// family does both: Memory refuses DELETE and the Log family refuses mutations.
func clickHouseWritableEngine(engine string) bool {
	return strings.HasSuffix(engine, "MergeTree")
}

// applyKeyFlags copies the key and relation marks of the loaded schema graph
// onto the described columns.
func applyKeyFlags(cols []gridColumn, graph *tableSchemaGraph, table string) {
	if graph == nil {
		return
	}
	overview := graph.byName[table]
	if overview == nil {
		return
	}
	for i := range cols {
		if j := slices.IndexFunc(overview.columns, func(c tableColumnInfo) bool { return c.name == cols[i].name }); j >= 0 {
			cols[i].key = overview.columns[j].key
			cols[i].unique = overview.columns[j].unique
		}
	}
}

func joinColumnNames(cols []gridColumn, idx []int, ident func(string) string) string {
	names := make([]string, 0, len(idx))
	for _, j := range idx {
		names = append(names, ident(cols[j].name))
	}
	return strings.Join(names, ", ")
}

// prettyMaybeJSON formats s as indented JSON if it is a valid JSON object or array.
func prettyMaybeJSON(s string) string {
	trimmed := strings.TrimSpace(s)
	if len(trimmed) < 2 || (trimmed[0] != '{' && trimmed[0] != '[') {
		return s
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, []byte(trimmed), "", "  "); err != nil {
		return s
	}
	return buf.String()
}
