package pistons

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// The same checks run against every SQL dialect. SQLite needs nothing and
// always runs. PostgreSQL and MySQL / MariaDB need a server; point the
// tests at one with
//
//	IOT_TEST_DB_ADDR=127.0.0.1:5432    IOT_TEST_DB_NAME=...    IOT_TEST_DB_USER=...    IOT_TEST_DB_PASSWORD=...
//	IOT_TEST_MYSQL_ADDR=127.0.0.1:3306 IOT_TEST_MYSQL_NAME=... IOT_TEST_MYSQL_USER=... IOT_TEST_MYSQL_PASSWORD=...
//
// and they are skipped otherwise.
func TestDatabaseSQLite(t *testing.T) {
	exerciseDatabase(t, Device{Address: filepath.Join(t.TempDir(), "test.db"), Options: map[string]interface{}{"dialect": "sqlite"}},
		`CREATE TABLE "iot-test-model" (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, picture_id BIGINT, parameter TEXT)`)
}

func TestDatabasePostgres(t *testing.T) {
	address := os.Getenv("IOT_TEST_DB_ADDR")
	if address == "" {
		t.Skip("IOT_TEST_DB_ADDR is not set")
	}
	exerciseDatabase(t, Device{Address: address, Options: map[string]interface{}{
		"name": os.Getenv("IOT_TEST_DB_NAME"), "user": os.Getenv("IOT_TEST_DB_USER"), "password": os.Getenv("IOT_TEST_DB_PASSWORD"),
	}}, `CREATE TABLE "iot-test-model" (id SERIAL PRIMARY KEY, name TEXT NOT NULL, picture_id BIGINT, parameter JSONB)`)
}

func TestDatabaseMySQL(t *testing.T) {
	address := os.Getenv("IOT_TEST_MYSQL_ADDR")
	if address == "" {
		t.Skip("IOT_TEST_MYSQL_ADDR is not set")
	}
	exerciseDatabase(t, Device{Address: address, Options: map[string]interface{}{
		"dialect": "mysql", "name": os.Getenv("IOT_TEST_MYSQL_NAME"), "user": os.Getenv("IOT_TEST_MYSQL_USER"), "password": os.Getenv("IOT_TEST_MYSQL_PASSWORD"),
	}}, "CREATE TABLE `iot-test-model` (id INT AUTO_INCREMENT PRIMARY KEY, name VARCHAR(100) NOT NULL, picture_id BIGINT, parameter JSON)")
}

