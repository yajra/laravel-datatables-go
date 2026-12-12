package handlers

import (
	dt "github.com/yajra/laravel-datatables-go"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"
)

type User struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

func columns() []dt.Column {
	return []dt.Column{dt.Col("id").Title("ID").Width("20%"), dt.Col("name").RenderText()}
}

func source(r *web.Request) string {
	switch v := r.URL.Query().Get("source"); v {
	case "query", "collection":
		return v
	default:
		return "model"
	}
}

func options(engine string) *dt.HTMLBuilder {
	if engine == "model" {
		engine = "data"
	}
	return dt.HTML("users").Label("Users").Class("display striped").
		PostAjax("/users/"+engine).Columns(columns()...).OrderBy(0, "asc").
		OrderMulti(true).PageLength(25).PagingType("simple_numbers")
}

func Index(r *web.Request) *web.Response {
	engine := source(r)
	html := options(engine)
	return web.View("table", dt.Row{
		"page": "users", "title": "Users", "source": engine,
		"datatable_table": html.Table(), "datatable_options": html,
	})
}

func ShowOptions(r *web.Request) *web.Response { return web.JSON(options(source(r))) }

// Users returns a resource action for a GET or POST draw. The browser renders
// names as text, so each engine returns raw JSON fields.
func Users(engine string) web.Handler {
	return func(r *web.Request) *web.Response {
		d := dt.From(r)
		switch engine {
		case "collection":
			rows, err := model.Query[User]().Get(r)
			if err != nil {
				return web.Fail(err)
			}
			return d.Collection(rows).Columns(columns()...).EscapeColumns().ToJSON()
		case "query":
			return d.Query[User](db.Table("users")).Columns(columns()...).EscapeColumns().ToJSON()
		default:
			return d.Model(model.Query[User]()).Columns(columns()...).EscapeColumns().ToJSON()
		}
	}
}

func buttons() dt.DataTable {
	return dt.DataTable{
		HTML: dt.HTML("users").Label("Export users").PostAjax("/buttons").Columns(columns()...).
			OrderBy(0, "asc").OrderMulti(true).Buttons(dt.Reload(), dt.Reset(), dt.CSV("users.csv")),
		Source: func(d *dt.DataTables) (dt.Source, error) {
			return d.Model(model.Query[User]()).EscapeColumns(), nil
		},
		ViewData: dt.Row{"page": "buttons", "title": "Buttons"},
	}
}

func ButtonsIndex(r *web.Request) *web.Response { return buttons().Render(r, "table") }
func ButtonsStore(r *web.Request) *web.Response { return buttons().Respond(dt.From(r)) }
