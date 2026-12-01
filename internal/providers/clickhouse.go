package providers

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
)

// ClickHouseProvider implements Provider and SQLProvider for ClickHouse.
// It deliberately does not implement SnapshotProvider: the container has no
// command that produces a portable logical backup, so callers get a clear
// "does not support" error instead of a broken backup command.
type ClickHouseProvider struct{}

var (
	_ Provider    = (*ClickHouseProvider)(nil)
	_ SQLProvider = (*ClickHouseProvider)(nil)
)

func NewClickHouseProvider() *ClickHouseProvider {
	return &ClickHouseProvider{}
}

func (p *ClickHouseProvider) Name() string {
	return "clickhouse"
}

func (p *ClickHouseProvider) Kind() EngineKind {
	return EngineSQL
}

func (p *ClickHouseProvider) GetDefaultVersion() string {
	return DefaultClickHouseVersion
}

func (p *ClickHouseProvider) GetDefaultPort() int {
	return DefaultClickHousePort
}

func (p *ClickHouseProvider) GetContainerPort() string {
	return "9000"
}

func (p *ClickHouseProvider) GetImageName(version string) string {
	if version == "" {
		version = DefaultClickHouseVersion
	}
	return fmt.Sprintf("clickhouse/clickhouse-server:%s", version)
}

func (p *ClickHouseProvider) ResolveImage(version, _ string, customImage string) string {
	if img := strings.TrimSpace(customImage); img != "" {
		return img
	}
	return p.GetImageName(version)
}

func (p *ClickHouseProvider) GetVolumePath(_ string) string {
	return "/var/lib/clickhouse"
}

func (p *ClickHouseProvider) GetEnvVars(config *DBConfig) []string {
	return []string{
		fmt.Sprintf("CLICKHOUSE_DB=%s", config.DatabaseName),
		"CLICKHOUSE_USER=default",
		fmt.Sprintf("CLICKHOUSE_PASSWORD=%s", config.RootPassword),
		"CLICKHOUSE_DEFAULT_ACCESS_MANAGEMENT=1",
	}
}

func (p *ClickHouseProvider) GetCommand(_ *DBConfig) []string {
	return nil
}

// GetConnectionString returns a display form of the connection details. The
// URL encoder escapes credentials, so ':' '/' '@' in a password stay safe.
// Actual connections use Connect, which passes options to the driver directly.
func (p *ClickHouseProvider) GetConnectionString(config *DBConfig) string {
	user, password := config.Auth("default")
	u := url.URL{
		Scheme: "clickhouse",
		Host:   net.JoinHostPort(config.Host, strconv.Itoa(config.Port)),
		Path:   "/" + config.DatabaseName,
	}
	u.User = url.UserPassword(user, password)
	return u.String()
}

func (p *ClickHouseProvider) GetEnvMap(config *DBConfig) map[string]string {
	user, password := config.Auth("default")
	host := config.Host
	if host == "" {
		host = "localhost"
	}
	return map[string]string{
		"DATABASE_URL": p.GetConnectionString(config),
		"DB_PROVIDER":  p.Name(),
		"DB_HOST":      host,
		"DB_PORT":      strconv.Itoa(config.Port),
		"DB_NAME":      config.DatabaseName,
		"DB_USER":      user,
		"DB_PASSWORD":  password,
	}
}

// clickHouseOptions builds the native-protocol driver options. Keeping this
// separate from Connect lets tests inspect the exact values passed to the
// driver without needing a running server.
func clickHouseOptions(config *DBConfig) *clickhouse.Options {
	user, password := config.Auth("default")
	return &clickhouse.Options{
		Addr: []string{net.JoinHostPort(config.Host, strconv.Itoa(config.Port))},
		Auth: clickhouse.Auth{
			Database: config.DatabaseName,
			Username: user,
			Password: password,
		},
		DialTimeout: connectTimeoutSeconds * time.Second,
		// Note: clickhouse-go v2 has no multi-statement support over the
		// native protocol, so `xmdb exec` runs one statement per call on
		// ClickHouse (MySQL and PostgreSQL accept scripts).
	}
}

// Connect opens a sql.DB without parsing a textual DSN, so passwords with
// special characters reach the driver unchanged.
func (p *ClickHouseProvider) Connect(config *DBConfig) (*sql.DB, error) {
	return clickhouse.OpenDB(clickHouseOptions(config)), nil
}

func (p *ClickHouseProvider) Ping(ctx context.Context, cfg *DBConfig) error {
	// Readiness talks to the server's default database: the official image's
	// entrypoint expands CLICKHOUSE_DB unquoted ("CREATE DATABASE IF NOT
	// EXISTS $CLICKHOUSE_DB"), so xmdb names with dashes fail there and the
	// app database may not exist yet. Ensure it here — idempotent — so
	// provisioning and later connections can rely on it.
	admin := *cfg
	admin.DatabaseName = ""
	db, err := p.Connect(&admin)
	if err != nil {
		return err
	}
	defer db.Close()

	if name := strings.TrimSpace(cfg.DatabaseName); name != "" {
		if _, err := db.ExecContext(ctx,
			"CREATE DATABASE IF NOT EXISTS "+QuoteIdentClickHouse(name)); err != nil {
			return fmt.Errorf("creating database %s: %w", name, err)
		}
	}
	return db.PingContext(ctx)
}

func (p *ClickHouseProvider) ShellCommand(cfg *DBConfig) []string {
	user, password := cfg.Auth("default")
	return []string{
		"clickhouse-client",
		"--user", user,
		"--password", password,
		"--database", cfg.DatabaseName,
	}
}

func (p *ClickHouseProvider) CreateUser(ctx context.Context, db *sql.DB, username, password, dbName string) error {
	user := QuoteIdentClickHouse(username)
	if _, err := db.ExecContext(ctx, fmt.Sprintf(
		"CREATE USER IF NOT EXISTS %s IDENTIFIED WITH sha256_password BY %s",
		user, QuoteLiteralClickHouse(password),
	)); err != nil {
		return err
	}

	_, err := db.ExecContext(ctx, fmt.Sprintf(
		"GRANT ALL ON %s.* TO %s", QuoteIdentClickHouse(dbName), user,
	))
	return err
}

func (p *ClickHouseProvider) ListTables(ctx context.Context, db *sql.DB, dbName string) ([]string, error) {
	rows, err := db.QueryContext(ctx,
		"SELECT name FROM system.tables WHERE database = "+QuoteLiteralClickHouse(dbName))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tables []string
	for rows.Next() {
		var tableName string
		if err := rows.Scan(&tableName); err != nil {
			continue
		}
		tables = append(tables, tableName)
	}
	return tables, nil
}