func exerciseDatabase(t *testing.T, device Device, createTable string) {
	t.Helper()
	device.Name, device.Protocol = "testdb", "database"
	driver, _ := Lookup("database")
	opened, err := driver.Open(device)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	conn := opened.(*databaseConn)
	table := conn.dialect.quote("iot-test-model")
	if _, err := conn.db.Exec("DROP TABLE IF EXISTS " + table); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.db.Exec(createTable); err != nil {
		t.Fatal(err)
	}
	defer conn.db.Exec("DROP TABLE " + table)

	spec := map[string]interface{}{"table": "iot-test-model"}
	call := func(method string, params, data map[string]interface{}) (interface{}, error) {
		return conn.Execute(context.Background(), Call{Kind: "CrudAPI", Spec: spec, Method: method, Params: params, Data: data})
	}
	must := func(output interface{}, err error) map[string]interface{} {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return output.(map[string]interface{})
	}

	// POST creates and returns the row, including the generated key.
	created := must(call("POST", nil, map[string]interface{}{
		"name": "Lasair III", "picture_id": 7.0, "parameter": map[string]interface{}{"channels": 6.0},
	}))
	id := created["id"]
	if created["name"] != "Lasair III" || id == nil {
		t.Fatalf("created row: %#v", created)
	}
	must(call("POST", nil, map[string]interface{}{"name": "Balance"}))

	// GET lists, newest first when asked.
	listed := must(call("GET", map[string]interface{}{"orderBy": "-id", "limit": "1"}, nil))
	rows := listed["data"].([]map[string]interface{})
	if listed["total"] != int64(2) || len(rows) != 1 || rows[0]["name"] != "Balance" {
		t.Fatalf("list: %#v", listed)
	}

	// GET with the lookup parameter returns one row.
	one := must(call("GET", map[string]interface{}{"id": id}, nil))
	if one["name"] != "Lasair III" {
		t.Fatalf("read one: %#v", one)
	}

	// PUT updates and returns the row; DELETE removes it.
	updated := must(call("PUT", map[string]interface{}{"id": id}, map[string]interface{}{"name": "Lasair Pro"}))
	if updated["name"] != "Lasair Pro" || updated["id"] == nil {
		t.Fatalf("update: %#v", updated)
	}
	var notFound *NotFoundError
	if _, err := call("PUT", map[string]interface{}{"id": 99999.0}, map[string]interface{}{"name": "x"}); !errors.As(err, &notFound) {
		t.Fatalf("update of a missing row: want NotFoundError, got %v", err)
	}
	must(call("DELETE", map[string]interface{}{"id": id}, nil))
	if _, err := call("GET", map[string]interface{}{"id": id}, nil); !errors.As(err, &notFound) {
		t.Fatalf("read after delete: want NotFoundError, got %v", err)
	}
	if _, err := call("DELETE", map[string]interface{}{"id": id}, nil); !errors.As(err, &notFound) {
		t.Fatalf("second delete: want NotFoundError, got %v", err)
	}

	// Column names are never trusted.
	var callErr *CallError
	if _, err := call("POST", nil, map[string]interface{}{`name"; DROP TABLE x; --`: "x"}); !errors.As(err, &callErr) {
		t.Fatalf("hostile column name: want CallError, got %v", err)
	}
	if _, err := call("GET", map[string]interface{}{"orderBy": "id; DROP TABLE x"}, nil); !errors.As(err, &callErr) {
		t.Fatalf("hostile orderBy: want CallError, got %v", err)
	}
	if _, err := call("POST", nil, map[string]interface{}{"no_such_column": 1.0}); !errors.As(err, &callErr) {
		t.Fatalf("unknown column: want CallError, got %v", err)
	}
	if _, err := call("POST", nil, map[string]interface{}{"picture_id": 1.0}); !errors.As(err, &callErr) {
		t.Fatalf("missing NOT NULL column: want CallError, got %v", err)
	}

	// A table that is not there is the manifest's fault, not the caller's.
	_, err = conn.Execute(context.Background(), Call{Kind: "ReadAPI", Spec: map[string]interface{}{"table": "no_such_table"}, Method: "GET"})
	var deviceErr *DeviceError
	if err == nil || errors.As(err, &callErr) || errors.As(err, &deviceErr) {
		t.Fatalf("missing table: want a plain error, got %v (%T)", err, err)
	}

	var remaining int
	if err := conn.db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&remaining); err != nil || remaining != 1 {
		t.Fatalf("remaining rows = %d, %v; want 1", remaining, err)
	}
}

func TestDatabaseUnreachableIsLazy(t *testing.T) {
	driver, _ := Lookup("database")
	for _, dialect := range []string{"postgres", "mysql"} {
		conn, err := driver.Open(Device{Name: "down", Protocol: "database", Address: "127.0.0.1:1", Options: map[string]interface{}{
			"dialect": dialect, "name": "x", "timeout": "1s",
		}})
		if err != nil {
			t.Fatalf("%s: opening must not need the database: %v", dialect, err)
		}
		_, err = conn.Execute(context.Background(), Call{Kind: "ReadAPI", Spec: map[string]interface{}{"table": "t"}, Method: "GET"})
		var deviceErr *DeviceError
		if !errors.As(err, &deviceErr) {
			t.Fatalf("%s: want a DeviceError, got %v", dialect, err)
		}
		conn.Close()
	}
}
