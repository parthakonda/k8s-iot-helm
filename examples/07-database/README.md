# 07 - A database table as a REST resource

One workload of kind `CrudAPI` exposes a table: list, read, create, update,
delete. This example uses a SQLite file, so there is no server to install.

## Create the database

```bash
python3 -c "import sqlite3, sys; sqlite3.connect('inventory.db').executescript(open('examples/07-database/schema.sql').read())"
```

That makes `inventory.db` in the current folder with one empty table,
`parts`.

## Run it

```bash
iot_engine/iot_engine -dir examples/07-database
```

## Create

```bash
curl -X POST http://localhost:8790/parts -d '{"name": "M4 screw", "quantity": 500, "location": "A-12"}'
```

```json
{"device":"inventory","output":{"id":1,"location":"A-12","name":"M4 screw","quantity":500}}
```

```bash
curl -X POST http://localhost:8790/parts -d '{"name": "Bearing 608", "quantity": 40}'
```

```json
{"device":"inventory","output":{"id":2,"location":null,"name":"Bearing 608","quantity":40}}
```

## Read

```bash
curl http://localhost:8790/parts
```

```json
{"device":"inventory","output":{"count":2,"currentPage":1,"data":[{"id":2,"location":null,"name":"Bearing 608","quantity":40},{"id":1,"location":"A-12","name":"M4 screw","quantity":500}],"total":2}}
```

```bash
curl http://localhost:8790/parts/1
```

```json
{"device":"inventory","output":{"id":1,"location":"A-12","name":"M4 screw","quantity":500}}
```

Paging and sorting, with `-` for descending:

```bash
curl 'http://localhost:8790/parts?orderBy=-quantity&limit=1'
```

```json
{"device":"inventory","output":{"count":1,"currentPage":1,"data":[{"id":1,"location":"A-12","name":"M4 screw","quantity":480}],"total":2}}
```

(That output was taken after the update below.)

## Update and delete

```bash
curl -X PUT http://localhost:8790/parts/1 -d '{"quantity": 480}'
```

```json
{"device":"inventory","output":{"id":1,"location":"A-12","name":"M4 screw","quantity":480}}
```

```bash
curl -X DELETE http://localhost:8790/parts/2
```

```json
{"device":"inventory","output":{"deleted":1}}
```

```bash
curl http://localhost:8790/parts/2
```

```json
{"error":{"message":"no row with id = 2"}}
```

## What is refused

The route declares a schema for the body (`services/inventory.json`), so a
field that is not a column is refused with status 400:

```bash
curl -X POST http://localhost:8790/parts -d '{"name": "Nut", "colour": "blue"}'
```

```json
{"error":{"message":"the request body does not match the service's schema","details":["Additional property colour is not allowed"]}}
```

The database's own rules apply too (status 422):

```bash
curl -X POST http://localhost:8790/parts -d '{"quantity": 3}'
```

```json
{"error":{"message":"constraint failed: NOT NULL constraint failed: parts.name (1299)"}}
```

Column names from a request are never trusted: they must be plain
identifiers and are quoted.

## PostgreSQL or MySQL instead

Change the Device; the workload and routes stay the same:

```yaml
spec:
  protocol: database
  address: "db.example.internal:5432"
  options:
    dialect: postgres            # or mysql
    name: inventory
    user: agent
    password: {{ .Secret.database.password | quote }}
```

Reference: [docs/protocols.md](../../docs/protocols.md#database).
