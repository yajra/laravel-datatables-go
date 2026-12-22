package datatables

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// ColumnControl is the optional per-column filter sent by DataTables.
type ColumnControl struct {
	List   []any         `json:"list,omitempty"`
	Search ControlSearch `json:"search,omitzero"`
}

type ControlSearch struct {
	Value any    `json:"value,omitempty"`
	Logic string `json:"logic,omitempty"`
	Type  string `json:"type,omitempty"`
	Mask  string `json:"mask,omitempty"`
}

// SearchPane adds the available options to the response.
func (t *Table[T]) SearchPane(name string, options any) *Table[T] {
	if t.panes == nil {
		t.panes = Row{}
	}
	t.panes[name] = options
	return t
}

// SearchPane registers an SQL pane. Selections for unregistered columns are
// ignored. The default filter applies WhereIn to the configured column.
func (s *SQLTable[T, Q]) SearchPane(name string, options any) *SQLTable[T, Q] {
	s.Table.SearchPane(name, options)
	return s
}

// FilterPane replaces the default filter for a registered pane.
func (s *SQLTable[T, Q]) FilterPane(name string, filter func(Q, []any) Q) *SQLTable[T, Q] {
	if s.paneFilters == nil {
		s.paneFilters = make(map[string]func(Q, []any) Q)
	}
	s.paneFilters[name] = filter
	return s
}

func (s *SQLTable[T, Q]) applyControls(q Q, fields []field) (Q, bool) {
	changed := false
	for _, f := range fields {
		if !f.searchable {
			continue
		}
		fn := s.filters[f.name]
		var filter func(Q) Q
		if rel := s.relation(f.name); rel != nil && fn == nil {
			filter = s.relationControl(rel, f)
		} else {
			filter = columnFilter(f, fn, s.config.CaseInsensitive)
		}
		if filter != nil {
			q = q.Scope(filter)
			changed = true
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.panes)) {
		values, ok := s.input.SearchPanes[name]
		if !ok || !s.config.allows(name, name, true) {
			continue
		}
		source, allowed := s.source(name)
		if !allowed && s.paneFilters[name] == nil {
			continue
		}
		q = q.Scope(func(inner Q) Q {
			if fn := s.paneFilters[name]; fn != nil {
				return fn(inner, values)
			}
			if rel := s.relation(name); rel != nil {
				return inner.WhereExists(rel.rows.WhereIn(source, values))
			}
			return inner.WhereIn(source, values)
		})
		changed = true
	}
	return q, changed
}

// Match the PHP query engine's list, null, date and text filter precedence.
// Client logic names select fixed builder operations, never SQL fragments.
func columnFilter[Q builder[Q]](f field, fn func(Q, string) Q, insensitive bool) func(Q) Q {
	name, search, list := f.source, f.control.Search, f.control.List
	logic := search.Logic
	value := Search{Value: search.Value}.term()
	if value == "" && len(list) == 0 && logic != "empty" && logic != "notEmpty" {
		return nil
	}
	op := "="
	switch logic {
	case "notEqual":
		op = "!="
	case "greater":
		op = ">"
	case "less":
		op = "<"
	case "greaterOrEqual":
		op = ">="
	case "lessOrEqual":
		op = "<="
	case "contains", "notContains":
		value = "%" + value + "%"
	case "starts":
		value += "%"
	case "ends":
		value = "%" + value
	}
	if fn != nil {
		if len(list) > 0 {
			values := make([]string, len(list))
			for i, v := range list {
				values[i] = fmt.Sprint(v)
			}
			value = strings.Join(values, ", ")
		}
		return func(q Q) Q { return fn(q, value) }
	}
	if len(list) > 0 {
		return func(q Q) Q {
			if strings.HasPrefix(logic, "not") {
				return q.WhereNotIn(name, list)
			}
			return q.WhereIn(name, list)
		}
	}
	switch logic {
	case "empty":
		return func(q Q) Q { return q.WhereNull(name) }
	case "notEmpty":
		return func(q Q) Q { return q.WhereNotNull(name) }
	}
	if search.Type == "date" {
		date, ok := parseDate(value, search.Mask)
		if !ok {
			return nil
		}
		return func(q Q) Q {
			q = q.WhereDate(name, op, date)
			if logic == "notEqual" {
				q = q.OrWhereGroup(func(g Q) Q { return g.WhereNull(name) })
			}
			return q
		}
	}
	return func(q Q) Q {
		switch logic {
		case "notContains":
			return q.WhereNotLike(name, value, !insensitive)
		case "contains", "starts", "ends":
			return q.WhereLike(name, value, !insensitive)
		default:
			return q.Where(name, op, value)
		}
	}
}

var dateMask = strings.NewReplacer("Y", "2006", "y", "06", "m", "01", "n", "1", "d", "02", "j", "2", "H", "15", "i", "04", "s", "05")

func parseDate(value, mask string) (time.Time, bool) {
	layouts := []string{time.DateOnly, time.DateTime, time.RFC3339}
	if mask != "" {
		// ColumnControl submits slash-separated dates using dashes.
		if strings.Contains(mask, "/") {
			value = strings.ReplaceAll(value, "-", "/")
		}
		layouts = []string{dateMask.Replace(mask)}
	}
	for _, layout := range layouts {
		if v, err := time.Parse(layout, value); err == nil {
			return v, true
		}
	}
	return time.Time{}, false
}
