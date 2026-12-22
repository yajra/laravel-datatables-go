package datatables

import (
	"context"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"
)

// Both native Laravel builders are immutable. Keeping the concrete builder
// through Get preserves scopes, selected connections and eager loading.
type builder[Q any] interface {
	Count(context.Context) (int, error)
	ToSQL(context.Context) (string, []any, error)
	Scope(func(Q) Q) Q
	WhereGroup(func(Q) Q) Q
	OrWhereGroup(func(Q) Q) Q
	Where(string, string, any) Q
	WhereIn(string, any) Q
	WhereNotIn(string, any) Q
	WhereNull(string) Q
	WhereNotNull(string) Q
	WhereExists(*db.Query) Q
	WhereNotExists(*db.Query) Q
	WhereDate(string, string, any) Q
	WhereNotLike(string, string, bool) Q
	WhereLike(string, string, bool) Q
	OrWhereLike(string, string, bool) Q
	Reorder() Q
	OrderByDirection(string, db.Direction) Q
	OrderBySub(*db.Query) Q
	OrderBySubDesc(*db.Query) Q
	OrderByRaw(string, ...any) Q
	Limit(int) Q
	Offset(int) Q
}

// SQLTable exposes hooks on the caller's own *db.Query or *model.Builder.
// Configure these hooks before chaining the common Table formatting methods.
type SQLTable[T any, Q builder[Q]] struct {
	*Table[T]
	base          Q
	get           func(Q, context.Context) ([]T, error)
	modelTable    string
	selected      projection
	nullsLast     bool
	relations     map[string]*relation
	paneFilters   map[string]func(Q, []any) Q
	filters       map[string]func(Q, string) Q
	orders        map[string]func(Q, db.Direction) Q
	filter, order func(Q) Q
	withQuery     map[string]func(context.Context, Q) (any, error)
}

// Query scans only the requested page into structs of type T.
func (d *DataTables) Query[T any](query *db.Query) *SQLTable[T, *db.Query] {
	return sqlTable(d, query, func(q *db.Query, ctx context.Context) ([]T, error) { return q.Get[T](ctx) })
}

// Model keeps the query on Laravel's model builder, including eager loads.
func (d *DataTables) Model[T any](query *model.Builder[T]) *SQLTable[T, *model.Builder[T]] {
	s := sqlTable(d, query, (*model.Builder[T]).Get)
	s.modelTable = db.TableName(reflect.TypeFor[T]().Name())
	if named, ok := any(new(T)).(interface{ TableName() string }); ok {
		s.modelTable = named.TableName()
	}
	return s
}

func sqlTable[T any, Q builder[Q]](d *DataTables, query Q, get func(Q, context.Context) ([]T, error)) *SQLTable[T, Q] {
	s := &SQLTable[T, Q]{Table: newTable[T](d), base: query, get: get,
		filters:   make(map[string]func(Q, string) Q),
		orders:    make(map[string]func(Q, db.Direction) Q),
		withQuery: make(map[string]func(context.Context, Q) (any, error)),
	}
	s.fetch = s.execute
	return s
}

func (s *SQLTable[T, Q]) Columns(columns ...Column) *SQLTable[T, Q] {
	s.Table.Columns(columns...)
	return s
}

// FilterColumn receives an unmodified term for both global and column search.
// The returned conditions are grouped to keep ORs inside the caller's scope.
func (s *SQLTable[T, Q]) FilterColumn(name string, fn func(Q, string) Q) *SQLTable[T, Q] {
	s.filters[s.columnName(name, s.modelTable)] = fn
	return s
}

func (s *SQLTable[T, Q]) OrderColumn(name string, fn func(Q, db.Direction) Q) *SQLTable[T, Q] {
	s.orders[s.columnName(name, s.modelTable)] = fn
	return s
}

// Filter applies a custom scope before column filters. Set global to true
// to also run the standard global search.
func (s *SQLTable[T, Q]) Filter(fn func(Q) Q, global bool) *SQLTable[T, Q] {
	s.filter = fn
	s.skipFilter = !global
	return s
}

// OrderByNullsLast places nulls after non-null values in either direction.
// Custom order callbacks keep control of their own null ordering.
func (s *SQLTable[T, Q]) OrderByNullsLast() *SQLTable[T, Q] {
	s.nullsLast = true
	return s
}

