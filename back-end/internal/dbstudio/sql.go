package dbstudio

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// RowsSQL builds the JSON query used by the table editor. It fetches one row
// more than requested so the caller can report whether another page exists
// without counting the whole table.
func RowsSQL(schema, table, orderBy, direction, filterColumn, filterValue string, limit, offset int) (string, error) {
	if !ValidIdentifier(schema) || !ValidIdentifier(table) {
		return "", fmt.Errorf("invalid table name")
	}
	if limit < 1 || limit > 500 {
		return "", fmt.Errorf("limit must be between 1 and 500")
	}
	if offset < 0 {
		return "", fmt.Errorf("offset must not be negative")
	}
	if orderBy != "" && !ValidIdentifier(orderBy) {
		return "", fmt.Errorf("invalid order column")
	}
	if filterColumn != "" && !ValidIdentifier(filterColumn) {
		return "", fmt.Errorf("invalid filter column")
	}

	query := "SELECT * FROM " + QualifiedTable(schema, table)
	clauses := make([]string, 0, 2)
	if filterColumn != "" {
		clauses = append(clauses, QuoteIdent(filterColumn)+`::text ILIKE `+quoteLike(filterValue)+` ESCAPE '\'`)
	}
	if len(clauses) > 0 {
		query += " WHERE " + strings.Join(clauses, " AND ")
	}
	if orderBy != "" {
		if strings.EqualFold(direction, "desc") {
			direction = "DESC"
		} else {
			direction = "ASC"
		}
		query += " ORDER BY " + QuoteIdent(orderBy) + " " + direction
	}
	query += " LIMIT " + strconv.Itoa(limit+1) + " OFFSET " + strconv.Itoa(offset)

	return "SELECT COALESCE(jsonb_agg(row_to_json(t)), '[]'::jsonb) FROM (" + query + ") AS t", nil
}

func quoteLike(value string) string {
	escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(value)
	return quoteString("%" + escaped + "%")
}

// InsertSQL returns an INSERT that yields the inserted rows as JSON.
func InsertSQL(schema, table string, values map[string]any) (string, error) {
	if !ValidIdentifier(schema) || !ValidIdentifier(table) {
		return "", fmt.Errorf("invalid table name")
	}
	if len(values) == 0 {
		return "", fmt.Errorf("values must not be empty")
	}
	columns := sortedKeys(values)
	quoted := make([]string, 0, len(columns))
	literals := make([]string, 0, len(columns))
	for _, column := range columns {
		if !ValidIdentifier(column) {
			return "", fmt.Errorf("invalid column %q", column)
		}
		literal, err := QuoteLiteral(values[column])
		if err != nil {
			return "", fmt.Errorf("invalid value for %s", column)
		}
		quoted = append(quoted, QuoteIdent(column))
		literals = append(literals, literal)
	}
	statement := "INSERT INTO " + QualifiedTable(schema, table) +
		" (" + strings.Join(quoted, ", ") + ") VALUES (" + strings.Join(literals, ", ") + ") RETURNING *"
	return jsonCTE(statement), nil
}

// UpdateSQL returns an UPDATE restricted by where, yielding changed rows as
// JSON. An empty WHERE is rejected so a UI bug cannot rewrite a whole table.
func UpdateSQL(schema, table string, values, where map[string]any) (string, error) {
	if !ValidIdentifier(schema) || !ValidIdentifier(table) {
		return "", fmt.Errorf("invalid table name")
	}
	if len(values) == 0 {
		return "", fmt.Errorf("values must not be empty")
	}
	if len(where) == 0 {
		return "", fmt.Errorf("a row key is required")
	}

	assignments := make([]string, 0, len(values))
	for _, column := range sortedKeys(values) {
		if !ValidIdentifier(column) {
			return "", fmt.Errorf("invalid column %q", column)
		}
		literal, err := QuoteLiteral(values[column])
		if err != nil {
			return "", fmt.Errorf("invalid value for %s", column)
		}
		assignments = append(assignments, QuoteIdent(column)+" = "+literal)
	}

	conditions := make([]string, 0, len(where))
	for _, column := range sortedKeys(where) {
		if !ValidIdentifier(column) {
			return "", fmt.Errorf("invalid key column %q", column)
		}
		if where[column] == nil {
			conditions = append(conditions, QuoteIdent(column)+" IS NULL")
			continue
		}
		literal, err := QuoteLiteral(where[column])
		if err != nil {
			return "", fmt.Errorf("invalid key value for %s", column)
		}
		conditions = append(conditions, QuoteIdent(column)+" = "+literal)
	}

	statement := "UPDATE " + QualifiedTable(schema, table) +
		" SET " + strings.Join(assignments, ", ") +
		" WHERE " + strings.Join(conditions, " AND ") + " RETURNING *"
	return jsonCTE(statement), nil
}

// DeleteSQL returns a DELETE restricted by where, yielding deleted rows as
// JSON.
func DeleteSQL(schema, table string, where map[string]any) (string, error) {
	if !ValidIdentifier(schema) || !ValidIdentifier(table) {
		return "", fmt.Errorf("invalid table name")
	}
	if len(where) == 0 {
		return "", fmt.Errorf("a row key is required")
	}
	conditions := make([]string, 0, len(where))
	for _, column := range sortedKeys(where) {
		if !ValidIdentifier(column) {
			return "", fmt.Errorf("invalid key column %q", column)
		}
		if where[column] == nil {
			conditions = append(conditions, QuoteIdent(column)+" IS NULL")
			continue
		}
		literal, err := QuoteLiteral(where[column])
		if err != nil {
			return "", fmt.Errorf("invalid key value for %s", column)
		}
		conditions = append(conditions, QuoteIdent(column)+" = "+literal)
	}
	statement := "DELETE FROM " + QualifiedTable(schema, table) +
		" WHERE " + strings.Join(conditions, " AND ") + " RETURNING *"
	return jsonCTE(statement), nil
}

func jsonCTE(statement string) string {
	return "WITH changed AS (" + statement + `)
SELECT COALESCE(jsonb_agg(row_to_json(t)), '[]'::jsonb)
FROM (SELECT * FROM changed LIMIT 1001) AS t`
}

func sortedKeys(values map[string]any) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
