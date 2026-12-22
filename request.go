package datatables

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/db"
)

// Input accepts DataTables' native JSON types and URL-encoded equivalents.
// Missing length uses the configured cap. Without a cap, both bounds are required.
type Input struct {
	Draw        any              `json:"draw,omitempty"`
	Start       any              `json:"start,omitempty"`
	Length      any              `json:"length,omitempty"`
	Search      Search           `json:"search,omitzero"`
	Columns     []InputColumn    `json:"columns,omitempty"`
	Order       []Order          `json:"order,omitempty"`
	SearchPanes map[string][]any `json:"searchPanes,omitempty"`
	Action      string           `json:"action,omitempty"`
}

type Search struct {
	Value any  `json:"value,omitempty"`
	Regex bool `json:"regex,omitempty"`
}

type InputColumn struct {
	Data          any           `json:"data"`
	Name          string        `json:"name,omitempty"`
	Searchable    *bool         `json:"searchable,omitempty"`
	Orderable     *bool         `json:"orderable,omitempty"`
	ColumnControl ColumnControl `json:"columnControl,omitzero"`
	Search        Search        `json:"search,omitzero"`
}

type Order struct {
	Column int    `json:"column"`
	Dir    string `json:"dir"`
}

func number(v any, fallback int) int {
	s := strings.TrimSpace(fmt.Sprint(v))
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil && f >= math.MinInt && f < math.MaxInt {
		return int(f)
	}
	return fallback
}

func (s Search) term() string {
	switch v := s.Value.(type) {
	case nil:
		return ""
	case []any:
		parts := make([]string, len(v))
		for i, term := range v {
			if term != nil {
				parts[i] = fmt.Sprint(term)
			}
		}
		return strings.Join(parts, " ")
	case []string:
		return strings.Join(v, " ")
	default:
		return fmt.Sprint(v)
	}
}

func (in Input) start() int { return number(in.Start, 0) }

func (in Input) bounds(limit int) (int, int) {
	length := number(in.Length, 10)
	if limit > 0 {
		if in.Length == nil || length <= 0 || length > limit {
			length = limit
		}
	} else if in.Start == nil || in.Length == nil || length == -1 {
		return 0, 0
	}
	if length < 1 {
		length = 10
	}
	return in.start(), length
}

func (in Input) terms(multi bool) []string {
	term := in.Search.term()
	if term == "" {
		return nil
	}
	if !multi {
		return []string{term}
	}
	return slices.DeleteFunc(strings.Split(term, " "), func(s string) bool { return strings.TrimSpace(s) == "" })
}

type field struct {
	data, name, source    string
	search                Search
	control               ColumnControl
	searchable, orderable bool
}

var arrayNotation = regexp.MustCompile(`\[[^\]]*\]`)

// Compare column paths without DataTables array notation, JSON members or
// an SQL alias. A bare name matches any table, two qualified names stay distinct.
func policyName(name string) string {
	if strings.Contains(name, "[") {
		name = arrayNotation.ReplaceAllString(name, "")
	}
	name, _, _ = strings.Cut(strings.ToLower(name), " as ")
	name, _, _ = strings.Cut(name, "->")
	return strings.TrimSpace(name)
}

func matchesColumn(a, b string) bool {
	return a == b || strings.HasSuffix(a, "."+b) || strings.HasSuffix(b, "."+a)
}

func (c Config) denied(name string) bool {
	return c.deniedSource(policyName(name))
}

func (c Config) deniedSource(name string) bool {
	for _, denied := range c.Blacklist {
		if matchesColumn(name, strings.ToLower(denied)) || matchesColumn(name, policyName(denied)) {
			return true
		}
	}
	return false
}

func (c Config) allows(name, data string, serverDefined bool) bool {
	if name == "" || c.denied(name) || (data != name && !strings.HasSuffix(name, "."+data) && c.denied(data)) {
		return false
	}
	return c.whitelisted(name, data, serverDefined)
}

func (c Config) whitelisted(name, data string, serverDefined bool) bool {
	// A configured alias is trusted. A browser-supplied alias cannot grant
	// permission to search or order a different SQL column.
	return c.Whitelist == nil || slices.Contains(c.Whitelist, "*") || slices.Contains(c.Whitelist, name) ||
		(serverDefined && slices.Contains(c.Whitelist, data))
}

// SQLite accepts mixed-case table qualifiers. Use the same model spelling
// for column permissions, SQL and callback registration.
func (t *Table[T]) columnName(name, modelTable string) string {
	if table, column, ok := strings.Cut(name, "."); ok && modelTable != "" &&
		table != modelTable && strings.EqualFold(table, modelTable) && db.From(t.ctx).Dialect() == db.SQLite {
		return modelTable + "." + column
	}
	return name
}

// Server definitions bind each client index to its source. The browser can
// disable search and ordering but cannot re-enable them or remap a column.
func (t *Table[T]) fields(modelTable string) []field {
	in := t.input.Columns
	n := len(in)
	if len(t.columns) > 0 {
		n = len(t.columns)
	}
	fields := make([]field, n)
	for i := range fields {
		var client InputColumn
		if i < len(in) {
			client = in[i]
		}
		f := field{searchable: client.Searchable == nil || *client.Searchable, orderable: client.Orderable == nil || *client.Orderable, search: client.Search, control: client.ColumnControl}
		if len(t.columns) > 0 {
			col := t.columns[i]
			f.data, f.name = col.data, col.name
			f.searchable = f.searchable && col.searchable
			f.orderable = f.orderable && col.orderable
		} else {
			if client.Data != nil {
				f.data = fmt.Sprint(client.Data)
			}
			f.name = client.Name
			if f.name == "" {
				f.name = f.data
			}
			if _, err := strconv.Atoi(f.name); err == nil && i < len(t.keys) {
				f.name = t.keys[i]
				f.data = f.name
			}
			if t.fetch == nil && client.Name != "" {
				f.data = client.Name
			}
		}
		f.name = t.columnName(f.name, modelTable)
		if t.fetch == nil && !t.config.allows(f.name, f.data, len(t.columns) > 0) {
			f.searchable = false
			f.orderable = false
		}
		fields[i] = f
	}
	return fields
}
