package mysqldb

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"

	"github.com/jonbaldie/myrest/internal/readquery"
	"github.com/jonbaldie/myrest/internal/schemacache"
)

// sqlParts holds one parameterized SQL statement and its arguments.
type sqlParts struct {
	statement string
	args      []any
	columns   []string // output column names in result order
}

func buildSelect(table schemacache.Table, query readquery.Query) (sqlParts, error) {
	columns, err := resolveColumns(table, query)
	if err != nil {
		return sqlParts{}, err
	}
	where, args, err := buildWhere(table, query)
	if err != nil {
		return sqlParts{}, err
	}
	order, err := buildOrder(table, query.Order)
	if err != nil {
		return sqlParts{}, err
	}
	return sqlParts{
		statement: selectSQL(table, columns, where, order, query),
		args:      args,
		columns:   outputNames(columns),
	}, nil
}

func selectSQL(
	table schemacache.Table,
	columns []resolvedColumn,
	where, order string,
	query readquery.Query,
) string {
	statement := fmt.Sprintf(
		"SELECT %s FROM %s.%s",
		selectList(columns),
		quoteIdentifier(table.ID.Database),
		quoteIdentifier(table.ID.Name),
	)
	if where != "" {
		statement += " WHERE " + where
	}
	if group := groupBySQL(columns); group != "" {
		statement += " GROUP BY " + group
	}
	if order != "" {
		statement += " ORDER BY " + order
	}
	return statement + pageSQL(query)
}

func hasAggregate(columns []resolvedColumn) bool {
	for _, column := range columns {
		if column.Aggregate {
			return true
		}
	}
	return false
}

// groupBySQL lists non-aggregate select expressions when any aggregate is present.
func groupBySQL(columns []resolvedColumn) string {
	if !hasAggregate(columns) {
		return ""
	}
	var groups []string
	for _, column := range columns {
		if column.Aggregate {
			continue
		}
		groups = append(groups, column.Expr)
	}
	return strings.Join(groups, ", ")
}

func selectList(columns []resolvedColumn) string {
	quoted := make([]string, len(columns))
	for i, column := range columns {
		quoted[i] = column.Expr
		if column.Alias != "" {
			quoted[i] += " AS " + quoteIdentifier(column.Alias)
		}
	}
	return strings.Join(quoted, ", ")
}

func outputNames(columns []resolvedColumn) []string {
	names := make([]string, len(columns))
	for i, column := range columns {
		if column.Alias != "" {
			names[i] = column.Alias
			continue
		}
		names[i] = column.Output
	}
	return names
}

func pageSQL(query readquery.Query) string {
	limit := query.EffectiveLimit()
	if limit == nil && query.Offset == 0 {
		return ""
	}
	// MySQL needs LIMIT with OFFSET. When the client gives only offset, use
	// the largest unsigned 64-bit limit so the page still starts at offset.
	if limit == nil {
		return " LIMIT 18446744073709551615 OFFSET " + strconv.FormatUint(query.Offset, 10)
	}
	suffix := " LIMIT " + strconv.FormatUint(*limit, 10)
	if query.Offset > 0 {
		suffix += " OFFSET " + strconv.FormatUint(query.Offset, 10)
	}
	return suffix
}

func countSQL(table schemacache.Table, columns []resolvedColumn, where string) string {
	if !hasAggregate(columns) {
		statement := fmt.Sprintf(
			"SELECT COUNT(*) FROM %s.%s",
			quoteIdentifier(table.ID.Database),
			quoteIdentifier(table.ID.Name),
		)
		if where != "" {
			statement += " WHERE " + where
		}
		return statement
	}
	group := groupBySQL(columns)
	if group == "" {
		statement := fmt.Sprintf(
			"SELECT COUNT(*) FROM (SELECT COUNT(*) FROM %s.%s",
			quoteIdentifier(table.ID.Database),
			quoteIdentifier(table.ID.Name),
		)
		if where != "" {
			statement += " WHERE " + where
		}
		return statement + ") AS `_myrest_count`"
	}
	statement := fmt.Sprintf(
		"SELECT COUNT(*) FROM (SELECT 1 FROM %s.%s",
		quoteIdentifier(table.ID.Database),
		quoteIdentifier(table.ID.Name),
	)
	if where != "" {
		statement += " WHERE " + where
	}
	return statement + " GROUP BY " + group + ") AS `_myrest_count`"
}

