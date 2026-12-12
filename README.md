# Laravel DataTables for Go

Serve [DataTables server-side draws](https://datatables.net/manual/server-side) in Laravel for Go. This module targets Go 1.27 and `go.laravel.com v0.3.0`.

## Install

```sh
go get github.com/yajra/laravel-datatables-go@main
```

In `bootstrap/app.go`, add `datatables.New()` to your existing `Packages` slice. Here is a complete example with an API route.

```go
package bootstrap

import (
    "github.com/yajra/laravel-datatables-go"
    laravel "go.laravel.com"
    "go.laravel.com/config"
    "go.laravel.com/routing"
    "go.laravel.com/web"
)

func Options() laravel.Options {
    return laravel.Options{
        Packages: []laravel.Package{datatables.New()},
        Routes: laravel.Routes{API: func(router *routing.Router, _ *config.Config) {
            router.Post("/users", users)
        }},
    }
}

func users(r *web.Request) *web.Response {
    rows := []datatables.Row{
        {"id": 1, "name": "Ada"},
        {"id": 2, "name": "Grace"},
    }
    return datatables.From(r).Collection(rows).AddIndexColumn().ToJSON()
}
```

Send a request to the application's API route.

```sh
curl -X POST http://127.0.0.1:8000/api/users \
  -d 'draw=5&start=1&length=1&columns[0][data]=id&order[0][column]=0&order[0][dir]=asc'
```

```json
{"draw":5,"recordsTotal":2,"recordsFiltered":2,"data":[{"id":2,"name":"Grace","DT_RowIndex":2}]}
```

## Collections

Use `Collection` for loaded slices of structs or maps. Structs follow their JSON field names. `Paginator` accepts a Laravel paginator and keeps its total without filtering or paging the slice a second time. `For(ctx, input)` accepts an explicit `datatables.Input` in a Laravel job or transaction.

Query strings, URL-encoded forms and JSON bodies use the DataTables protocol. Body keys take precedence. Global search matches all space-separated terms across searchable columns. Per-column search accepts Go regular expressions. Ordering is stable, with natural comparison for names such as Item2 and Item10.

- `Columns(datatables.Col("id"), datatables.Col("name"))` pins the field order. `Only("id", "name")` restricts the JSON fields.
- `AddColumn`, `EditColumn` and row metadata callbacks receive the original, typed item. Strings are HTML-escaped by default except `action`. Use `RawColumns` only for trusted HTML.
- `DATATABLES_MAX_LENGTH` limits a draw, including `length=-1` or omitted bounds. Zero means unlimited. `IgnoreMaxLength()` applies to one table. `DATATABLES_INDEX_COLUMN` defaults to `DT_RowIndex`.
- `DATATABLES_ERROR` sets a friendly error message. An empty setting delegates errors to Laravel in production. Use `throw` to always delegate. Disable application debug mode in production.

## Models and SQL queries

Choose your database driver in the application. Each example uses the current Laravel request for counts and row retrieval. Pass an unpaged builder with the application's constraints already applied.

```go
// model.Query keeps the model's relationships and scoped query.
return datatables.From(r).Model(model.Query[User]().WhereEq("active", true)).
    Columns(datatables.Col("id"), datatables.Col("name")).
    AddIndexColumn().ToJSON()

// Query[Summary] uses the db package's typed scan for the page.
type Summary struct {
    ID   int64  `json:"id"`
    Name string `json:"name"`
}
return datatables.From(r).Query[Summary](db.Table("users").Select("id", "name")).
    Columns(datatables.Col("id"), datatables.Col("name")).ToJSON()
```

The database handles search, multi-column ordering, limits and offsets. A requested order replaces the builder's existing order. Without an active sort the original order remains. Unfiltered draws reuse the total. `SetTotalRecords`, `SetFilteredRecords` and `SkipTotalRecords` avoid unnecessary counts. The SQL engines include the PHP response field `disableOrdering`.

Use `Columns` on public endpoints to pin browser positions to known server fields. With no definitions, the model engine checks submitted names against model fields, and the query engine accepts qualified SQL identifiers. Neither field selection nor the search blacklist hides response data. Restrict the projection, use JSON tags or call `Only` to hide fields.

Configure SQL hooks before common formatting methods. For example, search a loaded relationship with a typed Laravel query.

```go
return datatables.From(r).Model(model.Query[User]().With("posts")).
    Columns(datatables.Col("name"), datatables.Col("posts.title").Orderable(false)).
    FilterColumn("posts.title", func(q *model.Builder[User], term string) *model.Builder[User] {
        return q.WhereHas("posts", func(posts *model.Builder[Post]) *model.Builder[Post] {
            return posts.WhereLike("title", "%"+term+"%", false)
        })
    }).ToJSON()
```

`FilterColumn` gets the original search term. Use it for database-specific regular expressions. `OrderColumn` receives a `db.Direction`. A custom `Filter` can keep or replace global search, and `Order` replaces all sorting. `WithQuery` computes metadata on the final page query.

## HTML and Buttons

Define columns once for the browser, the database and the CSV export. The application's handler owns the route. A `DataTable` builds its source lazily on draw and export requests.

```go
func members(r *web.Request) *web.Response {
    table := datatables.DataTable{
        HTML: datatables.HTML("members").PostAjax("/members").
            Columns(datatables.Col("id").Title("ID"), datatables.Col("name").RenderText()).
            OrderBy(0, "asc").PageLength(25).
            Buttons(datatables.Reload(), datatables.Reset(), datatables.CSV("members.csv")),
        Source: func(d *datatables.DataTables) (datatables.Source, error) {
            return d.Model(model.Query[User]()).Only("id", "name").EscapeColumns(), nil
        },
    }
    return table.Render(r, "members")
}
```

Register GET and POST for `/members` in your web routes. `Render` answers a page visit with the requested view and handles `draw` or `action=csv` on the same URL. To split the handlers, use `table.Respond(datatables.From(r))` in the POST handler. Include DataTables JS and CSS in the layout. In the view, pass the JSON options directly to the helper.

```html
{{.datatable_table}}
<script type="module">
    import { mountDataTable } from '/vendor/datatables/datatables.js'
    const options = {{.datatable_options}}
    options.ajax.headers = { 'X-CSRF-TOKEN': {{csrfToken}} }
    mountDataTable(document.querySelector('#members'), options)
</script>
```

The example leaves values raw for the client's text renderer. Use one layer of escaping per display field. The package serves its helper under `/vendor/datatables/`. It does not bundle DataTables itself.

A standalone table's `Respond()` also handles CSV when you pass explicit server columns. Export uses the active search and order across all pages, skips SQL counts, and includes only visible, exportable columns. Values come from serialized rows by data path, including array indexes and escaped dots. CSV is buffered in memory and protects formula-like text cells. Use `ToJSON()` to keep an endpoint JSON-only.

## Checks

```sh
export GOWORK=off
gofmt -l .
go mod tidy -diff
go vet ./...
go test ./...
go test -race ./...
```

The request and response fixtures in `testdata/draws.json` were captured from `yajra/laravel-datatables-oracle` at `3ee68a8` using Laravel 13, SQLite, `addIndexColumn()` and debug mode off.

The database tests use in-memory SQLite by default. Set `DATATABLES_TEST_DATABASE_URL` to a dedicated PostgreSQL, MariaDB or MySQL test database to exercise that driver with session-local temporary tables.

[MIT license](LICENSE.md)
