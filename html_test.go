package datatables_test

import (
	"net/url"
	"strings"
	"testing"
	"testing/fstest"

	dt "github.com/yajra/laravel-datatables-go"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

func TestHTMLAndAsset(t *testing.T) {
	h := dt.HTML(`items"`).Label("Items & stock").Class("display striped").PostAjax("/stock").
		Columns(dt.Col("productName").Name("products.name").TitleAttr(`Product "name"`).RenderText(),
			dt.Computed("stock").Title("In <stock>").Footer("A & B").Width("10%").ClassName("right").DefaultContent("0")).
		OrderBy(0, "asc").PageLength(25).OrderMulti(true).PagingType("simple_numbers").
		Buttons(dt.Reload(), dt.Reset(), dt.CSV("products.csv"), dt.DuplicateSingle(), dt.ForceDeleteSingle(), dt.Restore())
	for _, want := range []string{`id="items&quot;"`, `aria-label="Items &amp; stock"`, `title="Product &quot;name&quot;">Product Name</th>`, `In &lt;stock&gt;`, `<tfoot><tr><th></th><th>A &amp; B</th></tr></tfoot>`} {
		if !strings.Contains(string(h.Table()), want) {
			t.Errorf("%q missing from %s", want, h.Table())
		}
	}
	client := testApp(t, func(r *web.Request) *web.Response { return web.JSON(h) })
	client.GetJSON("/api/users").AssertOK().
		AssertJSONPath("ajax.type", "POST").AssertJSONPath("ajax.url", "/stock").
		AssertJSONPath("columns.0.name", "products.name").AssertJSONPath("columns.0.render.0", "text").
		AssertJSONPath("columns.1.title", "In &lt;stock&gt;").AssertJSONPath("columns.1.orderable", false).
		AssertJSONPath("buttons.2.filename", "products.csv").AssertJSONPath("buttons.4.kind", "forceDeleteSingle").
		AssertJSONPath("order.0.1", "asc").AssertJSONPath("pageLength", 25)
	client.Get("/vendor/datatables/datatables.js").AssertOK().AssertSeeHTML("export function mountDataTable")
	client.Get("/vendor/datatables/go.mod").AssertNotFound()
}

func TestTableService(t *testing.T) {
	f := baseline(t)
	calls := 0
	service := dt.DataTable{
		HTML:     dt.HTML("users").PostAjax("/api/users").Columns(dt.Col("id").Title("ID"), dt.Col("name"), dt.Col("color").Visible(false)).Buttons(dt.CSV("members.csv")),
		ViewData: dt.Row{"title": "Members"},
		Source:   func(d *dt.DataTables) (dt.Source, error) { calls++; return d.Collection(f.Rows), nil },
	}
	views := fstest.MapFS{"users.html": {Data: []byte(`<h1>{{.title}}</h1>{{.datatable_table}}<script>const opts = {{.datatable_options}};</script>`)}}
	client := laraveltest.New(t, laravel.Options{
		Views:    views,
		Packages: []laravel.Package{dt.New()},
		Routes: laravel.Routes{API: func(router *routing.Router, _ *config.Config) {
			router.Get("/users", func(r *web.Request) *web.Response { return service.Render(r, "users") })
			router.Post("/users", func(r *web.Request) *web.Response { return service.Respond(dt.From(r)) })
		}},
	})
	client.Get("/api/users").AssertOK().AssertViewIs("users").AssertSeeHTML(`<h1>Members</h1><table id="users"`).AssertSeeHTML(`"type":"POST"`)
	if calls != 0 {
		t.Fatal("page render queried the source")
	}
	client.GetJSON("/api/users?draw=0&start=0&length=1").AssertOK().AssertJSONCount("data", 1)
	client.PostJSON("/api/users", dt.Row{"draw": 3, "start": 0, "length": 1}).AssertOK().AssertJSONPath("draw", 3)
	params := url.Values{"action": {"csv"}, "length": {"1"}, "start": {"1"}, "search[value]": {"ad"}, "order[0][column]": {"0"}, "order[0][dir]": {"desc"}}
	res := client.Post("/api/users", params).AssertOK().AssertHeader("Content-Type", "text/csv; charset=utf-8").
		AssertHeader("Cache-Control", "private, no-store").AssertHeader("Content-Disposition", `attachment; filename="members.csv"`)
	if res.Body != "\ufeff\"ID\",\"Name\"\r\n\"5\",\"Adam\"\r\n\"1\",\"Ada\"\r\n" {
		t.Fatalf("%q", res.Body)
	}
	if calls != 3 {
		t.Fatalf("source calls: %d", calls)
	}
}

func TestCSVEscapingAndColumnSelection(t *testing.T) {
	rows := []dt.Row{{
		"profile": dt.Row{"full.name": "  =X, \"Y\""}, "phone": []string{"\t123"}, "stock": -2, "secret": "private", "raw": "Anne & <Lin>",
	}}
	client := testApp(t, func(r *web.Request) *web.Response {
		table := dt.From(r).Collection(rows)
		if r.URL.Query().Has("noColumns") {
			return table.Respond()
		}
		if r.URL.Query().Has("json") {
			return table.ToJSON()
		}
		return table.Columns(dt.Col(`profile.full\.name`).Title("=Name"), dt.Col("phone.0").Title("Phone"), dt.Col("stock"), dt.Col("secret").Exportable(false), dt.Col("raw"), dt.Col("missing")).Respond()
	})
	client.GetJSON("/api/users?action=csv&json").AssertOK().AssertJSONCount("data", 1)
	client.Get("/api/users?action=csv&noColumns").AssertStatus(422)
	res := client.Get("/api/users?action=csv").AssertOK()
	want := "\ufeff\"'=Name\",\"Phone\",\"Stock\",\"Raw\",\"Missing\"\r\n\"'  =X, \"\"Y\"\"\",\"'\t123\",\"-2\",\"Anne & <Lin>\",\"\"\r\n"
	if res.Body != want {
		t.Fatalf("got %q, want %q", res.Body, want)
	}
}

func TestSQLExportDoesNotCountOrPage(t *testing.T) {
	for _, source := range []string{"model", "query"} {
		t.Run(source, func(t *testing.T) {
			client, sql := databaseClient(t, func(r *web.Request) *web.Response {
				cols := []dt.Column{dt.Col("id").Title("ID"), dt.Col("name")}
				if source == "model" {
					return dt.From(r).Model(model.Query[user]().WhereLe("id", 6)).Columns(cols...).Respond()
				}
				return dt.From(r).Query[user](db.Table("users").WhereLe("id", 6)).Columns(cols...).Respond()
			})
			out := client.Post("/api/users", url.Values{"action": {"csv"}, "search[value]": {"ad"}, "start": {"1"}, "length": {"1"}, "order[0][column]": {"0"}, "order[0][dir]": {"desc"}}).AssertOK()
			if out.Body != "\ufeff\"ID\",\"Name\"\r\n\"5\",\"Adam\"\r\n\"1\",\"Ada\"\r\n" {
				t.Fatal(out.Body)
			}
			if len(*sql) != 1 || strings.Contains((*sql)[0], "limit") || strings.Contains((*sql)[0], "count(") {
				t.Fatal(*sql)
			}
		})
	}
}
