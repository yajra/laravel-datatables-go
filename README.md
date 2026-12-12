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

[MIT license](LICENSE.md)
