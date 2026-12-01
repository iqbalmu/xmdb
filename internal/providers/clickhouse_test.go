package providers

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"io"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestClickHouseProviderIdentity(t *testing.T) {
	p := NewClickHouseProvider()
	if p.Name() != "clickhouse" {
		t.Errorf("Name() = %q, want clickhouse", p.Name())
	}
	if p.Kind() != EngineSQL {
		t.Errorf("Kind() = %q, want %q", p.Kind(), EngineSQL)
	}
	if got := p.GetDefaultVersion(); got != DefaultClickHouseVersion {
		t.Errorf("GetDefaultVersion() = %q, want %q", got, DefaultClickHouseVersion)
	}
	if got := p.GetDefaultPort(); got != 9000 {
		t.Errorf("GetDefaultPort() = %d, want 9000", got)
	}
	if got := p.GetContainerPort(); got != "9000" {
		t.Errorf("GetContainerPort() = %q, want 9000", got)
	}
	if got := p.GetImageName(""); got != "clickhouse/clickhouse-server:25.3" {
		t.Errorf("default image = %q", got)
	}
	if got := p.GetImageName("24.8"); got != "clickhouse/clickhouse-server:24.8" {
		t.Errorf("versioned image = %q", got)
	}
	if got := p.ResolveImage("24.8", "", "custom/ch:dev"); got != "custom/ch:dev" {
		t.Errorf("custom image = %q", got)
	}
	if got := p.GetVolumePath(""); got != "/var/lib/clickhouse" {
		t.Errorf("volume path = %q", got)
	}
	if versions := KnownVersions("clickhouse"); len(versions) == 0 || versions[0] != DefaultClickHouseVersion {
		t.Errorf("KnownVersions(clickhouse) = %v, want default first", versions)
	}
	if IsMySQLFamily("clickhouse") {
		t.Errorf("clickhouse must not be treated as MySQL-family")
	}

	fromFor, err := For(" CLICKHOUSE ")
	if err != nil || fromFor.Name() != "clickhouse" {
		t.Errorf("For(clickhouse) = %v, err = %v", fromFor, err)
	}
}

func TestClickHouseEnvVarsAndShellCommand(t *testing.T) {
	p := NewClickHouseProvider()
	cfg := &DBConfig{Host: "localhost", Port: 9000, RootPassword: "s3cret", DatabaseName: "app"}

	wantEnv := []string{
		"CLICKHOUSE_DB=app",
		"CLICKHOUSE_USER=default",
		"CLICKHOUSE_PASSWORD=s3cret",
		"CLICKHOUSE_DEFAULT_ACCESS_MANAGEMENT=1",
	}
	if got := p.GetEnvVars(cfg); strings.Join(got, "|") != strings.Join(wantEnv, "|") {
		t.Errorf("GetEnvVars() = %v, want %v", got, wantEnv)
	}
	if cmd := p.GetCommand(cfg); len(cmd) != 0 {
		t.Errorf("GetCommand() = %v, want nil", cmd)
	}

	wantShell := []string{"clickhouse-client", "--user", "default", "--password", "s3cret", "--database", "app"}
	if got := p.ShellCommand(cfg); strings.Join(got, "|") != strings.Join(wantShell, "|") {
		t.Errorf("ShellCommand() = %v, want %v", got, wantShell)
	}

	envMap := p.GetEnvMap(cfg)
	for key, want := range map[string]string{
		"DATABASE_URL": "clickhouse://default:s3cret@localhost:9000/app",
		"DB_PROVIDER":  "clickhouse",
		"DB_HOST":      "localhost",
		"DB_PORT":      "9000",
		"DB_NAME":      "app",
		"DB_USER":      "default",
		"DB_PASSWORD":  "s3cret",
	} {
		if envMap[key] != want {
			t.Errorf("GetEnvMap()[%q] = %q, want %q", key, envMap[key], want)
		}
	}
}

func TestClickHouseConnectionStringEscaping(t *testing.T) {
	p := NewClickHouseProvider()
	cfg := &DBConfig{Host: "localhost", Port: 9000, RootPassword: "rootpw", DatabaseName: "app"}
	if got, want := p.GetConnectionString(cfg), "clickhouse://default:rootpw@localhost:9000/app"; got != want {
		t.Errorf("connection string = %q, want %q", got, want)
	}

	weird := &DBConfig{
		Host: "localhost", Port: 9000, DatabaseName: "app",
		RootPassword: "rootpw", User: "dev@user", UserPassword: "p@ss:wo/rd?#",
	}
	got := p.GetConnectionString(weird)
	if strings.Contains(got, "p@ss:wo/rd?#") || strings.Contains(got, "dev@user@") {
		t.Fatalf("connection string not escaped: %q", got)
	}
	u, err := url.Parse(got)
	if err != nil {
		t.Fatalf("url.Parse(%q): %v", got, err)
	}
	if u.Scheme != "clickhouse" || u.Host != "localhost:9000" || u.Path != "/app" {
		t.Errorf("parsed URL = %+v", u)
	}
	if u.User.Username() != "dev@user" {
		t.Errorf("escaped username = %q", u.User.Username())
	}
	if pass, ok := u.User.Password(); !ok || pass != "p@ss:wo/rd?#" {
		t.Errorf("escaped password = %q, ok = %v", pass, ok)
	}
}

