package datatables

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

type change[T any] struct {
	key      string
	value    func(T) any
	position int
}

func (t *Table[T]) AddIndexColumn() *Table[T] { t.index = true; return t }

// EditIndexColumn receives the final one-based position, after sorting and paging.
func (t *Table[T]) EditIndexColumn(edit func(int, T) any) *Table[T] {
	t.indexEdit = edit
	return t.AddIndexColumn()
}
func (t *Table[T]) AddColumn(name string, value func(T) any) *Table[T] {
	return t.AddColumnAt(-1, name, value)
}
func (t *Table[T]) AddColumnAt(position int, name string, value func(T) any) *Table[T] {
	t.adds = append(t.adds, change[T]{name, value, position})
	return t
}
func (t *Table[T]) EditColumn(name string, value func(T) any) *Table[T] {
	t.edits = append(t.edits, change[T]{name, value, -1})
	return t
}
func (t *Table[T]) RemoveColumn(names ...string) *Table[T] {
	t.config.Excess = slices.Concat(t.config.Excess, names)
	return t
}
func (t *Table[T]) Only(names ...string) *Table[T] { t.only = slices.Clone(names); return t }

// RawColumns replaces the default raw list (action). Only use for trusted markup.
func (t *Table[T]) RawColumns(names ...string) *Table[T] {
	t.config.Raw = slices.Clone(names)
	return t
}
func (t *Table[T]) MergeRawColumns(names ...string) *Table[T] {
	t.config.Raw = slices.Concat(t.config.Raw, names)
	return t
}

// EscapeColumns selects fields to HTML-escape. Pass no names for raw JSON,
// e.g. for Editor with a text renderer in the browser.
func (t *Table[T]) EscapeColumns(names ...string) *Table[T] {
	t.config.Escape = append([]string{}, names...)
	return t
}
func (t *Table[T]) ProcessWith(process func(*T)) *Table[T] { t.process = process; return t }
func (t *Table[T]) SetRowID(key string) *Table[T] {
	t.rowID = nil
	t.rowIDKey = key
	return t
}
func (t *Table[T]) SetRowIDUsing(fn func(T) any) *Table[T] { t.rowID = fn; return t }
func (t *Table[T]) SetRowClass(class string) *Table[T] {
	t.rowClass = nil
	t.rowClassKey = class
	return t
}
func (t *Table[T]) SetRowClassUsing(fn func(T) any) *Table[T] { t.rowClass = fn; return t }
func (t *Table[T]) SetRowData(values map[string]func(T) any) *Table[T] {
	t.rowData = maps.Clone(values)
	return t
}
func (t *Table[T]) SetRowAttr(values map[string]func(T) any) *Table[T] {
	t.rowAttr = maps.Clone(values)
	return t
}
func (t *Table[T]) AddRowData(name string, fn func(T) any) *Table[T] {
	if t.rowData == nil {
		t.rowData = make(map[string]func(T) any)
	}
	t.rowData[name] = fn
	return t
}
func (t *Table[T]) AddRowAttr(name string, fn func(T) any) *Table[T] {
	if t.rowAttr == nil {
		t.rowAttr = make(map[string]func(T) any)
	}
	t.rowAttr[name] = fn
	return t
}

func jsonKeys[T any]() []string {
	typ := reflect.TypeFor[T]()
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if typ.Kind() != reflect.Struct {
		return nil
	}
	var keys []string
	for _, f := range reflect.VisibleFields(typ) {
		tag, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if !f.IsExported() || tag == "-" || f.Anonymous && tag == "" {
			continue
		}
		if tag == "" {
			tag = f.Name
		}
		keys = append(keys, tag)
	}
	return keys
}

