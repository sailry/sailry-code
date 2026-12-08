package desktop

import (
	"encoding/hex"
	"encoding/json"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

var (
	sqlIntRe  = regexp.MustCompile(`^-?\d+$`)
	sqlRealRe = regexp.MustCompile(`^[+\-.eE\d]+$`)
)

func profileEngine(profile protocol.DatabaseProfile) string {
	if profile.Connection.Kind == "sqlite" {
		return string(protocol.DatabaseEngineSqlite)
	}
	if net, ok := protocol.DataAs[protocol.DatabaseConnectionNetworkPayload](profile.Connection.Data); ok {
		return string(net.Engine)
	}
	if sock, ok := protocol.DataAs[protocol.DatabaseConnectionSocketPayload](profile.Connection.Data); ok {
		return string(sock.Engine)
	}
	if sshConn, ok := protocol.DataAs[protocol.DatabaseConnectionSshPayload](profile.Connection.Data); ok {
		return string(sshConn.Engine)
	}
	return ""
}

func sqlIdentifier(engine, value string) string {
	quote := `"`
	if engine == string(protocol.DatabaseEngineMysql) {
		quote = "`"
	}
	return quote + strings.ReplaceAll(value, quote, quote+quote) + quote
}

func sqlTableName(engine string, table protocol.DatabaseTable) string {
	return sqlIdentifier(engine, table.Schema) + "." + sqlIdentifier(engine, table.Name)
}

func databaseBlobBytes(data any) ([]byte, bool) {
	switch v := data.(type) {
	case []byte:
		return v, true
	case *[]byte:
		if v != nil {
			return *v, true
		}
		return nil, false
	}
	rv := reflect.ValueOf(data)
	if !rv.IsValid() {
		return nil, false
	}
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return nil, false
		}
		rv = rv.Elem()
	}
	if rv.Kind() == reflect.Slice && rv.Type().Elem().Kind() == reflect.Uint8 {
		return rv.Bytes(), true
	}
	return nil, false
}

func formatCell(cell protocol.DatabaseValue) string {
	switch cell.Kind {
	case "null":
		return "NULL"
	case "integer":
		if n, ok := protocol.DataAs[int64](cell.Data); ok {
			return strconv.FormatInt(n, 10)
		}
		if s, ok := protocol.DataAs[string](cell.Data); ok {
			return s
		}
		return ""
	case "real", "text":
		if s, ok := protocol.DataAs[string](cell.Data); ok {
			return s
		}
		return ""
	case "blob":
		if b, ok := databaseBlobBytes(cell.Data); ok {
			return hex.EncodeToString(b)
		}
		return ""
	default:
		return ""
	}
}

func formatCellPreview(cell protocol.DatabaseValue) string {
	if cell.Kind == "blob" {
		if b, ok := databaseBlobBytes(cell.Data); ok && len(b) > 256 {
			return hex.EncodeToString(b[:256]) + "…"
		}
	}
	return formatCell(cell)
}

func formatRowsTSV(rows [][]protocol.DatabaseValue) string {
	lines := make([]string, len(rows))
	for i, row := range rows {
		parts := make([]string, len(row))
		for j, val := range row {
			text := formatCell(val)
			if strings.ContainsAny(text, "\t\n\r\"") {
				text = `"` + strings.ReplaceAll(text, `"`, `""`) + `"`
			}
			parts[j] = text
		}
		lines[i] = strings.Join(parts, "\t")
	}
	return strings.Join(lines, "\n")
}

