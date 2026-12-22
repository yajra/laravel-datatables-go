package datatables

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"
)

type relation struct {
	rows      *db.Query
	parentKey string
	columns   map[string]string
}

// Relation exposes selected fields of a to-many relation to search and order.
// Give rows the same constraints as the eager load. Use qualified keys and a
// unique parent key. For example, "posts" with {"title": "p.title"} exposes
// "posts.title". A nested path may use a join or pivot in rows.
func (s *SQLTable[T, Q]) Relation(path string, rows *db.Query, foreignKey, parentKey string, columns map[string]string) *SQLTable[T, Q] {
	if s.relations == nil {
		s.relations = make(map[string]*relation)
	}
	// Group any top-level ORs before correlating the subquery to its parent.
	rows = rows.Reorder().Reselect().SelectRaw("1").Scope(func(q *db.Query) *db.Query {
		return q.WhereColumn(foreignKey, "=", parentKey)
	})
	s.relations[path] = &relation{rows: rows, parentKey: parentKey, columns: maps.Clone(columns)}
	return s
}

func (s *SQLTable[T, Q]) relation(name string) *relation {
	if s.relations != nil {
		if dot := strings.LastIndexByte(name, '.'); dot > 0 {
			return s.relations[name[:dot]]
		}
	}
	return nil
}

func (s *SQLTable[T, Q]) source(name string) (string, bool) {
	if rel := s.relation(name); rel != nil {
		source, ok := rel.columns[name[strings.LastIndexByte(name, '.')+1:]]
		return source, ok && !s.config.denied(source)
	}
	return s.selected.resolve(name, s.config)
}

func (s *SQLTable[T, Q]) relationControl(rel *relation, f field) func(Q) Q {
	filter := columnFilter[*db.Query](f, nil, s.config.CaseInsensitive)
	if filter == nil {
		return nil
	}
	control := f.control.Search
	empty := len(f.control.List) == 0 && (control.Logic == "empty" || control.Type == "date" && control.Logic == "notEqual")
	return func(q Q) Q {
		q = q.WhereExists(rel.rows.Scope(filter))
		if empty {
			q = q.OrWhereGroup(func(g Q) Q { return g.WhereNotExists(rel.rows) })
		}
		return q
	}
}

type relationSort[Q builder[Q]] struct {
	projectOn *db.DB
	values    []*db.Query
}

// Model builders can target a different connection from the request. Use the
// builder's compilation hook to resolve that connection without running SQL.
// A model's Select returns a subquery, which must be bound back to it.
func (s *SQLTable[T, Q]) relationSorting(q Q, fields []field) (relationSort[Q], error) {
	var sorting relationSort[Q]
	if len(s.relations) == 0 || s.order != nil {
		return sorting, nil
	}
	for _, order := range s.input.Order {
		if order.Column < 0 || order.Column >= len(fields) {
			continue
		}
		f := fields[order.Column]
		rel := s.relation(f.name)
		if !f.orderable || rel == nil || s.orders[f.name] != nil {
			continue
		}
		var conn *db.DB
		probe := rel.rows.WhereGroupOn(func(active *db.DB, rows *db.Query) *db.Query {
			conn = active
			return rows
		})
		sql, _, err := q.WhereExists(probe).ToSQL(s.ctx)
		if err != nil {
			return sorting, err
		}
		if conn != nil && conn.Dialect() == db.Postgres && parseProjection(sql, db.Postgres).distinct {
			sorting.projectOn = conn
		}
		break
	}
	return sorting, nil
}

func (s *relationSort[Q]) order(q Q, value *db.Query, dir db.Direction) Q {
	if s.projectOn != nil {
		name := sortAlias(len(s.values))
		s.values = append(s.values, value)
		if dir == db.Desc {
			return q.OrderByRaw(name + " desc")
		}
		return q.OrderByRaw(name + " asc")
	}
	if dir == db.Desc {
		return q.OrderBySubDesc(value)
	}
	return q.OrderBySub(value)
}

// A scalar subquery keeps the parent projection and cardinality unchanged.
// A column filter on this path also restricts which related rows may sort it.
func (s *SQLTable[T, Q]) orderRelation(q Q, rel *relation, source string, direction db.Direction, fields []field, sorting *relationSort[Q]) Q {
	rows := rel.rows.WhereNotNull(source)
	for _, f := range fields {
		if !f.searchable || s.relation(f.name) != rel || s.filters[f.name] != nil {
			continue
		}
		if term := f.search.term(); term != "" {
			rows = rows.WhereLike(f.source, s.config.pattern(term), !s.config.CaseInsensitive)
		}
		if filter := columnFilter[*db.Query](f, nil, s.config.CaseInsensitive); filter != nil {
			rows = rows.Scope(filter)
		}
	}
	if s.nullsLast {
		q = sorting.order(q, rows.Reselect().SelectRaw("case when count(*) > 0 then 1 else 0 end"), db.Desc)
	}
	return sorting.order(q, rows.Reselect(source).OrderByDirection(source, direction).Limit(1), direction)
}

func sortAlias(index int) string { return fmt.Sprintf("datatables_order_%d_value", index) }

// PostgreSQL requires DISTINCT order expressions to appear in the projection.
// Laravel model builders have a fixed projection, so select the ordered page
// first, then load only its keys through the original builder and eager loads.
func (s *SQLTable[T, Q]) distinctPage(filtered, ordered Q, sorting relationSort[Q]) (Q, func([]T) []T, error) {
	addValues := func(q *db.Query) *db.Query {
		for i, value := range sorting.values {
			q = q.SelectSub(value, sortAlias(i))
		}
		return q
	}
	if q, ok := any(ordered).(*db.Query); ok {
		if s.selected.wildcards["*"] && len(s.selected.sources) == 0 {
			q = q.Select("*")
		}
		return any(addValues(q)).(Q), nil, nil
	}
	var columns []string
	id, _ := reflect.TypeFor[T]().FieldByName("ID")
	var keyColumn string
	for _, field := range db.Fields(reflect.TypeFor[T]()) {
		columns = append(columns, s.modelTable+"."+field.Column)
		if slices.Equal(field.Index, id.Index) {
			keyColumn = field.Column
		}
	}
	page := any(ordered).(*model.Builder[T]).Select(columns...).On(sorting.projectOn)
	selected, err := addValues(page).Get[T](s.ctx)
	if err != nil {
		return ordered, nil, err
	}
	keys := model.Keys(selected)
	restore := func(rows []T) []T {
		byKey := make(map[string]T, len(rows))
		for i, key := range model.Keys(rows) {
			byKey[fmt.Sprint(key)] = rows[i]
		}
		result := make([]T, 0, len(rows))
		for _, key := range keys {
			if row, ok := byKey[fmt.Sprint(key)]; ok {
				result = append(result, row)
			}
		}
		return result
	}
	// Group an existing OR before restricting the eager load to this page.
	pageRows := filtered.Reorder().Scope(func(q Q) Q { return q.WhereIn(keyColumn, keys) })
	return pageRows, restore, nil
}
