package pistons

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	sq "github.com/Masterminds/squirrel"
	"github.com/go-sql-driver/mysql"
	"github.com/lib/pq"
	"modernc.org/sqlite"
)

func init() { Register(databaseDriver{}) }

// databaseDriver exposes SQL tables as REST resources. The database is
// declared as a Device, like any other endpoint.
//
// Device address: host:port, or the file for sqlite. Options:
//
//	dialect   postgres (default), mysql (also MariaDB) or sqlite
//	name      database name (required, except for sqlite)
//	user      user name
//	password  password; take it from a Secret
//	sslmode   postgres only: lib/pq sslmode (default "disable")
//	timeout   connect timeout (default 5s)
//
// Workload spec:
//
//	table     table name (required)
//	lookup    column that identifies one row (default "id")
//	orderBy   default sort column for lists (default: the lookup column)
//	limit     default page size for lists (default 20, at most 1000)
type databaseDriver struct{}

func (databaseDriver) Protocol() string { return "database" }

// CrudAPI maps the HTTP method onto the other four: GET reads, POST
// creates, PUT / PATCH update, DELETE deletes.
func (databaseDriver) Kinds() []string {
	return []string{"CreateAPI", "ReadAPI", "UpdateAPI", "DeleteAPI", "CrudAPI"}
}

// sqlDialect is what differs between database engines.
type sqlDialect struct {
	driver      string
	placeholder sq.PlaceholderFormat
	quote       func(name string) string
	// returning says whether INSERT / UPDATE / DELETE can hand back the
	// affected rows ("RETURNING *"). MySQL cannot.
	returning bool
}

func quoteWith(mark string) func(string) string {
	return func(name string) string { return mark + strings.ReplaceAll(name, mark, mark+mark) + mark }
}

var sqlDialects = map[string]sqlDialect{
	"postgres": {driver: "postgres", placeholder: sq.Dollar, quote: quoteWith(`"`), returning: true},
	"sqlite":   {driver: "sqlite", placeholder: sq.Question, quote: quoteWith(`"`), returning: true},
	"mysql":    {driver: "mysql", placeholder: sq.Question, quote: quoteWith("`"), returning: false},
}

func (databaseDriver) Open(device Device) (Conn, error) {
	if err := checkOptions(device, "dialect", "name", "user", "password", "sslmode", "timeout"); err != nil {
		return nil, err
	}
	options := device.Options
	dialectName, err := optString(options, "dialect", "postgres")
	if err != nil {
		return nil, err
	}
	dialect, known := sqlDialects[strings.ToLower(dialectName)]
	if !known {
		return nil, fmt.Errorf("option \"dialect\" must be postgres, mysql or sqlite; got %q", dialectName)
	}
	name, err := optString(options, "name", "")
	if err != nil {
		return nil, err
	}
	user, err := optString(options, "user", "")
	if err != nil {
		return nil, err
	}
	password, err := optString(options, "password", "")
	if err != nil {
		return nil, err
	}
	sslmode, err := optString(options, "sslmode", "disable")
	if err != nil {
		return nil, err
	}
	timeout, err := optDuration(options, "timeout", 5*time.Second)
	if err != nil {
		return nil, err
	}

	var source string
	if dialect.driver == "sqlite" {
		if strings.TrimSpace(device.Address) == "" {
			return nil, fmt.Errorf("address must be the database file for sqlite")
		}
		source = device.Address
	} else {
		host, port, err := net.SplitHostPort(device.Address)
		if err != nil {
			return nil, fmt.Errorf("address %q must be host:port", device.Address)
		}
		if name == "" {
			return nil, fmt.Errorf("option \"name\" (the database name) is required")
		}
		if dialect.driver == "mysql" {
			config := mysql.NewConfig()
			config.Net, config.Addr = "tcp", net.JoinHostPort(host, port)
			config.User, config.Passwd, config.DBName = user, password, name
			config.Timeout, config.ParseTime = timeout, true
			source = config.FormatDSN()
		} else {
			settings := map[string]string{
				"host": host, "port": port, "dbname": name, "sslmode": sslmode,
				"connect_timeout": strconv.Itoa(int(math.Ceil(timeout.Seconds()))),
			}
			if user != "" {
				settings["user"] = user
			}
			if password != "" {
				settings["password"] = password
			}
			source = connectionString(settings)
		}
	}

	// sql.Open only prepares the pool; it connects on the first query.
	db, err := sql.Open(dialect.driver, source)
	if err != nil {
		return nil, err
	}
	if dialect.driver == "sqlite" {
		db.SetMaxOpenConns(1) // one writer; also keeps ":memory:" a single database
	}
	return &databaseConn{device: device, db: db, dialect: dialect}, nil
}

