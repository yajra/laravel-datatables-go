// Package datatables serves DataTables draws from Laravel for Go applications.
package datatables

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/web"
)

// Config holds the defaults for each new table. A nil Whitelist or Escape
// includes all fields. An explicitly empty slice includes none.
type Config struct {
	IndexColumn                                                 string
	MaxLength                                                   int
	Error                                                       string
	Debug                                                       bool
	Smart, MultiTerm, CaseInsensitive, StartsWith, UseWildcards bool
	Blacklist, Whitelist, Raw, Escape, Excess                   []string
	Headers                                                     map[string]string
	Pretty                                                      bool
}

// Package installs DataTables in laravel.Options.Packages.
type Package struct {
	configure []func(*Config)
}

type service struct{ config Config }

var _ laravel.Package = (*Package)(nil)

// New runs each configurator after reading the application's environment.
func New(configure ...func(*Config)) *Package { return &Package{configure: configure} }

func (p *Package) Register(app *laravel.Registrar) error {
	env := app.Env()
	cfg := Config{
		IndexColumn: env.String("DATATABLES_INDEX_COLUMN", "DT_RowIndex"),
		MaxLength:   env.Int("DATATABLES_MAX_LENGTH", 100),
		Error:       env.String("DATATABLES_ERROR", ""),
		Debug:       app.Config().App.Debug,
		Smart:       true, MultiTerm: true, CaseInsensitive: true,
		Blacklist: []string{"password", "remember_token"},
		Raw:       []string{"action"}, Excess: []string{"rn", "row_num"},
		Headers: map[string]string{},
	}
	for _, change := range p.configure {
		change(&cfg)
	}
	if cfg.MaxLength < 0 {
		return fmt.Errorf("datatables: DATATABLES_MAX_LENGTH must be nonnegative")
	}
	if strings.TrimSpace(cfg.IndexColumn) == "" {
		return fmt.Errorf("datatables: DATATABLES_INDEX_COLUMN cannot be empty")
	}
	// The caller may reuse the configuration inputs for other applications.
	cfg.Whitelist = slices.Clone(cfg.Whitelist)
	cfg.Blacklist = slices.Clone(cfg.Blacklist)
	cfg.Raw = slices.Clone(cfg.Raw)
	cfg.Escape = slices.Clone(cfg.Escape)
	cfg.Excess = slices.Clone(cfg.Excess)
	cfg.Headers = maps.Clone(cfg.Headers)
	// A new service on every registration keeps applications independent,
	// including Laravel's separate migration registration pass.
	app.Services(&service{cfg})
	return registerAssets(app)
}

// DataTables carries one request. Each table gets its own copy of the settings.
type DataTables struct {
	ctx    context.Context
	input  Input
	config Config
	err    error
}

// From reads a DataTables request using Laravel's parsed query and body.
func From(r *web.Request) *DataTables {
	in, err := r.Query[Input]()
	if err == nil && r.Method != "GET" && r.Method != "HEAD" {
		var body Input
		body, err = r.Bind[Input]()
		if err == nil && r.URL.RawQuery != "" {
			// Bind zeros missing fields. Preserve only query parameters whose
			// top-level key is absent from the body, even for zero/empty values.
			var values map[string]any
			values, err = r.Bind[map[string]any]()
			if _, ok := values["draw"]; !ok {
				body.Draw = in.Draw
			}
			if _, ok := values["start"]; !ok {
				body.Start = in.Start
			}
			if _, ok := values["length"]; !ok {
				body.Length = in.Length
			}
			if _, ok := values["search"]; !ok {
				body.Search = in.Search
			}
			if _, ok := values["columns"]; !ok {
				body.Columns = in.Columns
			}
			if _, ok := values["order"]; !ok {
				body.Order = in.Order
			}
			if _, ok := values["searchPanes"]; !ok {
				body.SearchPanes = in.SearchPanes
			}
			if _, ok := values["action"]; !ok {
				body.Action = in.Action
			}
		}
		in = body
	}
	dt := For(r, in)
	dt.err = err
	return dt
}

// For starts a draw with explicit input, including from a job or transaction.
func For(ctx context.Context, in Input) *DataTables {
	return &DataTables{ctx: ctx, input: in, config: laravel.ServicesOf[*service](ctx).config}
}

// Input returns the DataTables parameters for this draw.
func (d *DataTables) Input() Input { return d.input }
