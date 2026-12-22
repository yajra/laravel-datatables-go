package datatables

import (
	"context"
	"regexp"
	"strings"

	"go.laravel.com/db"
)

// Read direct column references from the compiled SELECT once per draw,
// before Count drops aliases.
// Only validated identifiers can be passed back to the builder.
type projection struct {
	distinct        bool
	wildcardOnly    bool
	sources         map[string][]columnSource
	wildcards       map[string]bool
	root, qualifier string
}

type columnSource struct {
	name   string
	direct bool
}

// Keep quoted text and comments together so commas, parentheses and FROM
// inside them do not change the outer select list.
const quotedTokens = `"(?:""|[^"])*"|` + "`(?:``|[^`])*`" + `|\[(?:\]\]|[^\]])*\]|'(?:''|[^'])*'|`
const sqlTokens = quotedTokens + `/\*.*?\*/|->>?|[\p{L}\p{N}_$]+|[^\s]`

var (
	joinedRoot    = regexp.MustCompile("(?i)^\\s*[\"`]?([\\w]+)[\"`]?(?:\\s+as\\s+[\"`]?(\\w+)[\"`]?)?\\s+(?:(?:inner|left|right|cross|full)(?:\\s+outer)?\\s+)?join\\b")
	selectToken   = regexp.MustCompile(`(?s)--[^\r\n]*|` + sqlTokens)
	mysqlToken    = regexp.MustCompile(`(?s)(?:--[\x00-\x20]|#)[^\r\n]*|'(?:\\.|''|[^'\\])*'|"(?:\\.|""|[^"\\])*"|` + sqlTokens)
	postgresToken = regexp.MustCompile(`(?s)--[^\r\n]*|\$\w*\$.*?\$\w*\$|[Ee]'(?:\\.|''|[^'\\])*'|/\*(?:[^*/]|/[^*]|\*[^/]|/\*.*?\*/)*\*/|` + sqlTokens)
)

func mysqlModifier(token string) bool {
	switch strings.ToUpper(token) {
	case "DISTINCTROW", "HIGH_PRIORITY", "STRAIGHT_JOIN", "SQL_SMALL_RESULT", "SQL_BIG_RESULT",
		"SQL_BUFFER_RESULT", "SQL_CACHE", "SQL_NO_CACHE", "SQL_CALC_FOUND_ROWS":
		return true
	}
	return false
}

func parseProjection(sql string, dialect db.Dialect) projection {
	p := projection{sources: make(map[string][]columnSource), wildcards: make(map[string]bool)}
	lexer := selectToken
	mysql := dialect == db.MySQL || dialect == db.MariaDB
	if mysql {
		lexer = mysqlToken
	} else if dialect == db.Postgres {
		lexer = postgresToken
	}
	var item []string
	multiple := false
	depth := 0
	for {
		loc := lexer.FindStringIndex(sql)
		if loc == nil {
			break
		}
		token := sql[loc[0]:loc[1]]
		sql = sql[loc[1]:]
		if strings.HasPrefix(token, "/*") || strings.HasPrefix(token, "--") || mysql && strings.HasPrefix(token, "#") {
			continue
		}
		if depth == 0 {
			if strings.EqualFold(token, "from") {
				// qualifyRoot adds metadata to sources without changing SELECT.
				p.wildcardOnly = !multiple && len(item) == 1 && item[0] == "*"
				p.add(item)
				if p.wildcards["*"] || len(p.wildcards) > 1 {
					if match := joinedRoot.FindStringSubmatch(sql); match != nil {
						p.root, p.qualifier = match[1], match[2]
						if p.qualifier == "" {
							p.qualifier = p.root
						}
					}
				}
				break
			}
			if token == "," {
				multiple = true
				p.add(item)
				item = item[:0]
				continue
			}
			if len(item) == 0 && (strings.EqualFold(token, "select") || strings.EqualFold(token, "distinct") || strings.EqualFold(token, "all") || mysql && mysqlModifier(token)) {
				if strings.EqualFold(token, "distinct") || strings.EqualFold(token, "distinctrow") {
					p.distinct = true
				}
				continue
			}
		}
		switch token {
		case "(":
			depth++
		case ")":
			depth--
			if depth == 0 && len(item) > 1 && strings.EqualFold(item[0], "on") && item[1] == "(" {
				// PostgreSQL DISTINCT ON (...) precedes the first selected column.
				item = item[:0]
				continue
			}
		}
		item = append(item, token)
	}
	return p
}