func connectionString(settings map[string]string) string {
	keys := make([]string, 0, len(settings))
	for key := range settings {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	escape := strings.NewReplacer(`\`, `\\`, `'`, `\'`)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, fmt.Sprintf("%s='%s'", key, escape.Replace(settings[key])))
	}
	return strings.Join(parts, " ")
}

type databaseConn struct {
	device  Device
	db      *sql.DB
	dialect sqlDialect
}

func (c *databaseConn) Close() error { return c.db.Close() }

// Column names arrive from the request (JSON keys, orderBy), so they must
// be plain identifiers. Table names come from the manifest and are only
// quoted.
var identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (c *databaseConn) column(name string) (string, error) {
	if !identifier.MatchString(name) {
		return "", callErrorf("%q is not a valid column name", name)
	}
	return c.dialect.quote(name), nil
}

type tableSpec struct {
	table, lookup, orderBy string
	limit                  int64
}

func (c *databaseConn) parseTableSpec(spec map[string]interface{}) (tableSpec, error) {
	var parsed tableSpec
	table, err := specString(spec, "table", "")
	if err != nil {
		return parsed, err
	}
	if table == "" {
		return parsed, callErrorf("spec.table is required")
	}
	parsed.table = c.dialect.quote(table)
	if parsed.lookup, err = specString(spec, "lookup", "id"); err != nil {
		return parsed, err
	}
	if parsed.orderBy, err = specString(spec, "orderBy", parsed.lookup); err != nil {
		return parsed, err
	}
	parsed.limit = 20
	if _, found := spec["limit"]; found {
		if parsed.limit, err = specInt(spec, "limit", 1, 1000); err != nil {
			return parsed, err
		}
	}
	return parsed, nil
}

func (c *databaseConn) Execute(ctx context.Context, call Call) (interface{}, error) {
	table, err := c.parseTableSpec(call.Spec)
	if err != nil {
		return nil, err
	}
	kind := strings.ToLower(call.Kind)
	if kind == "crudapi" {
		switch strings.ToUpper(call.Method) {
		case "GET":
			kind = "readapi"
		case "POST":
			kind = "createapi"
		case "PUT", "PATCH":
			kind = "updateapi"
		case "DELETE":
			kind = "deleteapi"
		default:
			return nil, callErrorf("CrudAPI does not handle the %s method", call.Method)
		}
	}

	var result interface{}
	switch kind {
	case "createapi":
		result, err = c.create(ctx, table, call.Data)
	case "readapi":
		if key, found := call.Params[table.lookup]; found {
			result, err = c.readOne(ctx, table, key)
		} else {
			result, err = c.list(ctx, table, call.Params)
		}
	case "updateapi":
		result, err = c.update(ctx, table, call.Params, call.Data)
	case "deleteapi":
		result, err = c.remove(ctx, table, call.Params)
	default:
		return nil, callErrorf("database does not support kind %q", call.Kind)
	}
	if err != nil {
		return nil, c.classify(err)
	}
	return result, nil
}

// classify separates "the request does not fit the table" (422) from "the
// manifest names a table that is not there" (500) and "the database is
// unreachable" (502).
func (c *databaseConn) classify(err error) error {
	var callErr *CallError
	var notFound *NotFoundError
	if errors.As(err, &callErr) || errors.As(err, &notFound) {
		return err
	}
	missingTable := fmt.Errorf("device %q: %v", c.device.Name, err)

	var postgresErr *pq.Error
	if errors.As(err, &postgresErr) {
		if postgresErr.Code == "42P01" {
			return missingTable
		}
		switch postgresErr.Code.Class() {
		case "22", "23", "42": // bad data, constraint violation, unknown column
			return callErrorf("%s", postgresErr.Message)
		}
	}
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		switch mysqlErr.Number {
		case 1146: // no such table
			return missingTable
		case 1048, 1054, 1062, 1264, 1265, 1292, 1364, 1366, 1406, 1452, 3140:
			// null not allowed, unknown column, duplicate key, value out of
			// range / truncated / malformed, no default, too long, bad foreign key
			return callErrorf("%s", mysqlErr.Message)
		}
	}
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) {
		message := sqliteErr.Error()
		switch {
		case strings.Contains(message, "no such table"):
			return missingTable
		case strings.Contains(message, "no such column"), strings.Contains(message, "has no column named"),
			sqliteErr.Code()&0xFF == 19, sqliteErr.Code()&0xFF == 20: // constraint, datatype mismatch
			return callErrorf("%s", message)
		}
	}
	return deviceError(c.device, err)
}