func (t *Table[T]) outputKeys(row Row) []string {
	// Positional output uses struct declaration order or the configured
	// columns. Go maps otherwise have no defined order.
	keys := slices.Clone(t.keys)
	if len(t.only) > 0 {
		keys = nil
		for _, path := range t.only {
			keys = append(keys, pathParts(path)[0])
		}
	} else if len(keys) == 0 {
		for _, c := range t.columns {
			keys = append(keys, pathParts(c.data)[0])
		}
		if len(keys) == 0 {
			keys = slices.Sorted(maps.Keys(row))
		}
	}
	if len(t.only) == 0 {
		for _, a := range t.adds {
			key := pathParts(a.key)[0]
			if prev := slices.Index(keys, key); prev >= 0 {
				if a.position < 0 && (len(t.keys) > 0 || len(t.columns) > 0 || key != a.key) {
					continue
				}
				keys = slices.Delete(keys, prev, prev+1)
			}
			pos := a.position
			if pos < 0 || pos > len(keys) {
				pos = len(keys)
			}
			keys = slices.Insert(keys, pos, key)
		}
	}
	keys = append(keys, slices.Sorted(maps.Keys(row))...)
	seen := make(map[string]bool, len(row))
	unique := keys[:0]
	for _, key := range keys {
		if _, ok := row[key]; ok && !seen[key] && (!t.index || key != t.config.IndexColumn) {
			unique = append(unique, key)
			seen[key] = true
		}
	}
	if t.index {
		unique = append(unique, t.config.IndexColumn)
	}
	return unique
}

// Use one JSON stream per draw. Each Encode appends a newline-delimited
// value for the paired decoder. This honors application tags and marshalers
// and keeps large integer identifiers intact without allocating a decoder
// and its input buffer for every row.
type rowCodec struct {
	enc *json.Encoder
	dec *json.Decoder
}

func newRowCodec() rowCodec {
	b := new(bytes.Buffer)
	c := rowCodec{json.NewEncoder(b), json.NewDecoder(b)}
	c.enc.SetEscapeHTML(false)
	c.dec.UseNumber()
	return c
}

func (c rowCodec) asRow(value any) (Row, error) {
	if err := c.enc.Encode(value); err != nil {
		return nil, err
	}
	var row Row
	if err := c.dec.Decode(&row); err != nil {
		return nil, fmt.Errorf("datatables: expected an object row: %w", err)
	}
	if row == nil {
		row = Row{}
	}
	return row, nil
}

// Normalize named types, maps, slices and structs returned by callbacks
// before editing nested fields or escaping them. Callback results may be
// shared between rows or requests and must never be modified in place.
func (c rowCodec) value(v any) (any, error) {
	switch v.(type) {
	case nil, string, bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return v, nil
	}
	if err := c.enc.Encode(v); err != nil {
		return nil, err
	}
	var out any
	if err := c.dec.Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c rowCodec) put(row Row, key string, v any) error {
	value, err := c.value(v)
	if err != nil {
		return fmt.Errorf("datatables: %s: %w", key, err)
	}
	setPath(row, key, value)
	return nil
}

func (t *Table[T]) format(codec rowCodec, item T, export bool) (Row, error) {
	if t.process != nil {
		t.process(&item)
	}
	row, err := codec.asRow(item)
	if err != nil {
		return nil, err
	}
	for _, a := range t.adds {
		if err := codec.put(row, a.key, a.value(item)); err != nil {
			return nil, err
		}
	}
	for _, edit := range t.edits {
		if !t.index || edit.key != t.config.IndexColumn {
			if err := codec.put(row, edit.key, edit.value(item)); err != nil {
				return nil, err
			}
		}
	}
	for _, attr := range []struct {
		name, key string
		fn        func(T) any
	}{
		{"DT_RowId", t.rowIDKey, t.rowID}, {"DT_RowClass", t.rowClassKey, t.rowClass},
	} {
		var value any
		if attr.fn != nil {
			value = attr.fn(item)
		} else if attr.key != "" {
			value = get(row, attr.key)
			if value == nil {
				value = attr.key
			}
		} else {
			continue
		}
		if err := codec.put(row, attr.name, value); err != nil {
			return nil, err
		}
	}
	if err := metadata(codec, row, "DT_RowData", t.rowData, item); err != nil {
		return nil, err
	}
	if err := metadata(codec, row, "DT_RowAttr", t.rowAttr, item); err != nil {
		return nil, err
	}
	if len(t.only) > 0 {
		selected := Row{}
		for _, key := range t.only {
			setPath(selected, key, get(row, key))
		}
		for _, key := range []string{"DT_RowId", "DT_RowClass", "DT_RowData", "DT_RowAttr"} {
			if v, ok := row[key]; ok {
				selected[key] = v
			}
		}
		row = selected
	}
	for _, name := range t.config.Excess {
		removePath(row, name)
	}
	if !export && (t.config.Escape == nil || len(t.config.Escape) > 0) {
		t.config.escape(row, "", t.rawColumns)
	}
	return row, nil
}