func unquote(token string) string {
	if len(token) > 1 && strings.ContainsRune("\"`['", rune(token[0])) {
		end := token[len(token)-1:]
		return strings.ReplaceAll(token[1:len(token)-1], end+end, end)
	}
	return token
}

func (p *projection) add(item []string) {
	var alias string
	if n := len(item); n >= 2 && item[n-2] != "." && item[n-1] != ")" && item[n-1] != "*" {
		alias = strings.ToLower(unquote(item[n-1]))
		item = item[:n-1]
		if strings.EqualFold(item[len(item)-1], "as") {
			item = item[:len(item)-1]
		}
		// A computed alias must not inherit the wildcard's table qualifier.
		if _, ok := p.sources[alias]; !ok {
			p.sources[alias] = nil
		}
	}
	for len(item) >= 2 && item[0] == "(" && item[len(item)-1] == ")" {
		item = item[1 : len(item)-1]
	}
	if len(item)%2 == 0 {
		return
	}
	var parts []string
	jsonPath := false
	for i, token := range item {
		if i%2 == 1 {
			switch token {
			case ".":
			case "->", "->>":
				jsonPath = true
			default:
				return // expressions need an application-defined callback
			}
		} else if !jsonPath {
			if token[0] == '\'' || strings.ContainsAny(token[:1], "(),") {
				return
			}
			parts = append(parts, unquote(token))
		}
	}
	name := parts[len(parts)-1]
	if name == "*" {
		table := strings.Join(parts[:len(parts)-1], ".")
		if table == "" {
			table = "*"
		}
		p.wildcards[table] = true
		return
	}
	if alias == "" {
		alias = strings.ToLower(name)
	}
	p.sources[alias] = append(p.sources[alias], columnSource{strings.Join(parts, "."), !jsonPath})
}

func (p projection) needsQualifier(name string) bool {
	_, explicit := p.sources[strings.ToLower(name)]
	return !explicit && !strings.Contains(name, ".")
}

// For joins with ambiguous wildcards, only qualify names belonging to the
// root table. Joined-only fields still resolve without a prefix.
func (p projection) qualifyRoot(ctx context.Context) error {
	if p.root == "" || (!p.wildcards["*"] && !p.wildcards[p.qualifier]) {
		return nil
	}
	// Zero-row metadata also works for temporary tables, which some schema
	// inspectors omit. Let the builder quote the table for the active driver.
	sql, args, err := db.Table(p.root).Limit(0).ToSQL(ctx)
	if err != nil {
		return err
	}
	rows, err := db.From(ctx).QueryContext(ctx, sql, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return err
	}
	for _, column := range columns {
		key := strings.ToLower(column)
		if _, explicit := p.sources[key]; !explicit {
			p.sources[key] = []columnSource{{p.qualifier + "." + column, true}}
		}
	}
	return nil
}

// Accept "source AS alias" only for a matching selection on the server.
func (p projection) key(name string) string {
	if parts := strings.Fields(name); len(parts) == 3 && strings.EqualFold(parts[1], "as") {
		for _, source := range p.sources[strings.ToLower(parts[2])] {
			if source.direct && strings.EqualFold(source.name, parts[0]) {
				return parts[2]
			}
		}
	}
	return name
}

// Every source of a duplicate alias participates in the blacklist. Resolve
// only unambiguous plain names, leaving computed expressions to callbacks.
func (p projection) resolve(name string, config Config) (string, bool) {
	if strings.Contains(name, ".") {
		return name, true
	}
	sources, exact := p.sources[strings.ToLower(name)]
	if !exact {
		sources = p.sources[policyName(name)]
	}
	for _, source := range sources {
		if config.deniedSource(strings.ToLower(source.name)) {
			return name, false
		}
	}
	if exact && len(sources) == 1 && sources[0].direct && identifier.MatchString(sources[0].name) {
		return sources[0].name, true
	}
	if !exact && len(p.wildcards) == 1 {
		for table := range p.wildcards {
			if identifier.MatchString(table) {
				return table + "." + name, true
			}
		}
	}
	return name, true
}