func TestClickHouseCapabilities(t *testing.T) {
	p := NewClickHouseProvider()
	if _, ok := AsSQL(p); !ok {
		t.Errorf("clickhouse must implement SQLProvider")
	}
	if _, ok := AsSnapshot(p); ok {
		t.Errorf("clickhouse must not advertise snapshot support")
	}
	if _, ok := AsKV(p); ok {
		t.Errorf("clickhouse must not implement KVProvider")
	}
	if _, ok := AsDocument(p); ok {
		t.Errorf("clickhouse must not implement DocumentProvider")
	}
	if _, ok := Provider(p).(PostInitProvider); ok {
		t.Errorf("clickhouse must not implement PostInitProvider")
	}
}

func TestClickHouseConnectOptions(t *testing.T) {
	cfg := &DBConfig{Host: "127.0.0.1", Port: 9000, RootPassword: "p@ss:word", DatabaseName: "app"}
	opts := clickHouseOptions(cfg)
	if len(opts.Addr) != 1 || opts.Addr[0] != "127.0.0.1:9000" {
		t.Errorf("Addr = %v, want [127.0.0.1:9000]", opts.Addr)
	}
	if opts.Auth.Username != "default" || opts.Auth.Password != "p@ss:word" || opts.Auth.Database != "app" {
		t.Errorf("Auth = %+v", opts.Auth)
	}
	if opts.DialTimeout != 5*time.Second {
		t.Errorf("DialTimeout = %v, want 5s", opts.DialTimeout)
	}

	ipv6 := clickHouseOptions(&DBConfig{Host: "::1", Port: 9000})
	if len(ipv6.Addr) != 1 || ipv6.Addr[0] != "[::1]:9000" {
		t.Errorf("IPv6 Addr = %v, want [[::1]:9000]", ipv6.Addr)
	}

	cfg.User = "dev_user"
	cfg.UserPassword = "dev pw"
	if opts := clickHouseOptions(cfg); opts.Auth.Username != "dev_user" || opts.Auth.Password != "dev pw" {
		t.Errorf("dedicated user Auth = %+v", opts.Auth)
	}

	db, err := NewClickHouseProvider().Connect(cfg)
	if err != nil || db == nil {
		t.Fatalf("Connect() = %v, err = %v", db, err)
	}
	db.Close()
}

func TestClickHouseQuoting(t *testing.T) {
	idents := []struct{ in, want string }{
		{"users", "`users`"},
		{"my`db", "`my\\`db`"},
		{`back\slash`, "`back\\\\slash`"},
		{"", "``"},
	}
	for _, c := range idents {
		if got := QuoteIdentClickHouse(c.in); got != c.want {
			t.Errorf("QuoteIdentClickHouse(%q) = %q, want %q", c.in, got, c.want)
		}
	}

	literals := []struct{ in, want string }{
		{"plain", "'plain'"},
		{"it's", `'it\'s'`},
		{`back\slash`, `'back\\slash'`},
		{`' \`, `'\' \\'`},
	}
	for _, c := range literals {
		if got := QuoteLiteralClickHouse(c.in); got != c.want {
			t.Errorf("QuoteLiteralClickHouse(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// captureConnector records statements so the ClickHouse SQL can be asserted
// without a running server.
type captureConnector struct{ queries *[]string }

func (c *captureConnector) Connect(context.Context) (driver.Conn, error) {
	return &captureConn{queries: c.queries}, nil
}

func (c *captureConnector) Driver() driver.Driver { return c }

func (c *captureConnector) Open(string) (driver.Conn, error) {
	return &captureConn{queries: c.queries}, nil
}

type captureConn struct{ queries *[]string }

func (c *captureConn) Prepare(string) (driver.Stmt, error) {
	return nil, fmt.Errorf("not implemented")
}
func (c *captureConn) Close() error { return nil }
func (c *captureConn) Begin() (driver.Tx, error) {
	return nil, fmt.Errorf("not implemented")
}
func (c *captureConn) ExecContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Result, error) {
	*c.queries = append(*c.queries, query)
	return driver.RowsAffected(0), nil
}
func (c *captureConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	*c.queries = append(*c.queries, query)
	return &captureRows{}, nil
}

type captureRows struct{ done bool }

func (r *captureRows) Columns() []string { return []string{"name"} }
func (r *captureRows) Close() error      { return nil }
func (r *captureRows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	r.done = true
	dest[0] = "events"
	return nil
}

func TestClickHouseSQL(t *testing.T) {
	var queries []string
	db := sql.OpenDB(&captureConnector{queries: &queries})
	defer db.Close()

	p := NewClickHouseProvider()
	ctx := context.Background()
	if err := p.CreateUser(ctx, db, "dev_user", "s3cret", "app"); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	wantCreate := []string{
		"CREATE USER IF NOT EXISTS `dev_user` IDENTIFIED WITH sha256_password BY 's3cret'",
		"GRANT ALL ON `app`.* TO `dev_user`",
	}
	if strings.Join(queries, "|") != strings.Join(wantCreate, "|") {
		t.Errorf("CreateUser SQL = %v, want %v", queries, wantCreate)
	}

	tables, err := p.ListTables(ctx, db, "app")
	if err != nil {
		t.Fatalf("ListTables: %v", err)
	}
	if len(tables) != 1 || tables[0] != "events" {
		t.Errorf("ListTables = %v, want [events]", tables)
	}
	wantList := "SELECT name FROM system.tables WHERE database = 'app'"
	if queries[2] != wantList {
		t.Errorf("ListTables SQL = %q, want %q", queries[2], wantList)
	}

	if _, err := p.ListTables(ctx, db, "my'db"); err != nil {
		t.Fatalf("ListTables with quote: %v", err)
	}
	wantEscaped := "SELECT name FROM system.tables WHERE database = 'my\\'db'"
	if queries[3] != wantEscaped {
		t.Errorf("escaped ListTables SQL = %q, want %q", queries[3], wantEscaped)
	}
}