func metadata[T any](codec rowCodec, row Row, key string, values map[string]func(T) any, item T) error {
	if len(values) == 0 {
		return nil
	}
	data := Row{}
	for k, fn := range values {
		data[k] = fn(item)
	}
	return codec.put(row, key, data)
}

func (t *Table[T]) numberRow(codec rowCodec, row Row, n int, item T, export bool) error {
	if !t.index {
		return nil
	}
	key := t.config.IndexColumn
	var v any = n
	for _, edit := range t.edits {
		if edit.key == key {
			v = edit.value(item)
		}
	}
	if t.indexEdit != nil {
		v = t.indexEdit(n, item)
	}
	v, err := codec.value(v)
	if err != nil {
		return err
	}
	if !export {
		v = t.config.escape(v, key, t.rawColumns)
	}
	row[key] = v
	return nil
}

var entities = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\"", "&quot;", "'", "&#039;")

func (c Config) escape(v any, path string, raw map[string]bool) any {
	if c.Escape != nil && (slices.Contains(c.Escape, path) || slices.Contains(c.Escape, "*")) {
		c.Escape = nil
	}
	switch x := v.(type) {
	case string:
		// A raw relation name never opts its nested strings out of escaping.
		if c.Escape == nil && !raw[path] {
			return entities.Replace(x)
		}
	case Row:
		for k, child := range x {
			name := k
			if path != "" {
				name = path + "." + k
			}
			x[k] = c.escape(child, name, raw)
		}
	case []any:
		for i, child := range x {
			x[i] = c.escape(child, path+"."+strconv.Itoa(i), raw)
		}
	}
	return v
}

// DataTables uses dots for nested keys and \. to mean a literal dot.
func pathParts(path string) []string {
	parts := strings.Split(path, ".")
	if !strings.Contains(path, `\.`) {
		return parts
	}
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if n := len(out); n > 0 && strings.HasSuffix(out[n-1], `\`) {
			out[n-1] = strings.TrimSuffix(out[n-1], `\`) + "." + p
		} else {
			out = append(out, p)
		}
	}
	return out
}

func get(row Row, path string) any {
	if v, ok := row[path]; ok {
		return v
	}
	var value any = row
	for _, key := range pathParts(path) {
		switch node := value.(type) {
		case Row:
			value = node[key]
		case []any:
			i, err := strconv.Atoi(key)
			if err != nil || i < 0 || i >= len(node) {
				return nil
			}
			value = node[i]
		default:
			return nil
		}
	}
	return value
}

func setPath(row Row, path string, v any) {
	if !strings.Contains(path, ".") {
		row[path] = v
		return
	}
	parts := pathParts(path)
	for _, key := range parts[:len(parts)-1] {
		child, ok := row[key].(Row)
		if !ok {
			child = Row{}
			row[key] = child
		}
		row = child
	}
	row[parts[len(parts)-1]] = v
}

func removePath(row Row, path string) {
	if !strings.Contains(path, ".") {
		delete(row, path)
		return
	}
	parts := pathParts(path)
	for _, key := range parts[:len(parts)-1] {
		child, ok := row[key].(Row)
		if !ok {
			return
		}
		row = child
	}
	delete(row, parts[len(parts)-1])
}