// Order replaces both existing and requested order clauses.
func (s *SQLTable[T, Q]) Order(fn func(Q) Q) *SQLTable[T, Q] {
	s.order = fn
	return s
}

// WithQuery adds response metadata computed using the final page query.
func (s *SQLTable[T, Q]) WithQuery(key string, fn func(context.Context, Q) (any, error)) *SQLTable[T, Q] {
	s.withQuery[key] = fn
	return s
}

var identifier = regexp.MustCompile(`^[\p{L}_][\p{L}\p{N}_]*(\.[\p{L}_][\p{L}\p{N}_]*)*$`)

// Laravel treats a misspelled model column as a programming error. Resolve
// browser input against actual model fields before passing it to the builder.
func (s *SQLTable[T, Q]) sqlFields() ([]field, error) {
	fields := s.fields(s.modelTable)
	var known map[string]bool
	if s.modelTable != "" {
		known = make(map[string]bool)
		for _, f := range db.Fields(reflect.TypeFor[T]()) {
			known[f.Column] = true
			known[s.modelTable+"."+f.Column] = true
		}
	} else if q, ok := any(s.base).(*db.Query); ok && (len(fields) > 0 || len(s.panes) > 0) {
		// Query.On can override the request connection. Capture it while
		// compiling a copy so wildcard metadata comes from the same database.
		ctx := s.ctx
		sql, _, err := q.WhereGroupOn(func(conn *db.DB, group *db.Query) *db.Query {
			ctx = conn.Context(s.ctx)
			return group
		}).ToSQL(s.ctx)
		if err != nil {
			return nil, err
		}
		s.selected = parseProjection(sql, db.From(ctx).Dialect())
		if s.selected.root != "" && (len(s.panes) > 0 || slices.ContainsFunc(fields, func(f field) bool {
			return (f.searchable || f.orderable) && s.selected.needsQualifier(f.name)
		})) {
			if err := s.selected.qualifyRoot(ctx); err != nil {
				return nil, err
			}
		}
	}
	for i := range fields {
		f := &fields[i]
		if !f.searchable && !f.orderable {
			continue
		}
		f.name = s.selected.key(f.name)
		if !s.config.whitelisted(f.name, f.data, len(s.columns) > 0) {
			f.searchable, f.orderable = false, false
			continue
		}
		source, allowed := s.source(f.name)
		f.source = source
		real := known == nil || known[f.name]
		if len(s.columns) > 0 && strings.Contains(f.name, ".") && !strings.HasPrefix(f.name, s.modelTable+".") {
			// A developer-defined column may name a table joined by the app.
			real = true
		}
		if s.relation(f.name) != nil {
			real = true
		}
		if slices.ContainsFunc(s.adds, func(c change[T]) bool { return c.key == f.name }) {
			real = false
		}
		automatic := allowed && s.config.allows(f.name, f.data, len(s.columns) > 0)
		// A literal selection alias can contain brackets. The resolved source
		// is the identifier that the SQL builder will use.
		if automatic && !identifier.MatchString(f.source) {
			return nil, web.Errorf(400, "Invalid column name: %s", f.name)
		}
		f.searchable = f.searchable && (real && automatic || s.filters[f.name] != nil)
		f.orderable = f.orderable && (real && automatic || s.orders[f.name] != nil)
		if f.searchable && f.search.Regex && f.search.term() != "" && s.filters[f.name] == nil {
			return nil, web.Errorf(400, "Regular expression search requires a collection or a custom SQL filter")
		}
	}
	return fields, nil
}