func buildCount(table schemacache.Table, query readquery.Query) (sqlParts, error) {
	columns, err := resolveColumns(table, query)
	if err != nil {
		return sqlParts{}, err
	}
	where, args, err := buildWhere(table, query)
	if err != nil {
		return sqlParts{}, err
	}
	return sqlParts{
		statement: countSQL(table, columns, where),
		args:      args,
	}, nil
}

type resolvedColumn struct {
	Expr      string
	Output    string
	Alias     string
	Aggregate bool
}

func resolveColumns(table schemacache.Table, query readquery.Query) ([]resolvedColumn, error) {
	asked := query.Columns
	if len(asked) == 0 {
		if !query.SelectAll && len(query.Embeds) > 0 {
			// Only embeds: join columns should already be injected into Columns.
			return []resolvedColumn{}, nil
		}
		return starColumns(table, nil), nil
	}
	out := make([]resolvedColumn, 0, len(asked))
	named := namedResults(asked)
	for _, column := range asked {
		if column.Star {
			expanded := starColumns(table, named)
			for _, resolved := range expanded {
				named[resolved.Output] = true
			}
			out = append(out, expanded...)
			continue
		}
		resolved, err := resolveColumn(table, column)
		if err != nil {
			return nil, err
		}
		out = append(out, resolved)
	}
	return out, nil
}

// starColumns lists every table column in catalog order, except the names in
// skip.
func starColumns(table schemacache.Table, skip map[string]bool) []resolvedColumn {
	out := make([]resolvedColumn, 0, len(table.Columns))
	for _, column := range table.Columns {
		if skip[column.Name] {
			continue
		}
		out = append(out, resolvedColumn{
			Expr:   quoteIdentifier(column.Name),
			Output: column.Name,
		})
	}
	return out
}

// namedResults holds the result names of the named columns, which a * part
// beside them does not repeat.
func namedResults(columns []readquery.Column) map[string]bool {
	named := map[string]bool{}
	for _, column := range columns {
		if !column.Star {
			named[column.ResultName()] = true
		}
	}
	return named
}

func resolveColumn(table schemacache.Table, column readquery.Column) (resolvedColumn, error) {
	if column.Agg == readquery.AggCount && column.Name == "" && column.Path == nil {
		return resolvedColumn{
			Expr:      "COUNT(*)",
			Output:    column.ResultName(),
			Alias:     aggregateAlias(column),
			Aggregate: true,
		}, nil
	}
	expr, err := columnExpr(table, column.Name, column.Path)
	if err != nil {
		return resolvedColumn{}, err
	}
	if column.Agg != "" {
		return resolvedColumn{
			Expr:      aggregateExpr(column.Agg, expr),
			Output:    column.ResultName(),
			Alias:     aggregateAlias(column),
			Aggregate: true,
		}, nil
	}
	output := column.Name
	if column.Path != nil {
		output = defaultJSONOutputName(column.Path)
	}
	return resolvedColumn{Expr: expr, Output: output, Alias: column.Alias}, nil
}

func aggregateExpr(agg readquery.Aggregate, expr string) string {
	return strings.ToUpper(string(agg)) + "(" + expr + ")"
}

// aggregateAlias forces a result name for aggregates. Without AS, MySQL labels
// COUNT(*) as COUNT(*) and SUM(`id`) as SUM(`id`).
func aggregateAlias(column readquery.Column) string {
	if column.Alias != "" {
		return column.Alias
	}
	return string(column.Agg)
}

func defaultJSONOutputName(path *readquery.JSONPath) string {
	last := path.Steps[len(path.Steps)-1]
	if last.IsIndex {
		return strconv.Itoa(last.Index)
	}
	return last.Key
}

func columnExpr(table schemacache.Table, name string, path *readquery.JSONPath) (string, error) {
	column, ok := tableColumn(table, name)
	if !ok {
		return "", unknownColumn(name)
	}
	if path == nil {
		return quoteIdentifier(name), nil
	}
	if !isJSONDataType(column.DataType) {
		return "", readquery.UnsupportedFeature{
			Message: "JSON path on a non-JSON column is not available with MySQL",
		}
	}
	return jsonPathSQL(name, path), nil
}

