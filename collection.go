package datatables

import (
	"cmp"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.laravel.com/web"
)

const (
	regexPatternBytes = 256
	regexSubjectBytes = 4096
	regexMatchLimit   = 1000
)

// AllowRegex enables client regex searches on the named collection fields.
// Other columns continue to use literal text, even when sent with regex=true.
func (t *Table[T]) AllowRegex(columns ...string) *Table[T] {
	if t.regexColumns == nil {
		t.regexColumns = make(map[string]bool, len(columns))
	}
	for _, name := range columns {
		if name == "" {
			t.err = web.Errorf(400, "Regex columns must be non-empty strings.")
			return t
		}
		t.regexColumns[name] = true
	}
	return t
}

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
	fields := t.fields("")
	match, err := t.matcher(fields)
	if err != nil {
		return nil, err
	}
	// An ordinary page needs only the requested slice. If row callbacks
	// exist, still run them for every item just like the PHP processor.
	ordered := t.compare != nil || len(t.input.Order) > 0
	callbacks := t.process != nil || len(t.adds)+len(t.edits)+len(t.rowData)+len(t.rowAttr) > 0 || t.rowID != nil || t.rowClass != nil
	if !ordered && match == nil && !callbacks {
		t.collectionCounts(len(t.rows))
		start, end := t.window(len(t.rows), export)
		return t.formatPage(t.rows[start:end], export)
	}
	codec := newRowCodec()
	entries := make([]entry[T], 0, len(t.rows))
	for _, item := range t.rows {
		if err := t.ctx.Err(); err != nil {
			return nil, err
		}
		row, err := t.format(codec, item, export)
		if err != nil {
			return nil, err
		}
		if !t.paginated && match != nil {
			ok, err := match(row)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
		}
		entries = append(entries, entry[T]{item, row})
	}
	t.collectionCounts(len(entries))
	if ordered {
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
	start, end := t.window(len(entries), export)
	entries = entries[start:end]
	data := make([]Row, len(entries))
	first := t.input.start() + 1
	for i, e := range entries {
		if err := t.numberRow(codec, e.row, first+i, e.item, export); err != nil {
			return nil, err
		}
		data[i] = e.row
	}
	return data, nil
}

func (t *Table[T]) collectionCounts(size int) {
	if t.filtered == nil {
		if t.paginated {
			t.SetFilteredRecords(*t.total)
		} else {
			t.SetFilteredRecords(size)
		}
	}
	if t.skipTotal {
		t.total = t.filtered
	}
}

func (t *Table[T]) window(size int, export bool) (int, int) {
	if start, length := t.input.bounds(t.config.MaxLength); !export && !t.skipPaging && length > 0 {
		// Laravel Collection::slice counts a negative offset from the end.
		// Clamp before subtracting to keep even the smallest integer safe.
		if start < t.offset {
			start = size - (t.offset - max(start, t.offset-size))
		} else {
			start = min(size, start-t.offset)
		}
		return start, start + min(size-start, length)
	}
	return 0, size
}

func (t *Table[T]) matcher(fields []field) (func(Row) (bool, error), error) {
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
	type columnSearch struct {
		path, term string
		pattern    *regexp.Regexp
	}
	var tests []columnSearch
	for _, f := range fields {
		term := f.search.term()
		if !f.searchable || term == "" {
			continue
		}
		test := columnSearch{path: f.data}
		if f.search.Regex && t.regexColumns[f.data] {
			if len(term) > regexPatternBytes {
				return nil, web.Errorf(400, "Regular expression exceeds the maximum pattern length.")
			}
			if t.config.CaseInsensitive {
				term = "(?i)" + term
			}
			pattern, err := regexp.Compile(term)
			if err != nil {
				return nil, web.Errorf(400, "Invalid regular expression for %s.", f.data)
			}
			test.pattern = pattern
		} else {
			test.term = normalize(term)
		}
		tests = append(tests, test)
	}
	if len(terms) == 0 && len(tests) == 0 && t.filter == nil {
		return nil, nil
	}
	// All approved columns share one budget, including unsuccessful matches.
	remaining := regexMatchLimit
	return func(row Row) (bool, error) {
		for _, term := range terms {
			found := false
			for _, f := range fields {
				if f.searchable && strings.Contains(normalize(textValue(get(row, f.data))), term) {
					found = true
					break
				}
			}
			if !found {
				return false, nil
			}
		}
		if t.filter != nil && !t.filter(row) {
			return false, nil
		}
		for _, test := range tests {
			v := get(row, test.path)
			switch v.(type) {
			case nil, Row, []any:
				return false, nil
			}
			value := textValue(v)
			// PHP casts false to "" for column searches. Global search uses "0".
			if v == false {
				value = ""
			}
			if test.pattern == nil {
				if !strings.Contains(normalize(value), test.term) {
					return false, nil
				}
				continue
			}
			if len(value) > regexSubjectBytes {
				return false, web.Errorf(400, "Regular expression subject exceeds the maximum length.")
			}
			if remaining == 0 {
				return false, web.Errorf(400, "Regular expression request match limit exceeded.")
			}
			remaining--
			if !test.pattern.MatchString(value) {
				return false, nil
			}
		}
		return true, nil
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
	// A failed numeric parse allocates a copy of the string in NumError.
	// Ordinary names should never take that path on every comparison.
	if numericPrefix(a) && numericPrefix(b) {
		if digit(a[0]) && digit(b[0]) {
			if x, err := strconv.ParseUint(a, 10, 64); err == nil {
				if y, err := strconv.ParseUint(b, 10, 64); err == nil {
					return cmp.Compare(x, y)
				}
			}
		} else if x, err := strconv.ParseInt(a, 10, 64); err == nil {
			if y, err := strconv.ParseInt(b, 10, 64); err == nil {
				return cmp.Compare(x, y)
			}
		}
		if x, err := strconv.ParseFloat(a, 64); err == nil {
			if y, err := strconv.ParseFloat(b, 64); err == nil {
				return cmp.Compare(x, y)
			}
		}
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
			// Fold only the portion we visit, avoiding a lowercased copy of
			// both full names for every comparison in the sort.
			x, nx := utf8.DecodeRuneInString(a)
			y, ny := utf8.DecodeRuneInString(b)
			if x != y && fold {
				x, y = unicode.ToLower(x), unicode.ToLower(y)
			}
			if x != y {
				return cmp.Compare(x, y)
			}
			a, b = a[nx:], b[ny:]
		}
	}
	return cmp.Compare(len(a), len(b))
}

func numericPrefix(s string) bool {
	return len(s) > 0 && (digit(s[0]) || s[0] == '-' || s[0] == '+' || s[0] == '.')
}

func digit(b byte) bool { return '0' <= b && b <= '9' }
