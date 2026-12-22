package datatables

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"unicode/utf8"

	"go.laravel.com/pagination"
	"go.laravel.com/web"
)

// Row is a serialized row, keyed by its JSON field names.
type Row = map[string]any

// Table builds a single draw. Callbacks receive the application's original
// row type, including any columns omitted from the response.
type Table[T any] struct {
	DataTables
	rows                                         []T
	fetch                                        func(bool) ([]T, error)
	columns                                      []Column
	keys                                         []string
	total, filtered                              *int
	skipTotal, skipPaging, skipFilter, paginated bool
	offset, minimum                              int
	index                                        bool
	extras, panes                                Row
	process                                      func(*T)
	adds, edits                                  []change[T]
	only                                         []string
	rowID, rowClass                              func(T) any
	rowIDKey, rowClassKey                        string
	rowData, rowAttr                             map[string]func(T) any
	indexEdit                                    func(int, T) any
	filter                                       func(Row) bool
	compare                                      func(Row, Row) int
	regexColumns                                 map[string]bool
	rawColumns                                   map[string]bool
}

func newTable[T any](d *DataTables) *Table[T] {
	return &Table[T]{DataTables: *d, keys: jsonKeys[T](), extras: Row{}}
}

// Collection searches a loaded slice after applying row transformations.
func (d *DataTables) Collection[T any](rows []T) *Table[T] {
	t := newTable[T](d)
	t.rows = rows
	return t
}

// Paginator uses an already filtered, paged result without slicing it again.
func (d *DataTables) Paginator[T any](page *pagination.Paginator[T]) *Table[T] {
	t := d.Collection(page.Items()).SetTotalRecords(page.Total()).SkipPaging()
	t.paginated = true
	return t
}

// Columns fixes the fields used for search and ordering in client order.
// Use Only to also limit the fields returned in JSON.
func (t *Table[T]) Columns(columns ...Column) *Table[T]     { t.columns = slices.Clone(columns); return t }
func (t *Table[T]) SetTotalRecords(n int) *Table[T]         { t.total = &n; return t }
func (t *Table[T]) SetFilteredRecords(n int) *Table[T]      { t.filtered = &n; return t }
func (t *Table[T]) SkipTotalRecords() *Table[T]             { t.skipTotal = true; return t }
func (t *Table[T]) SkipPaging() *Table[T]                   { t.skipPaging = true; return t }
func (t *Table[T]) SkipAutoFilter() *Table[T]               { t.skipFilter = true; return t }
func (t *Table[T]) SetOffset(offset int) *Table[T]          { t.offset = max(0, offset); return t }
func (t *Table[T]) MinSearchLength(n int) *Table[T]         { t.minimum = n; return t }
func (t *Table[T]) IgnoreMaxLength() *Table[T]              { t.config.MaxLength = 0; return t }
func (t *Table[T]) Smart(enabled bool) *Table[T]            { t.config.Smart = enabled; return t }
func (t *Table[T]) StartsWithSearch(enabled bool) *Table[T] { t.config.StartsWith = enabled; return t }
func (t *Table[T]) SetMultiTerm(enabled bool) *Table[T]     { t.config.MultiTerm = enabled; return t }
func (t *Table[T]) CaseInsensitive(enabled bool) *Table[T] {
	t.config.CaseInsensitive = enabled
	return t
}
func (t *Table[T]) UseWildcards(enabled bool) *Table[T] { t.config.UseWildcards = enabled; return t }
func (t *Table[T]) Whitelist(keys ...string) *Table[T] {
	t.config.Whitelist = append([]string{}, keys...)
	return t
}
func (t *Table[T]) Blacklist(keys ...string) *Table[T] {
	t.config.Blacklist = slices.Clone(keys)
	return t
}

// PushToBlacklist adds a restriction without replacing the configured defaults.
func (t *Table[T]) PushToBlacklist(name string) *Table[T] {
	if !slices.Contains(t.config.Blacklist, name) {
		t.config.Blacklist = append(slices.Clone(t.config.Blacklist), name)
	}
	return t
}

