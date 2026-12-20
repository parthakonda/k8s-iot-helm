package pistons

import (
	"context"
	"errors"
	"os"
	"testing"
)

// The database test needs a PostgreSQL server. Point it at one with
//
//	IOT_TEST_DB_ADDR=127.0.0.1:5432 IOT_TEST_DB_NAME=... IOT_TEST_DB_USER=... IOT_TEST_DB_PASSWORD=...
//
// It is skipped when IOT_TEST_DB_ADDR is not set.
func TestDatabaseCrud(t *testing.T) {
	address := os.Getenv("IOT_TEST_DB_ADDR")
	if address == "" {
		t.Skip("IOT_TEST_DB_ADDR is not set")
	}
	driver, _ := Lookup("database")
	conn, err := driver.Open(Device{Name: "testdb", Protocol: "database", Address: address, Options: map[string]interface{}{
		"name": os.Getenv("IOT_TEST_DB_NAME"), "user": os.Getenv("IOT_TEST_DB_USER"), "password": os.Getenv("IOT_TEST_DB_PASSWORD"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	db := conn.(*databaseConn).db
	exec := func(statement string) {
		t.Helper()
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	exec(`DROP TABLE IF EXISTS "iot-test-model"`)
	exec(`CREATE TABLE "iot-test-model" (id SERIAL PRIMARY KEY, name TEXT NOT NULL, picture_id BIGINT, parameter JSONB)`)
	defer db.Exec(`DROP TABLE "iot-test-model"`)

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

	// POST creates and returns the row.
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

	// PUT updates, DELETE removes.
	updated := must(call("PUT", map[string]interface{}{"id": id}, map[string]interface{}{"name": "Lasair Pro"}))
	if updated["name"] != "Lasair Pro" {
		t.Fatalf("update: %#v", updated)
	}
	must(call("DELETE", map[string]interface{}{"id": id}, nil))
	_, err = call("GET", map[string]interface{}{"id": id}, nil)
	var notFound *NotFoundError
	if !errors.As(err, &notFound) {
		t.Fatalf("read after delete: want NotFoundError, got %v", err)
	}

	// Column names are never trusted.
	var callErr *CallError
	if _, err = call("POST", nil, map[string]interface{}{`name"; DROP TABLE x; --`: "x"}); !errors.As(err, &callErr) {
		t.Fatalf("hostile column name: want CallError, got %v", err)
	}
	if _, err = call("GET", map[string]interface{}{"orderBy": "id; DROP TABLE x"}, nil); !errors.As(err, &callErr) {
		t.Fatalf("hostile orderBy: want CallError, got %v", err)
	}
	if _, err = call("POST", nil, map[string]interface{}{"no_such_column": 1.0}); !errors.As(err, &callErr) {
		t.Fatalf("unknown column: want CallError, got %v", err)
	}
	var remaining int
	if err := db.QueryRow(`SELECT COUNT(*) FROM "iot-test-model"`).Scan(&remaining); err != nil || remaining != 1 {
		t.Fatalf("remaining rows = %d, %v; want 1", remaining, err)
	}
}

func TestDatabaseUnreachableIsLazy(t *testing.T) {
	driver, _ := Lookup("database")
	conn, err := driver.Open(Device{Name: "down", Protocol: "database", Address: "127.0.0.1:1", Options: map[string]interface{}{
		"name": "x", "timeout": "1s",
	}})
	if err != nil {
		t.Fatalf("opening must not need the database: %v", err)
	}
	defer conn.Close()
	_, err = conn.Execute(context.Background(), Call{Kind: "ReadAPI", Spec: map[string]interface{}{"table": "t"}, Method: "GET"})
	var deviceErr *DeviceError
	if !errors.As(err, &deviceErr) {
		t.Fatalf("want a DeviceError, got %v", err)
	}
}