func tableColumn(table schemacache.Table, name string) (schemacache.Column, bool) {
	for _, column := range table.Columns {
		if column.Name == name {
			return column, true
		}
	}
	return schemacache.Column{}, false
}

func isJSONDataType(dataType string) bool {
	return strings.EqualFold(dataType, "json")
}

func jsonPathSQL(column string, path *readquery.JSONPath) string {
	op := "->"
	if path.AsText {
		op = "->>"
	}
	return quoteIdentifier(column) + op + "'" + mysqlJSONPath(path) + "'"
}

func mysqlJSONPath(path *readquery.JSONPath) string {
	var b strings.Builder
	b.WriteString("$")
	for _, step := range path.Steps {
		if step.IsIndex {
			b.WriteString("[")
			b.WriteString(strconv.Itoa(step.Index))
			b.WriteString("]")
		} else {
			b.WriteString(".")
			b.WriteString(step.Key)
		}
	}
	return b.String()
}

func unknownColumn(name string) error {
	return readquery.ColumnNotFound{Name: name}
}

func buildOrder(table schemacache.Table, orders []readquery.Order) (string, error) {
	if len(orders) == 0 {
		return "", nil
	}
	parts := make([]string, 0, len(orders))
	for _, order := range orders {
		expr, err := columnExpr(table, order.Column, order.Path)
		if err != nil {
			return "", err
		}
		part := expr + " ASC"
		if order.Desc {
			part = expr + " DESC"
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, ", "), nil
}

func buildWhere(table schemacache.Table, query readquery.Query) (string, []any, error) {
	var buf bytes.Buffer
	var args []any
	count := 0
	for _, filter := range query.Filters {
		sql, filterArgs, err := filterSQL(table, filter)
		if err != nil {
			return "", nil, err
		}
		if count > 0 {
			buf.WriteString(" AND ")
		}
		buf.WriteString(sql)
		args = append(args, filterArgs...)
		count++
	}
	for _, group := range query.Groups {
		sepMark := buf.Len()
		if count > 0 {
			buf.WriteString(" AND ")
		}
		written, err := writeGroupSQL(&buf, &args, table, group)
		if err != nil {
			return "", nil, err
		}
		if !written {
			buf.Truncate(sepMark)
			continue
		}
		count++
	}
	if count == 0 {
		return "", nil, nil
	}
	return buf.String(), args, nil
}

func writeGroupSQL(
	buf *bytes.Buffer,
	args *[]any,
	table schemacache.Table,
	group readquery.Group,
) (bool, error) {
	mark := buf.Len()
	if group.Negated {
		buf.WriteString("NOT ")
	}
	buf.WriteByte('(')
	joiner := groupJoiner(group.Or)
	count, err := writeGroupFilters(buf, args, table, group.Filters, joiner)
	if err != nil {
		return false, err
	}
	count, err = writeNestedGroups(buf, args, table, group.Groups, joiner, count)
	if err != nil {
		return false, err
	}
	if count == 0 {
		buf.Truncate(mark)
		return false, nil
	}
	buf.WriteByte(')')
	return true, nil
}

func groupJoiner(or bool) string {
	if or {
		return " OR "
	}
	return " AND "
}

func writeGroupFilters(
	buf *bytes.Buffer,
	args *[]any,
	table schemacache.Table,
	filters []readquery.Filter,
	joiner string,
) (int, error) {
	count := 0
	for _, filter := range filters {
		sql, filterArgs, err := filterSQL(table, filter)
		if err != nil {
			return 0, err
		}
		if count > 0 {
			buf.WriteString(joiner)
		}
		buf.WriteString(sql)
		*args = append(*args, filterArgs...)
		count++
	}
	return count, nil
}

func writeNestedGroups(
	buf *bytes.Buffer,
	args *[]any,
	table schemacache.Table,
	groups []readquery.Group,
	joiner string,
	count int,
) (int, error) {
	for _, nested := range groups {
		sepMark := buf.Len()
		if count > 0 {
			buf.WriteString(joiner)
		}
		written, err := writeGroupSQL(buf, args, table, nested)
		if err != nil {
			return 0, err
		}
		if !written {
			buf.Truncate(sepMark)
			continue
		}
		count++
	}
	return count, nil
}
