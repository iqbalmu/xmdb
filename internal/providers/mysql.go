package providers

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
)

func init() {
	// The driver logs every protocol hiccup (e.g. each failed readiness poll
	// against a still-initializing server) straight to stderr. The CLI reports
	// its own errors, so drop the chatter.
	mysql.SetLogger(log.New(io.Discard, "", 0))
}

// mysqlFamilyProvider carries everything MySQL and MariaDB share: wire
// protocol, driver, DSN handling, and SQL. The engines differ only in
// naming, defaults, and binary names, which the fields below parameterize.
type mysqlFamilyProvider struct {
	name           string
	imageRepo      string
	defaultVersion string
	defaultPort    int
	envPrefix      string // container env prefix: MYSQL / MARIADB
	clientBin      string // interactive client and restore binary
	dumpBin        string // dump binary
}

// MySQLProvider implements Provider, SQLProvider, and SnapshotProvider for MySQL.
type MySQLProvider struct {
	mysqlFamilyProvider
}

func NewMySQLProvider() *MySQLProvider {
	return &MySQLProvider{mysqlFamilyProvider{
		name:           "mysql",
		imageRepo:      "mysql",
		defaultVersion: DefaultMySQLVersion,
		defaultPort:    DefaultMySQLPort,
		envPrefix:      "MYSQL",
		clientBin:      "mysql",
		dumpBin:        "mysqldump",
	}}
}

// MariaDBProvider implements Provider, SQLProvider, and SnapshotProvider for MariaDB.
type MariaDBProvider struct {
	mysqlFamilyProvider
}

func NewMariaDBProvider() *MariaDBProvider {
	return &MariaDBProvider{mysqlFamilyProvider{
		name:           "mariadb",
		imageRepo:      "mariadb",
		defaultVersion: DefaultMariaDBVersion,
		defaultPort:    DefaultMariaDBPort,
		envPrefix:      "MARIADB",
		clientBin:      "mariadb",
		dumpBin:        "mariadb-dump",
	}}
}

func (m *mysqlFamilyProvider) Name() string              { return m.name }
func (m *mysqlFamilyProvider) Kind() EngineKind          { return EngineSQL }
func (m *mysqlFamilyProvider) GetDefaultVersion() string { return m.defaultVersion }
func (m *mysqlFamilyProvider) GetDefaultPort() int       { return m.defaultPort }
func (m *mysqlFamilyProvider) GetContainerPort() string  { return "3306" }

func (m *mysqlFamilyProvider) GetImageName(version string) string {
	if version == "" {
		version = m.defaultVersion
	}
	return fmt.Sprintf("%s:%s", m.imageRepo, version)
}

func (m *mysqlFamilyProvider) ResolveImage(version, _ string, customImage string) string {
	if img := strings.TrimSpace(customImage); img != "" {
		return img
	}
	return m.GetImageName(version)
}

// GetVolumePath is version-independent across the MySQL family.
func (m *mysqlFamilyProvider) GetVolumePath(_ string) string {
	return "/var/lib/mysql"
}

func (m *mysqlFamilyProvider) GetEnvVars(config *DBConfig) []string {
	return []string{
		fmt.Sprintf("%s_ROOT_PASSWORD=%s", m.envPrefix, config.RootPassword),
		fmt.Sprintf("%s_DATABASE=%s", m.envPrefix, config.DatabaseName),
	}
}

func (m *mysqlFamilyProvider) GetCommand(_ *DBConfig) []string {
	return nil
}

// GetConnectionString returns a display form of the connection details. The
// driver cannot represent passwords containing ':' unambiguously in this
// format; code that actually connects must use Connect instead.
func (m *mysqlFamilyProvider) GetConnectionString(config *DBConfig) string {
	user, password := config.Auth("root")
	return fmt.Sprintf("%s:%s@tcp(%s:%d)/%s?multiStatements=true",
		user, password,
		config.Host,
		config.Port,
		config.DatabaseName,
	)
}

func (m *mysqlFamilyProvider) GetEnvMap(config *DBConfig) map[string]string {
	user, password := config.Auth("root")
	host := config.Host
	if host == "" {
		host = "localhost"
	}
	return map[string]string{
		"DATABASE_URL": m.GetConnectionString(config),
		"DB_PROVIDER":  m.Name(),
		"DB_HOST":      host,
		"DB_PORT":      strconv.Itoa(config.Port),
		"DB_NAME":      config.DatabaseName,
		"DB_USER":      user,
		"DB_PASSWORD":  password,
	}
}

