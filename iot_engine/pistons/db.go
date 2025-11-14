package pistons

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/patrickmn/go-cache"
	sq "github.com/Masterminds/squirrel"
	helpers "iot_engine/helpers"
)

var dlog = helpers.Logger("DATABASE")

// database - database api
type Database struct {
	TableName   string
	db          *sql.DB
	SystemCache *cache.Cache
	Host        string
	Port        string
	Username    string
	Password    string
	Name        string
}

// Connect - connects to the db
func (database *Database) Connect() {
	if db, found := database.SystemCache.Get("db"); found {
		database.db = db.(*sql.DB)
		dlog.Info("Connection acquired!")
	} else {
		psqlInfo := fmt.Sprintf("host=%s port=%s user=%s "+"password=%s dbname=%s", database.Host, database.Port, database.Username, database.Password, database.Name)
		db, err := sql.Open("postgres", psqlInfo)
		database.db = db
		if err != nil {
			panic(err)
		}
		database.SystemCache.Set("db", db, cache.NoExpiration)

		err = db.Ping()
		if err != nil {
			panic(err)
		}
		dlog.Info("Connected to %s", database.Host)
	}
	defer database.db.Close()
}

// Insert - Database Insert operation
func (database *Database) Insert(columns *[]string, values *[]interface{}) string {
	database.Connect()
	_, err := sq.Insert(database.TableName).Columns(*columns...).Values(*values...).Suffix("RETURNING \"id\"").PlaceholderFormat(sq.Dollar).RunWith(database.db).Exec()
	if err != nil {
		return fmt.Sprintf("%s", err.Error())
	}
	return fmt.Sprintf("Created successfully")
}

// Select - Database Select operation
func (database *Database) Select(page int, limit int, orderBy string) []byte {
	database.Connect()
	queryBuilder := sq.Select("*").From(database.TableName)
	var count int

	err := database.db.QueryRow("SELECT COUNT(*) FROM " + database.TableName).Scan(&count)
	if err != nil {
		dlog.Fatal(err)
	}

	if page != 0 {
		page = page - 1
	}
	offset := page * limit
	queryBuilder = queryBuilder.Offset(uint64(offset))
	queryBuilder = queryBuilder.Limit(uint64(limit))
	query, _, queryErr := queryBuilder.ToSql()
	if queryErr != nil {
		panic(queryErr)
	}
	rows, rowErr := database.db.Query(query)
	if rowErr != nil {
		panic(rowErr)
	}
	columns, err := rows.Columns()
	if err != nil {
		panic(err)
	}
	// for each database row / record, a map with the column names and row values is added to the allMaps slice
	var allMaps []map[string]interface{}

	for rows.Next() {
		values := make([]interface{}, len(columns))
		pointers := make([]interface{}, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		err := rows.Scan(pointers...)
		if err != nil {
			panic(err)
		}
		resultMap := make(map[string]interface{})
		for i, val := range values {
			resultMap[columns[i]] = val
		}
		allMaps = append(allMaps, resultMap)
	}
	var response = make(map[string]interface{})
	response["total"] = count
	response["data"] = allMaps
	response["currentPage"] = page + 1
	if len(allMaps) < limit {
		response["count"] = len(allMaps)
	} else {
		response["count"] = limit
	}
	results, _ := json.Marshal(response)
	return results
}

// SelectByID - Database Select By Id operation
func (database *Database) SelectByID(lookupName string, lookupValue int) []byte {
	database.Connect()
	queryBuilder := sq.Select("*").From(database.TableName)
	whereQuery := queryBuilder.Where(sq.Eq{lookupName: lookupValue}).PlaceholderFormat(sq.Dollar)
	query, _, _ := whereQuery.ToSql()
	rows, rowErr := database.db.Query(query)
	if rowErr != nil {
		panic(rowErr)
	}
	columns, err := rows.Columns()
	if err != nil {
		panic(err)
	}
	// for each database row / record, a map with the column names and row values is added to the allMaps slice
	var allMaps []map[string]interface{}

	for rows.Next() {
		values := make([]interface{}, len(columns))
		pointers := make([]interface{}, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		err := rows.Scan(pointers...)
		if err != nil {
			panic(err)
		}
		resultMap := make(map[string]interface{})
		for i, val := range values {
			resultMap[columns[i]] = val
		}
		allMaps = append(allMaps, resultMap)
	}
	var response = make(map[string]interface{})
	response["data"] = allMaps
	results, _ := json.Marshal(response)
	return results
}

// Update - Database Update operation
func (database *Database) Update() {
	dlog.Info("Successfully updated!")
}

// Delete - Database delete operation
func (database *Database) Delete() {
	dlog.Info("Successfully deleted!")
}

// Raw - To support cli interaction
func (database *Database) Raw(rawQuery string) {	
	dlog.Info("Successfully executed!")
}

// Close - explicitely closing the database connection
func (database *Database) Close() {
	database.db.Close()
}
