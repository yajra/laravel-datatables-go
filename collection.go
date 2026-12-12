package datatables

import (
	"cmp"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/web"
)

// FilterRows adds an in-memory predicate on transformed rows.
func (t *Table[T]) FilterRows(fn func(Row) bool) *Table[T] { t.filter = fn; return t }

// OrderRows replaces client ordering with a stable comparison of transformed rows.
func (t *Table[T]) OrderRows(compare func(Row, Row) int) *Table[T] { t.compare = compare; return t }

type entry[T any] struct {
	item T
	row  Row
}

func (t *Table[T]) collect(export bool) ([]Row, error) {
	if t.total == nil {
		t.SetTotalRecords(len(t.rows))
	}
	fields := t.fields()
	match, err := t.matcher(fields)
	if err != nil {
		return nil, err
	}
	entries := make([]entry[T], 0, len(t.rows))
	for _, item := range t.rows {
		if err := t.ctx.Err(); err != nil {
			return nil, err
		}
		row, err := t.format(item, export)
		if err != nil {
			return nil, err
		}
		if !t.paginated && !match(row) {
			continue
		}
		entries = append(entries, entry[T]{item, row})
	}
	if t.filtered == nil {
		if t.paginated {
			t.SetFilteredRecords(*t.total)
		} else {
			t.SetFilteredRecords(len(entries))
		}
	}
	if t.skipTotal {
		t.total = t.filtered
	}
	if t.compare != nil || len(t.input.Order) > 0 {
		slices.SortStableFunc(entries, func(a, b entry[T]) int {
			if t.compare != nil {
				return t.compare(a.row, b.row)
			}
			for _, order := range t.input.Order {
				if order.Column < 0 || order.Column >= len(fields) || !fields[order.Column].orderable {
					continue
				}
				path := fields[order.Column].data
				n := natural(textValue(get(a.row, path)), textValue(get(b.row, path)), t.config.CaseInsensitive)
				if n != 0 {
					if !strings.EqualFold(order.Dir, "asc") {
						return -n
					}
					return n
				}
			}
			return 0
		})
	}
	if start, length := t.input.bounds(t.config.MaxLength); !export && !t.skipPaging && length > 0 {
		// Laravel Collection::slice counts a negative offset from the end.
		// Clamp before subtracting to keep even the smallest integer safe.
		if start < t.offset {
			start = len(entries) - (t.offset - max(start, t.offset-len(entries)))
		} else {
			start = min(len(entries), start-t.offset)
		}
		entries = entries[start:][:min(len(entries)-start, length)]
	}
	data := make([]Row, len(entries))
	first := t.input.start() + 1
	for i, e := range entries {
		t.numberRow(e.row, first+i, e.item, export)
		data[i] = e.row
	}
	return data, nil
}

func (t *Table[T]) matcher(fields []field) (func(Row) bool, error) {
	normalize := func(s string) string {
		if t.config.CaseInsensitive {
			return strings.ToLower(s)
		}
		return s
	}
	var terms []string
	if !t.skipFilter {
		terms = t.input.terms(t.config.MultiTerm)
		for i, s := range terms {
			terms[i] = normalize(s)
		}
	}
	var tests []func(Row) bool
	for _, f := range fields {
		term := f.search.term()
		if !f.searchable || term == "" {
			continue
		}
		if f.search.Regex {
			if t.config.CaseInsensitive {
				term = "(?i)" + term
			}
			pattern, err := regexp.Compile(term)
			if err != nil {
				return nil, web.Errorf(400, "Invalid regular expression for %s.", f.data)
			}
			tests = append(tests, func(row Row) bool { return pattern.MatchString(textValue(get(row, f.data))) })
		} else {
			term = normalize(term)
			tests = append(tests, func(row Row) bool { return strings.Contains(normalize(textValue(get(row, f.data))), term) })
		}
	}
	return func(row Row) bool {
		for _, term := range terms {
			found := false
			for _, f := range fields {
				if f.searchable && strings.Contains(normalize(textValue(get(row, f.data))), term) {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		}
		if t.filter != nil && !t.filter(row) {
			return false
		}
		for _, test := range tests {
			if !test(row) {
				return false
			}
		}
		return true
	}, nil
}

func textValue(v any) string {
	switch x := v.(type) {
	case nil, Row, []any:
		return ""
	case string:
		return x
	case json.Number:
		return x.String()
	case bool:
		if x {
			return "1"
		}
		return "0"
	default:
		return fmt.Sprint(x)
	}
}

// Compare numeric fields numerically, and runs of digits in names by
// magnitude (Item2 before Item10), keeping original order for ties.
func natural(a, b string, fold bool) int {
	if a == b {
		return 0
	}
	if x, err := strconv.ParseInt(a, 10, 64); err == nil {
		if y, err := strconv.ParseInt(b, 10, 64); err == nil {
			return cmp.Compare(x, y)
		}
	}
	if x, err := strconv.ParseFloat(a, 64); err == nil {
		if y, err := strconv.ParseFloat(b, 64); err == nil {
			return cmp.Compare(x, y)
		}
	}
	if fold {
		a, b = strings.ToLower(a), strings.ToLower(b)
	}
	for len(a) > 0 && len(b) > 0 {
		if digit(a[0]) && digit(b[0]) {
			i, j := 1, 1
			for i < len(a) && digit(a[i]) {
				i++
			}
			for j < len(b) && digit(b[j]) {
				j++
			}
			if a[0] != '0' && b[0] != '0' && i != j {
				return cmp.Compare(i, j)
			}
			if diff := strings.Compare(a[:i], b[:j]); diff != 0 {
				return diff
			}
			a, b = a[i:], b[j:]
		} else {
			if a[0] != b[0] {
				return cmp.Compare(a[0], b[0])
			}
			a, b = a[1:], b[1:]
		}
	}
	return cmp.Compare(len(a), len(b))
}

func digit(b byte) bool { return '0' <= b && b <= '9' }