func (c *databaseConn) assignments(data map[string]interface{}) ([]string, []interface{}, error) {
	if len(data) == 0 {
		return nil, nil, callErrorf("the request body must be a JSON object with at least one column")
	}
	names := make([]string, 0, len(data))
	for name := range data {
		names = append(names, name)
	}
	sort.Strings(names)
	columns := make([]string, 0, len(names))
	values := make([]interface{}, 0, len(names))
	for _, name := range names {
		quoted, err := c.column(name)
		if err != nil {
			return nil, nil, err
		}
		columns = append(columns, quoted)
		value := data[name]
		switch value.(type) {
		case map[string]interface{}, []interface{}:
			// Nested JSON goes into json / jsonb columns as text.
			encoded, err := json.Marshal(value)
			if err != nil {
				return nil, nil, err
			}
			value = string(encoded)
		}
		values = append(values, value)
	}
	return columns, values, nil
}

func (c *databaseConn) lookupKey(table tableSpec, params map[string]interface{}) (string, interface{}, error) {
	quoted, err := c.column(table.lookup)
	if err != nil {
		return "", nil, err
	}
	key, found := params[table.lookup]
	if !found {
		return "", nil, callErrorf("parameter %q is required to pick the row", table.lookup)
	}
	return quoted, key, nil
}

func noRow(table tableSpec, key interface{}) error {
	return &NotFoundError{Message: fmt.Sprintf("no row with %s = %v", table.lookup, key)}
}

func (c *databaseConn) create(ctx context.Context, table tableSpec, data map[string]interface{}) (interface{}, error) {
	columns, values, err := c.assignments(data)
	if err != nil {
		return nil, err
	}
	insert := sq.Insert(table.table).Columns(columns...).Values(values...).PlaceholderFormat(c.dialect.placeholder)
	if c.dialect.returning {
		rows, err := c.query(ctx, insert.Suffix("RETURNING *"))
		if err != nil {
			return nil, err
		}
		return rows[0], nil
	}
	// Without RETURNING: read the new row back by its key. The key is the
	// one in the request, or else the one the database generated.
	result, err := c.exec(ctx, insert)
	if err != nil {
		return nil, err
	}
	key, given := data[table.lookup]
	if !given {
		if key, err = result.LastInsertId(); err != nil {
			return nil, err
		}
	}
	return c.readOne(ctx, table, key)
}

func (c *databaseConn) readOne(ctx context.Context, table tableSpec, key interface{}) (interface{}, error) {
	quoted, err := c.column(table.lookup)
	if err != nil {
		return nil, err
	}
	query := sq.Select("*").From(table.table).Where(sq.Eq{quoted: key}).Limit(1).PlaceholderFormat(c.dialect.placeholder)
	rows, err := c.query(ctx, query)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, noRow(table, key)
	}
	return rows[0], nil
}

func (c *databaseConn) list(ctx context.Context, table tableSpec, params map[string]interface{}) (interface{}, error) {
	page, err := positive(params, "page", 1, math.MaxInt32)
	if err != nil {
		return nil, err
	}
	limit, err := positive(params, "limit", table.limit, 1000)
	if err != nil {
		return nil, err
	}
	orderBy := table.orderBy
	if requested, found := params["orderBy"]; found {
		orderBy = fmt.Sprintf("%v", requested)
	}
	direction := "ASC"
	if strings.HasPrefix(orderBy, "-") {
		orderBy, direction = orderBy[1:], "DESC"
	}
	quoted, err := c.column(orderBy)
	if err != nil {
		return nil, err
	}

	var total int64
	if err := c.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table.table).Scan(&total); err != nil {
		return nil, err
	}
	query := sq.Select("*").From(table.table).OrderBy(quoted + " " + direction).
		Limit(uint64(limit)).Offset(uint64((page - 1) * limit)).PlaceholderFormat(c.dialect.placeholder)
	rows, err := c.query(ctx, query)
	if err != nil {
		return nil, err
	}
	return map[string]interface{}{
		"total":       total,
		"count":       len(rows),
		"currentPage": page,
		"data":        rows,
	}, nil
}

