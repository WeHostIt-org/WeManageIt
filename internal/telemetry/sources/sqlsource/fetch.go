package sqlsource

import (
	"context"
	"database/sql"

	"wemanageit/internal/telemetry/model"
)

// Querier runs a query: a *sql.Tx, *sql.Conn or *sql.DB.
type Querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// Fetch runs a statement through database/sql and reads at most MaxRows
// rows. fieldType maps the driver's column type name to a frame type;
// convert, when set, adjusts a raw value of a column (by type name) before
// it is stored. Past the limit the query's context is cancelled, so the
// driver drops the rest instead of reading it.
func Fetch(ctx context.Context, q Querier, query string, fieldType func(string) model.FieldType, convert func(typeName string, v any) any, args ...any) (*Result, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cts, err := rows.ColumnTypes()
	if err != nil {
		return nil, err
	}
	res := &Result{Columns: make([]Column, len(cts))}
	typeNames := make([]string, len(cts))
	for i, ct := range cts {
		typeNames[i] = ct.DatabaseTypeName()
		res.Columns[i] = Column{Name: ct.Name(), Type: fieldType(typeNames[i])}
	}
	for rows.Next() {
		if len(res.Rows) >= MaxRows {
			res.Truncated = true
			break
		}
		vals := make([]any, len(cts))
		ptrs := make([]any, len(cts))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		if convert != nil {
			for i := range vals {
				vals[i] = convert(typeNames[i], vals[i])
			}
		}
		res.Rows = append(res.Rows, vals)
	}
	if res.Truncated {
		cancel()
		return res, nil
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return res, nil
}