func (s *SQLTable[T, Q]) execute(export bool) ([]T, error) {
	fields, err := s.sqlFields()
	if err != nil {
		return nil, err
	}
	q := s.base
	if !export && !s.skipTotal && s.total == nil {
		total, err := q.Count(s.ctx)
		if err != nil {
			return nil, err
		}
		s.SetTotalRecords(total)
	}
	q, changed := s.applyFilters(q, fields)
	if !export {
		if s.filtered == nil {
			if !changed && !s.skipTotal {
				s.filtered = s.total
			} else {
				filtered, err := q.Count(s.ctx)
				if err != nil {
					return nil, err
				}
				s.SetFilteredRecords(filtered)
			}
		}
		if s.skipTotal {
			s.total = s.filtered
		}
	}
	filtered := q
	sorting, err := s.relationSorting(q, fields)
	if err != nil {
		return nil, err
	}
	q = s.applyOrdering(q, fields, &sorting)
	if !export {
		if start, length := s.input.bounds(s.config.MaxLength); !s.skipPaging && length > 0 {
			q = q.Offset(max(0, start)).Limit(length)
		}
	}
	var restoreOrder func([]T) []T
	if len(sorting.values) > 0 {
		q, restoreOrder, err = s.distinctPage(filtered, q, sorting)
		if err != nil {
			return nil, err
		}
	}
	if !export {
		for key, fn := range s.withQuery {
			value, err := fn(s.ctx, q)
			if err != nil {
				return nil, err
			}
			s.extras[key] = value
		}
	}
	rows, err := s.get(q, s.ctx)
	if err == nil && restoreOrder != nil {
		rows = restoreOrder(rows)
	}
	return rows, err
}

func (c Config) pattern(term string) string {
	if c.StartsWith {
		return term + "%"
	}
	if c.UseWildcards {
		term = strings.Join(strings.Split(term, ""), "%")
	}
	if c.Smart {
		return "%" + term + "%"
	}
	return term
}

func (s *SQLTable[T, Q]) applyFilters(q Q, fields []field) (Q, bool) {
	changed := false
	if !s.skipFilter && slices.ContainsFunc(fields, func(f field) bool { return f.searchable }) {
		for _, term := range s.input.terms(s.config.MultiTerm) {
			pattern := s.config.pattern(term)
			q = q.Scope(func(group Q) Q {
				for _, f := range fields {
					if !f.searchable {
						continue
					}
					if fn := s.filters[f.name]; fn != nil {
						group = group.OrWhereGroup(func(inner Q) Q { return fn(inner, term) })
					} else if rel := s.relation(f.name); rel != nil {
						group = group.OrWhereGroup(func(inner Q) Q {
							return inner.WhereExists(rel.rows.WhereLike(f.source, pattern, !s.config.CaseInsensitive))
						})
					} else {
						group = group.OrWhereLike(f.source, pattern, !s.config.CaseInsensitive)
					}
				}
				return group
			})
			changed = true
		}
	}
	if s.filter != nil {
		q = q.Scope(s.filter)
		changed = true
	}
	for _, f := range fields {
		term := f.search.term()
		if !f.searchable || term == "" {
			continue
		}
		q = q.Scope(func(group Q) Q {
			if fn := s.filters[f.name]; fn != nil {
				return fn(group, term)
			}
			if rel := s.relation(f.name); rel != nil {
				return group.WhereExists(rel.rows.WhereLike(f.source, s.config.pattern(term), !s.config.CaseInsensitive))
			}
			return group.WhereLike(f.source, s.config.pattern(term), !s.config.CaseInsensitive)
		})
		changed = true
	}
	q, controls := s.applyControls(q, fields)
	return q, changed || controls
}

func (s *SQLTable[T, Q]) applyOrdering(q Q, fields []field, sorting *relationSort[Q]) Q {
	if s.order != nil {
		return s.order(q.Reorder())
	}
	ordered := false
	parentKey := ""
	for _, o := range s.input.Order {
		if o.Column < 0 || o.Column >= len(fields) || !fields[o.Column].orderable {
			continue
		}
		if !ordered {
			q = q.Reorder()
			ordered = true
		}
		direction := db.Desc
		if strings.EqualFold(o.Dir, "asc") {
			direction = db.Asc
		}
		name := fields[o.Column].name
		if fn := s.orders[name]; fn != nil {
			q = fn(q, direction)
		} else if rel := s.relation(name); rel != nil {
			q = s.orderRelation(q, rel, fields[o.Column].source, direction, fields, sorting)
			parentKey = rel.parentKey
		} else {
			name = fields[o.Column].source
			if s.nullsLast {
				// name has passed sqlFields. Quote each part for the active
				// database, including qualified and reserved column names.
				column := db.From(s.ctx).Dialect().Quote(name)
				q = q.OrderByRaw("case when " + column + " is null then 1 else 0 end")
			}
			q = q.OrderByDirection(name, direction)
		}
	}
	if parentKey != "" {
		q = q.OrderByDirection(parentKey, db.Asc)
	}
	return q
}
