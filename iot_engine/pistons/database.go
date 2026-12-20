package pistons

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	sq "github.com/Masterminds/squirrel"
	"github.com/lib/pq"
)

func init() { Register(databaseDriver{}) }

// databaseDriver exposes PostgreSQL tables as REST resources. The database
// is declared as a Device, like any other endpoint.
//
// Device options:
//
//	name      database name (required)
//	user      user name
//	password  password; take it from a Secret
//	sslmode   lib/pq sslmode (default "disable")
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

func (databaseDriver) Open(device Device) (Conn, error) {
	if err := checkOptions(device, "name", "user", "password", "sslmode", "timeout"); err != nil {
		return nil, err
	}
	host, port, err := net.SplitHostPort(device.Address)
	if err != nil {
		return nil, fmt.Errorf("address %q must be host:port", device.Address)
	}
	settings := map[string]string{"host": host, "port": port}
	for option, keyword := range map[string]string{"name": "dbname", "user": "user", "password": "password"} {
		value, err := optString(device.Options, option, "")
		if err != nil {
			return nil, err
		}
		if value != "" {
			settings[keyword] = value
		}
	}
	if settings["dbname"] == "" {
		return nil, fmt.Errorf("option \"name\" (the database name) is required")
	}
	if settings["sslmode"], err = optString(device.Options, "sslmode", "disable"); err != nil {
		return nil, err
	}
	timeout, err := optDuration(device.Options, "timeout", 5*time.Second)
	if err != nil {
		return nil, err
	}
	settings["connect_timeout"] = strconv.Itoa(int(math.Ceil(timeout.Seconds())))

	// sql.Open only prepares the pool; it connects on the first query.
	db, err := sql.Open("postgres", connectionString(settings))
	if err != nil {
		return nil, err
	}
	return &databaseConn{device: device, db: db}, nil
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
	device Device
	db     *sql.DB
}

func (c *databaseConn) Close() error { return c.db.Close() }

// Column names arrive from the request (JSON keys, orderBy), so they must
// be plain identifiers. Table names come from the manifest and are only
// quoted.
var identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func column(name string) (string, error) {
	if !identifier.MatchString(name) {
		return "", callErrorf("%q is not a valid column name", name)
	}
	return pq.QuoteIdentifier(name), nil
}

type tableSpec struct {
	table, lookup, orderBy string
	limit                  int64
}

func parseTableSpec(spec map[string]interface{}) (tableSpec, error) {
	var parsed tableSpec
	table, err := specString(spec, "table", "")
	if err != nil {
		return parsed, err
	}
	if table == "" {
		return parsed, callErrorf("spec.table is required")
	}
	parsed.table = pq.QuoteIdentifier(table)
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
	table, err := parseTableSpec(call.Spec)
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

// classify separates "the request does not fit the table" from "the
// database is unreachable".
func (c *databaseConn) classify(err error) error {
	switch err.(type) {
	case *CallError, *NotFoundError:
		return err
	}
	if pqErr, ok := err.(*pq.Error); ok {
		if pqErr.Code == "42P01" {
			// The table named in the manifest does not exist: that is the
			// manifest's (or the database's) fault, not the caller's.
			return fmt.Errorf("device %q: %s", c.device.Name, pqErr.Message)
		}
		switch pqErr.Code.Class() {
		case "22", "23", "42": // bad data, constraint violation, unknown column or table
			return callErrorf("%s", pqErr.Message)
		}
	}
	return deviceError(c.device, err)
}

func assignments(data map[string]interface{}) ([]string, []interface{}, error) {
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
		quoted, err := column(name)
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
	quoted, err := column(table.lookup)
	if err != nil {
		return "", nil, err
	}
	key, found := params[table.lookup]
	if !found {
		return "", nil, callErrorf("parameter %q is required to pick the row", table.lookup)
	}
	return quoted, key, nil
}

func (c *databaseConn) create(ctx context.Context, table tableSpec, data map[string]interface{}) (interface{}, error) {
	columns, values, err := assignments(data)
	if err != nil {
		return nil, err
	}
	query := sq.Insert(table.table).Columns(columns...).Values(values...).
		Suffix("RETURNING *").PlaceholderFormat(sq.Dollar)
	rows, err := c.query(ctx, query)
	if err != nil {
		return nil, err
	}
	return rows[0], nil
}

func (c *databaseConn) readOne(ctx context.Context, table tableSpec, key interface{}) (interface{}, error) {
	quoted, err := column(table.lookup)
	if err != nil {
		return nil, err
	}
	query := sq.Select("*").From(table.table).Where(sq.Eq{quoted: key}).Limit(1).PlaceholderFormat(sq.Dollar)
	rows, err := c.query(ctx, query)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, &NotFoundError{Message: fmt.Sprintf("no row with %s = %v", table.lookup, key)}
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
	quoted, err := column(orderBy)
	if err != nil {
		return nil, err
	}

	var total int64
	if err := c.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table.table).Scan(&total); err != nil {
		return nil, err
	}
	query := sq.Select("*").From(table.table).OrderBy(quoted + " " + direction).
		Limit(uint64(limit)).Offset(uint64((page - 1) * limit)).PlaceholderFormat(sq.Dollar)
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
	columns, values, err := assignments(data)
	if err != nil {
		return nil, err
	}
	query := sq.Update(table.table).Where(sq.Eq{quoted: key}).Suffix("RETURNING *").PlaceholderFormat(sq.Dollar)
	for i, name := range columns {
		query = query.Set(name, values[i])
	}
	rows, err := c.query(ctx, query)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, &NotFoundError{Message: fmt.Sprintf("no row with %s = %v", table.lookup, key)}
	}
	return rows[0], nil
}

func (c *databaseConn) remove(ctx context.Context, table tableSpec, params map[string]interface{}) (interface{}, error) {
	quoted, key, err := c.lookupKey(table, params)
	if err != nil {
		return nil, err
	}
	query := sq.Delete(table.table).Where(sq.Eq{quoted: key}).Suffix("RETURNING *").PlaceholderFormat(sq.Dollar)
	rows, err := c.query(ctx, query)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, &NotFoundError{Message: fmt.Sprintf("no row with %s = %v", table.lookup, key)}
	}
	return map[string]interface{}{"deleted": len(rows)}, nil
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
				switch columns[i].DatabaseTypeName() {
				case "JSON", "JSONB":
					value = json.RawMessage(raw)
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
