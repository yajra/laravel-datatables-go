package datatables

import (
	"maps"

	"go.laravel.com/web"
)

// Source is implemented by collection, paginator, model and query tables.
type Source interface {
	respond(columns []Column, filename string) *web.Response
}

// DataTable shares a single set of columns across a page, draws and exports.
// Source is called only for data requests, so expensive queries stay lazy.
type DataTable struct {
	HTML     *HTMLBuilder
	Source   func(*DataTables) (Source, error)
	ViewData Row
}

// Render answers a page visit with a Laravel view, or serves a draw or CSV.
func (s DataTable) Render(r *web.Request, view string) *web.Response {
	d := From(r)
	if d.err != nil {
		return web.Fail(d.err)
	}
	if d.input.Draw != nil || d.input.Action == "csv" {
		return s.Respond(d)
	}
	data := Row{}
	maps.Copy(data, s.ViewData)
	data["datatable_table"] = s.HTML.Table()
	data["datatable_options"] = s.HTML
	return web.View(view, data)
}

// Respond handles a separate data endpoint, including POST submissions.
func (s DataTable) Respond(d *DataTables) *web.Response {
	if d.err != nil {
		return web.Fail(d.err)
	}
	source, err := s.Source(d)
	if err != nil {
		return web.Fail(err)
	}
	filename := "export.csv"
	for _, b := range s.HTML.options.Buttons {
		if b.Kind == "csv" {
			filename = b.Filename
			break
		}
	}
	return source.respond(s.HTML.options.Columns, filename)
}