// Connect opens a sql.DB without going through the textual DSN, so passwords
// with special characters cannot break the parse.
func (m *mysqlFamilyProvider) Connect(config *DBConfig) (*sql.DB, error) {
	user, password := config.Auth("root")

	dsnCfg := mysql.NewConfig()
	dsnCfg.User = user
	dsnCfg.Passwd = password
	dsnCfg.Net = "tcp"
	dsnCfg.Addr = net.JoinHostPort(config.Host, strconv.Itoa(config.Port))
	dsnCfg.DBName = config.DatabaseName
	dsnCfg.AllowNativePasswords = true
	dsnCfg.MultiStatements = true
	dsnCfg.Timeout = 5 * time.Second // dial timeout only; queries stay unbounded

	connector, err := mysql.NewConnector(dsnCfg)
	if err != nil {
		return nil, err
	}
	return sql.OpenDB(connector), nil
}

func (m *mysqlFamilyProvider) Ping(ctx context.Context, cfg *DBConfig) error {
	db, err := m.Connect(cfg)
	if err != nil {
		return err
	}
	defer db.Close()
	return db.PingContext(ctx)
}

func (m *mysqlFamilyProvider) ShellCommand(cfg *DBConfig) []string {
	return []string{m.clientBin, "-uroot", "-p" + cfg.RootPassword, cfg.DatabaseName}
}

func (m *mysqlFamilyProvider) BackupCommand(cfg *DBConfig) []string {
	return []string{
		m.dumpBin,
		"-u", "root",
		fmt.Sprintf("-p%s", cfg.RootPassword),
		cfg.DatabaseName,
	}
}

func (m *mysqlFamilyProvider) RestoreCommand(cfg *DBConfig) []string {
	return []string{
		m.clientBin,
		"-u", "root",
		fmt.Sprintf("-p%s", cfg.RootPassword),
		cfg.DatabaseName,
	}
}

func (m *mysqlFamilyProvider) SnapshotDumpCommand(cfg *DBConfig) ([]string, string) {
	return []string{
		m.dumpBin,
		"-u", "root",
		fmt.Sprintf("-p%s", cfg.RootPassword),
		"--single-transaction",
		"--routines",
		"--triggers",
		"--add-drop-table",
		cfg.DatabaseName,
	}, SnapshotFormatSQLGzip
}

func (m *mysqlFamilyProvider) SnapshotRestoreCommand(cfg *DBConfig, _ string) []string {
	return m.RestoreCommand(cfg)
}

func (m *mysqlFamilyProvider) CloneDumpCommand(cfg *DBConfig) []string {
	return []string{
		m.dumpBin,
		"-u", "root",
		fmt.Sprintf("-p%s", cfg.RootPassword),
		"--single-transaction",
		cfg.DatabaseName,
	}
}

func (m *mysqlFamilyProvider) CloneRestoreCommand(cfg *DBConfig) []string {
	return m.RestoreCommand(cfg)
}

func (m *mysqlFamilyProvider) CreateUser(ctx context.Context, db *sql.DB, username, password, dbName string) error {
	user := QuoteLiteralMySQL(username)

	_, err := db.ExecContext(ctx, fmt.Sprintf(
		"CREATE USER IF NOT EXISTS %s@'%%' IDENTIFIED BY %s",
		user, QuoteLiteralMySQL(password),
	))
	if err != nil {
		return err
	}

	_, err = db.ExecContext(ctx, fmt.Sprintf(
		"GRANT ALL PRIVILEGES ON %s.* TO %s@'%%'",
		QuoteIdentMySQL(dbName), user,
	))
	if err != nil {
		return err
	}

	_, err = db.ExecContext(ctx, "FLUSH PRIVILEGES")
	return err
}

func (m *mysqlFamilyProvider) ListTables(ctx context.Context, db *sql.DB, dbName string) ([]string, error) {
	rows, err := db.QueryContext(ctx, fmt.Sprintf("SHOW TABLES FROM %s", QuoteIdentMySQL(dbName)))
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