func (c *databaseConn) update(ctx context.Context, table tableSpec, params, data map[string]interface{}) (interface{}, error) {
	quoted, key, err := c.lookupKey(table, params)
	if err != nil {
		return nil, err
	}
	columns, values, err := c.assignments(data)
	if err != nil {
		return nil, err
	}
	update := sq.Update(table.table).Where(sq.Eq{quoted: key}).PlaceholderFormat(c.dialect.placeholder)
	for i, name := range columns {
		update = update.Set(name, values[i])
	}
	if c.dialect.returning {
		rows, err := c.query(ctx, update.Suffix("RETURNING *"))
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			return nil, noRow(table, key)
		}
		return rows[0], nil
	}
	if _, err := c.exec(ctx, update); err != nil {
		return nil, err
	}
	// The key itself may have been changed by the update.
	if changed, found := data[table.lookup]; found {
		key = changed
	}
	return c.readOne(ctx, table, key)
}

func (c *databaseConn) remove(ctx context.Context, table tableSpec, params map[string]interface{}) (interface{}, error) {
	quoted, key, err := c.lookupKey(table, params)
	if err != nil {
		return nil, err
	}
	result, err := c.exec(ctx, sq.Delete(table.table).Where(sq.Eq{quoted: key}).PlaceholderFormat(c.dialect.placeholder))
	if err != nil {
		return nil, err
	}
	deleted, err := result.RowsAffected()
	if err != nil {
		return nil, err
	}
	if deleted == 0 {
		return nil, noRow(table, key)
	}
	return map[string]interface{}{"deleted": deleted}, nil
}

// positive reads a whole number >= 1 from the request parameters. Query
// parameters arrive as text unless the workload declares their type.
func positive(params map[string]interface{}, key string, fallback, max int64) (int64, error) {
	value, found := params[key]
	if !found {
		return fallback, nil
	}
	var number int64
	switch typed := value.(type) {
	case int64:
		number = typed
	case float64:
		if typed != math.Trunc(typed) {
			return 0, callErrorf("parameter %q must be a whole number", key)
		}
		number = int64(typed)
	case string:
		parsed, err := strconv.ParseInt(typed, 10, 64)
		if err != nil {
			return 0, callErrorf("parameter %q must be a whole number", key)
		}
		number = parsed
	default:
		return 0, callErrorf("parameter %q must be a whole number", key)
	}
	if number < 1 || number > max {
		return 0, callErrorf("parameter %q must be between 1 and %d", key, max)
	}
	return number, nil
}

type sqlizer interface {
	ToSql() (string, []interface{}, error)
}

func (c *databaseConn) exec(ctx context.Context, statement sqlizer) (sql.Result, error) {
	text, args, err := statement.ToSql()
	if err != nil {
		return nil, err
	}
	return c.db.ExecContext(ctx, text, args...)
}

// query runs a statement and returns its rows as maps keyed by column name.
func (c *databaseConn) query(ctx context.Context, statement sqlizer) ([]map[string]interface{}, error) {
	text, args, err := statement.ToSql()
	if err != nil {
		return nil, err
	}
	rows, err := c.db.QueryContext(ctx, text, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns, err := rows.ColumnTypes()
	if err != nil {
		return nil, err
	}
	result := []map[string]interface{}{}
	for rows.Next() {
		values := make([]interface{}, len(columns))
		pointers := make([]interface{}, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			return nil, err
		}
		row := make(map[string]interface{}, len(columns))
		for i, value := range values {
			if raw, isBytes := value.([]byte); isBytes {
				switch strings.ToUpper(columns[i].DatabaseTypeName()) {
				case "JSON", "JSONB":
					if json.Valid(raw) {
						value = json.RawMessage(raw)
					} else {
						value = string(raw)
					}
				default:
					value = string(raw)
				}
			}
			row[columns[i].Name()] = value
		}
		result = append(result, row)
	}
	return result, rows.Err()
}
