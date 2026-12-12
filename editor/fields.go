package editor

import (
	"encoding"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/db"
)

type schema struct {
	id       reflect.StructField
	writable map[string]db.Field
}

// Match public JSON field names to Laravel's database mappings. The model
// key and deletion marker are never accepted from a submitted row.
func (e Editor[T]) schema() (schema, error) {
	typ := reflect.TypeFor[T]()
	if typ.Kind() != reflect.Struct {
		return schema{}, fmt.Errorf("editor: expected a model struct, got %s", typ)
	}
	id, ok := typ.FieldByName("ID")
	if !ok {
		return schema{}, fmt.Errorf("editor: %s needs an ID field", typ)
	}
	s := schema{id: id, writable: make(map[string]db.Field)}
	hasDeleted := e.DeletedAt == ""
	for _, f := range db.Fields(typ) {
		if f.Column == e.DeletedAt {
			hasDeleted = true
			continue
		}
		if slices.Equal(id.Index, f.Index) {
			continue
		}
		field := typ.FieldByIndex(f.Index)
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name == "" {
			name = f.Column
		}
		if name != "-" && slices.Contains(e.Fields, name) {
			s.writable[name] = f
		}
	}
	if !hasDeleted {
		return s, fmt.Errorf("editor: unknown deletion marker %q", e.DeletedAt)
	}
	for _, name := range e.Fields {
		if _, ok := s.writable[name]; !ok {
			return s, fmt.Errorf("editor: invalid writable field %q", name)
		}
	}
	return s, nil
}

func (s schema) key(text string) (any, error) {
	v := reflect.New(s.id.Type).Elem()
	if text == "" || len(text) > 128 || strings.ContainsAny(text, "[]") || !assign(v, text) || fmt.Sprint(v.Interface()) != text {
		return nil, Message("Invalid row ID")
	}
	return v.Interface(), nil
}

func (s schema) fill(target any, fields map[string]any) error {
	v := reflect.ValueOf(target).Elem()
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		f, ok := s.writable[name]
		if !ok {
			return Message("This field cannot be edited")
		}
		dst, err := v.FieldByIndexErr(f.Index)
		if err != nil {
			return err
		}
		if !assign(dst, fields[name]) {
			return Field(name, "Invalid value")
		}
	}
	return nil
}

func assign(v reflect.Value, raw any) bool {
	if v.Kind() == reflect.Pointer {
		if raw == nil || raw == "" {
			v.SetZero()
			return true
		}
		dst := reflect.New(v.Type().Elem())
		if !assign(dst.Elem(), raw) {
			return false
		}
		v.Set(dst)
		return true
	}
	text := ""
	if raw != nil {
		text = fmt.Sprint(raw)
	}
	if decoder, ok := v.Addr().Interface().(encoding.TextUnmarshaler); ok {
		return decoder.UnmarshalText([]byte(text)) == nil
	}
	switch v.Kind() {
	case reflect.String:
		v.SetString(text)
	case reflect.Bool:
		b, err := strconv.ParseBool(text)
		if err != nil {
			return false
		}
		v.SetBool(b)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(text, 10, v.Type().Bits())
		if err != nil {
			return false
		}
		v.SetInt(n)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(text, 10, v.Type().Bits())
		if err != nil {
			return false
		}
		v.SetUint(n)
	case reflect.Float32, reflect.Float64:
		n, err := strconv.ParseFloat(text, v.Type().Bits())
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			return false
		}
		v.SetFloat(n)
	default:
		return false
	}
	return true
}