func (t *Table[T]) With(key string, value any) *Table[T] { t.extras[key] = value; return t }

// ToArray executes the draw, returning its response fields or the original error.
func (t *Table[T]) ToArray() (Row, error) {
	data, err := t.run(false)
	if err != nil {
		return nil, err
	}
	result := Row{"draw": number(t.input.Draw, 0), "recordsTotal": *t.total, "recordsFiltered": *t.filtered, "data": data}
	maps.Copy(result, t.extras)
	if len(t.panes) != 0 {
		result["searchPanes"] = Row{"options": t.panes}
	}
	if t.fetch != nil {
		result["disableOrdering"] = false
	}
	if t.config.Debug {
		result["input"] = t.input
	}
	return result, nil
}

func (t *Table[T]) run(export bool) ([]Row, error) {
	if t.err != nil {
		return nil, t.err
	}
	if err := t.ctx.Err(); err != nil {
		return nil, err
	}
	if term := t.input.Search.term(); term != "" && utf8.RuneCountInString(term) < t.minimum {
		t.SetTotalRecords(0).SetFilteredRecords(0)
		return nil, web.Errorf(400, "Please enter at least %d characters to search.", t.minimum)
	}
	if !export {
		t.rawColumns = make(map[string]bool, len(t.config.Raw))
		for _, path := range t.config.Raw {
			t.rawColumns[path] = true
		}
	}
	if t.fetch == nil {
		return t.collect(export)
	}
	rows, err := t.fetch(export)
	if err != nil {
		return nil, err
	}
	return t.formatPage(rows, export)
}

func (t *Table[T]) formatPage(rows []T, export bool) ([]Row, error) {
	codec := newRowCodec()
	out := make([]Row, 0, len(rows))
	first := t.input.start() + 1
	for i, item := range rows {
		if err := t.ctx.Err(); err != nil {
			return nil, err
		}
		row, err := t.format(codec, item, export)
		if err != nil {
			return nil, err
		}
		if err := t.numberRow(codec, row, first+i, item, export); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, nil
}

// ToJSON always serves JSON, even when a draw includes action=csv.
func (t *Table[T]) ToJSON() *web.Response { return t.Make(true) }

// Make returns object rows by default. Make(false) uses positional rows,
// preserving named DT_Row* metadata when present.
func (t *Table[T]) Make(objects bool) *web.Response {
	out, err := t.ToArray()
	if err != nil {
		return t.failure(err)
	}
	if data, ok := out["data"].([]Row); !objects && ok {
		positional := make([]any, len(data))
		for i, row := range data {
			positional[i] = t.positional(row)
		}
		out["data"] = positional
	}
	response := web.JSON(out)
	for k, v := range t.config.Headers {
		response.WithHeader(k, v)
	}
	if t.config.Pretty {
		var b bytes.Buffer
		if json.Indent(&b, response.Body, "", "    ") == nil {
			response.Body = b.Bytes()
		}
	}
	return response
}

func (t *Table[T]) failure(err error) *web.Response {
	msg := t.config.Error
	if msg == "throw" || msg == "" && !t.config.Debug {
		return web.Fail(err)
	}
	if msg == "" {
		msg = "Exception Message:\n\n" + err.Error()
	}
	return web.JSON(Row{"draw": number(t.input.Draw, 0), "recordsTotal": t.total, "recordsFiltered": 0, "data": []Row{}, "error": msg})
}

func (t *Table[T]) positional(row Row) any {
	keys := t.outputKeys(row)
	values := make([]any, 0, len(keys))
	named := Row{}
	for _, key := range keys {
		v, ok := row[key]
		if !ok {
			continue
		}
		switch key {
		case "DT_RowId", "DT_RowAttr", "DT_RowClass", "DT_RowData":
			named[key] = v
		default:
			values = append(values, v)
		}
	}
	if len(named) == 0 {
		return values
	}
	for i, v := range values {
		named[strconv.Itoa(i)] = v
	}
	return named
}