func sqlLiteral(engine string, cell protocol.DatabaseValue) (string, bool) {
	switch cell.Kind {
	case "null":
		return "NULL", true
	case "integer":
		text := formatCell(cell)
		if !sqlIntRe.MatchString(text) {
			return "", false
		}
		return text, true
	case "real":
		text, ok := protocol.DataAs[string](cell.Data)
		if !ok || text == "" || !sqlRealRe.MatchString(text) {
			return "", false
		}
		f, err := strconv.ParseFloat(text, 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return "", false
		}
		return text, true
	case "text":
		text, ok := protocol.DataAs[string](cell.Data)
		if !ok {
			return "", false
		}
		if engine == string(protocol.DatabaseEngineMysql) && strings.ContainsAny(text, "\\\x00") {
			return "CONVERT(X'" + hex.EncodeToString([]byte(text)) + "' USING utf8mb4)", true
		}
		if engine == string(protocol.DatabaseEnginePostgres) {
			if strings.ContainsRune(text, 0) {
				return "", false
			}
			escaped := strings.ReplaceAll(strings.ReplaceAll(text, `\`, `\\`), `'`, `''`)
			return "E'" + escaped + "'", true
		}
		if engine == string(protocol.DatabaseEngineSqlite) && strings.ContainsRune(text, 0) {
			return "CAST(X'" + hex.EncodeToString([]byte(text)) + "' AS TEXT)", true
		}
		return "'" + strings.ReplaceAll(text, "'", "''") + "'", true
	case "blob":
		b, ok := databaseBlobBytes(cell.Data)
		if !ok {
			return "", false
		}
		if engine == string(protocol.DatabaseEnginePostgres) {
			return "decode('" + hex.EncodeToString(b) + "', 'hex')", true
		}
		return "X'" + hex.EncodeToString(b) + "'", true
	default:
		return "", false
	}
}

func sqlPrimaryKeys(engine string, table protocol.DatabaseTable) (string, bool) {
	name, ok := sqlLiteral(engine, protocol.DatabaseValue{Kind: "text", Data: table.Name})
	if !ok {
		return "", false
	}
	schema, ok := sqlLiteral(engine, protocol.DatabaseValue{Kind: "text", Data: table.Schema})
	if !ok {
		return "", false
	}
	switch engine {
	case string(protocol.DatabaseEngineSqlite):
		return "SELECT name FROM pragma_table_info(" + name + ", " + schema + ") WHERE pk > 0 ORDER BY pk", true
	case string(protocol.DatabaseEngineMysql):
		return "SELECT COLUMN_NAME FROM information_schema.KEY_COLUMN_USAGE WHERE TABLE_SCHEMA = " + schema + " AND TABLE_NAME = " + name + " AND CONSTRAINT_NAME = 'PRIMARY' ORDER BY ORDINAL_POSITION", true
	default:
		return "SELECT a.attname FROM pg_catalog.pg_index i JOIN pg_catalog.pg_class c ON c.oid = i.indrelid JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace JOIN LATERAL unnest(i.indkey) WITH ORDINALITY AS k(attnum, ord) ON k.ord <= i.indnkeyatts JOIN pg_catalog.pg_attribute a ON a.attrelid = c.oid AND a.attnum = k.attnum WHERE i.indisprimary AND n.nspname = " + schema + " AND c.relname = " + name + " ORDER BY k.ord", true
	}
}

func sqlStatement(engine string, table protocol.DatabaseTable, keys, columns []string, row []protocol.DatabaseValue, kind string) (string, bool) {
	if len(columns) == 0 || len(columns) != len(row) || (kind != "insert" && kind != "update" && kind != "delete") {
		return "", false
	}
	target := sqlTableName(engine, table)
	values := make([]string, len(row))
	names := make([]string, len(columns))
	for i := range row {
		lit, ok := sqlLiteral(engine, row[i])
		if !ok {
			return "", false
		}
		values[i] = lit
		names[i] = sqlIdentifier(engine, columns[i])
	}
	if kind == "insert" {
		return "INSERT INTO " + target + " (" + strings.Join(names, ", ") + ") VALUES (" + strings.Join(values, ", ") + ");", true
	}
	if len(keys) == 0 {
		return "", false
	}
	predicates := make([]string, 0, len(keys))
	for _, key := range keys {
		index := slices.Index(columns, key)
		if index < 0 || row[index].Kind == "null" {
			return "", false
		}
		predicates = append(predicates, names[index]+" = "+values[index])
	}
	where := strings.Join(predicates, " AND ")
	if kind == "delete" {
		return "DELETE FROM " + target + " WHERE " + where + ";", true
	}
	assignments := make([]string, 0, len(columns))
	for i, column := range columns {
		if !slices.Contains(keys, column) {
			assignments = append(assignments, names[i]+" = "+values[i])
		}
	}
	if len(assignments) == 0 {
		return "", false
	}
	return "UPDATE " + target + " SET " + strings.Join(assignments, ", ") + " WHERE " + where + ";", true
}

func sqlStatements(engine string, table protocol.DatabaseTable, keys, columns []string, rows [][]protocol.DatabaseValue, kind string) (string, bool) {
	if len(rows) == 0 {
		return "", false
	}
	stmts := make([]string, len(rows))
	for i, row := range rows {
		stmt, ok := sqlStatement(engine, table, keys, columns, row, kind)
		if !ok {
			return "", false
		}
		stmts[i] = stmt
	}
	if kind != "delete" || len(stmts) == 1 {
		return strings.Join(stmts, "\n"), true
	}
	prefix := "DELETE FROM " + sqlTableName(engine, table) + " WHERE "
	clauses := make([]string, len(stmts))
	for i, stmt := range stmts {
		clauses[i] = "(" + strings.TrimSuffix(strings.TrimPrefix(stmt, prefix), ";") + ")"
	}
	return prefix + strings.Join(clauses, " OR ") + ";", true
}

func sqlStructure(engine string, table protocol.DatabaseTable) (string, bool) {
	name, ok := sqlLiteral(engine, protocol.DatabaseValue{Kind: "text", Data: table.Name})
	if !ok {
		return "", false
	}
	schema, ok := sqlLiteral(engine, protocol.DatabaseValue{Kind: "text", Data: table.Schema})
	if !ok {
		return "", false
	}
	switch engine {
	case string(protocol.DatabaseEngineSqlite):
		return `SELECT name, type, "notnull", dflt_value, pk, hidden FROM pragma_table_xinfo(` + name + `, ` + schema + `) ORDER BY cid`, true
	case string(protocol.DatabaseEngineMysql):
		return "SELECT COLUMN_NAME AS `Field`, COLUMN_TYPE AS `Type`, COLLATION_NAME AS `Collation`, IS_NULLABLE AS `Null`, COLUMN_KEY AS `Key`, COLUMN_DEFAULT AS `Default`, EXTRA AS `Extra`, COLUMN_COMMENT AS `Comment` FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = " + schema + " AND TABLE_NAME = " + name + " ORDER BY ORDINAL_POSITION", true
	default:
		return "SELECT column_name, data_type, udt_name, is_nullable, column_default, is_identity, identity_generation, is_generated, generation_expression FROM information_schema.columns WHERE table_schema = " + schema + " AND table_name = " + name + " ORDER BY ordinal_position", true
	}
}

func sqlDefinition(engine string, table protocol.DatabaseTable) (string, bool) {
	if engine == string(protocol.DatabaseEnginePostgres) {
		return "", false
	}
	if engine == string(protocol.DatabaseEngineMysql) {
		return "SHOW CREATE TABLE " + sqlTableName(engine, table), true
	}
	name, ok := sqlLiteral(engine, protocol.DatabaseValue{Kind: "text", Data: table.Name})
	if !ok {
		return "", false
	}
	return "SELECT sql FROM " + sqlIdentifier(engine, table.Schema) + ".sqlite_schema WHERE type IN ('table', 'view') AND name = " + name, true
}

func sqlDefinitionText(engine string, result protocol.DatabaseResultSet) (string, bool) {
	if result.Truncated || len(result.Rows) != 1 {
		return "", false
	}
	col := 0
	if engine == string(protocol.DatabaseEngineMysql) {
		col = 1
	}
	if len(result.Rows[0]) <= col {
		return "", false
	}
	cell := result.Rows[0][col]
	if cell.Kind != "text" {
		return "", false
	}
	text, ok := protocol.DataAs[string](cell.Data)
	if !ok || strings.TrimSpace(text) == "" {
		return "", false
	}
	return text, true
}

func cloneProfile(profile protocol.DatabaseProfile) protocol.DatabaseProfile {
	body, err := json.Marshal(profile)
	if err != nil {
		return profile
	}
	var out protocol.DatabaseProfile
	if err := json.Unmarshal(body, &out); err != nil {
		return profile
	}
	return out
}

func profilesEqual(a, b protocol.DatabaseProfile) bool {
	ab, errA := json.Marshal(a)
	bb, errB := json.Marshal(b)
	return errA == nil && errB == nil && string(ab) == string(bb)
}
