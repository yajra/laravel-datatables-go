# Laravel DataTables for Go

Serve [DataTables server-side draws](https://datatables.net/manual/server-side) in Laravel for Go. This module targets Go 1.27 and supports `go.laravel.com` v0.3.0 and v0.4.0.

## Install

```sh
go get go.yajrabox.com/datatables@latest
```

In `bootstrap/app.go`, add `datatables.New()` to your existing `Packages` slice. Here is a complete example with an API route.

```go
package bootstrap

import (
    laravel "go.laravel.com"
    "go.laravel.com/config"
    "go.laravel.com/routing"
    "go.laravel.com/web"
    "go.yajrabox.com/datatables"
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

## Run the SQLite demo

From this repository run `./demo` and open [the local app](http://127.0.0.1:18351/). Use `./demo -port 9000` to change the port. The example binds to loopback and loads DataTables 3.1.6 JS and CSS from its CDN.

- **Data sources** compares a Laravel model, a query builder and an in-memory collection over the same 100,000 users. Switch between them and try paging, ordering and search. The page sends POST draws with the session CSRF token. `GET /users/options?source=query` returns the browser configuration.
- **Buttons** exports the full filtered, ordered result to `users.csv`, reloads a draw or clears search.
- **Editor** uses a separate three-user table. It opens in read-only mode without the licensed client. To enable the controls, supply your own Editor 3 files at `examples/sqlite/public/editor/dataTables.editor.js` and `examples/sqlite/public/editor/editor.dataTables.css`, then refresh. Try inline edits, duplication, attachments, Trash, restore, permanent deletion and the custom count action.

The example creates `examples/sqlite/database/users.sqlite` on first use. Edits survive restarts. Uploaded files are stored under `examples/sqlite/storage/app/public/editor/`. The sample accepts PNG, JPEG and PDF files up to 2 MiB. It uses a local in-memory session and local-only authorization. Use your own authentication, record scopes and attachment ownership checks in an application.

## Collections

Use `Collection` for loaded slices of structs or maps. Structs follow their JSON field names. `Paginator` accepts a Laravel paginator and keeps its total without filtering or paging the slice a second time. `For(ctx, input)` accepts an explicit `datatables.Input` in a Laravel job or transaction.

Query strings, URL-encoded forms and JSON bodies use the DataTables protocol. Body keys take precedence. Global search matches all space-separated terms across searchable columns. Ordering is stable, with natural comparison for names such as Item2 and Item10.

As in [PHP DataTables 13.3.3](https://github.com/yajra/laravel-datatables/releases/tag/v13.3.3), collection searches treat client patterns as literal text by default. To accept Go regular expressions on a field, use `datatables.From(r).Collection(rows).AllowRegex("name").ToJSON()`. The client must also send `regex=true` for that column. Patterns are limited to 256 bytes, each value to 4,096 bytes and all approved columns together to 1,000 match attempts per draw. Invalid patterns and exceeded limits return an error.

- `Columns(datatables.Col("id"), datatables.Col("name"))` pins the field order. `Only("id", "name")` restricts the JSON fields.
- `AddColumn`, `EditColumn` and row metadata callbacks receive the original, typed item. Strings are HTML-escaped by default except `action`. Use `RawColumns` only for trusted HTML. For nested values, specify the exact path, such as `posts.0.title`. Marking `posts` as raw leaves its children escaped.
- `DATATABLES_MAX_LENGTH` defaults to 100. Omitted, nonpositive and oversized lengths use the cap, starting at the requested offset. Zero disables the cap. CSV exports include all filtered rows. `IgnoreMaxLength()` applies to one table. `DATATABLES_INDEX_COLUMN` defaults to `DT_RowIndex`.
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

Use `Columns` on public endpoints to pin browser positions to known server fields. With no definitions, the model engine checks submitted names against model fields, and the query engine accepts qualified SQL identifiers. Use `Whitelist` to limit search and ordering to specific names. For a server column like `Col("name").Name("users.name")`, either name works. A browser alias cannot authorize a different SQL field. The default blacklist excludes `password` and `remember_token` from search and ordering. To limit response data, restrict the projection, use JSON tags or call `Only`.

Use `PushToBlacklist("users.email")` to keep the defaults and add a restriction. Matching is case-insensitive. A bare `email` restriction applies to all tables, while `users.email` blocks the unqualified name and leaves `contacts.email` available. SQL searches and ordering check both the alias and its selected source column. Use explicit filters and ordering callbacks for computed SQL expressions.

For joins that select `*` or several table wildcards, bare names can require one lookup of the root table on the request's database connection. Use qualified names such as `users.id` and `posts.title` to avoid that lookup, especially when the builder uses another connection.

### To-many relations

As in [PHP Core 13.3.4](https://github.com/yajra/laravel-datatables/releases/tag/v13.3.4), a search or sort on a to-many relation returns each parent once. Use `Relation` on a model or query before formatting. The arguments are the public path, related query, foreign key, unique parent key and allowed field mappings.

```go
return datatables.From(r).Model(model.Query[User]().With("posts")).
    Relation("posts", db.Table("posts as p"), "p.user_id", "users.id",
        map[string]string{"title": "p.title"}).
    Columns(datatables.Col("name"), datatables.Col("posts.title")).ToJSON()
```

The application supplies the related query because Laravel keeps eager-load constraints private. Use the same tenant, visibility and soft-delete conditions as the eager load. A nested path such as `teams.roles` can use a query joined through a pivot. Qualify both keys with their actual table names or aliases. For an existing join that intentionally returns one row per match, continue using ordinary qualified columns.

A column search or ColumnControl filter also limits which related rows determine the order. Ascending order uses the lowest matching non-null value and descending order uses the highest. The parent key breaks ties after all requested columns. An `empty` filter includes parents with no related rows. On PostgreSQL, sorting a distinct model selection loads the ordered page's keys through the original model builder to retain eager loading.

`FilterColumn` gets the original search term. Use it for database-specific regular expressions. `OrderColumn` receives a `db.Direction`. A custom `Filter` can keep or replace global search, and `Order` replaces all sorting. `WithQuery` computes metadata on the final page query.

### SearchPanes and ColumnControl

Register SQL panes with `SearchPane`. The response includes the options in `searchPanes.options`. The model and query engines apply the selected values with `WhereIn`. Unregistered panes are ignored. Supply `FilterPane` for a custom scope. Collections can return pane options and filter with `FilterRows`.

```go
return datatables.From(r).Model(model.Query[User]()).
    Columns(datatables.Col("name"), datatables.Col("team")).
    SearchPane("team", []datatables.Row{
        {"label": "Design", "value": "Design"},
        {"label": "Engineering", "value": "Engineering"},
    }).OrderByNullsLast().ToJSON()
```

SQL draws also accept `columns[i][columnControl]` for searchable fields. Lists, text matches, numeric comparisons, null checks and date comparisons combine with the existing query and global search. A `search.value` array becomes a space-separated keyword. A nonempty `list` takes precedence. Date controls support ISO dates and common numeric PHP masks such as `d/m/Y`. Invalid dates are ignored. A custom `FilterColumn` receives the prepared pattern or comma-separated list for ColumnControl. `OrderByNullsLast()` places nulls last for ordinary SQL sorting in either direction.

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

## Editor

The `editor` subpackage handles DataTables Editor submissions. Your application supplies a Laravel model, an explicit set of writable fields and authorization. Install the handler on a protected web route.

```go
import (
    "go.laravel.com/validation"
    "go.laravel.com/validation/rule"
    "go.yajrabox.com/datatables/editor"
)

func memberRules(m *Member) validation.Rules {
    return validation.For(m,
        rule.Field(&m.Name, rule.Required, rule.Max(100)),
        rule.Field(&m.Team, rule.Required, rule.Max(100)),
    )
}

// In the application's route registration function
members := editor.Editor[Member]{
    Fields:      []string{"name", "team"},
    Authorize:   authorizeMembers,
    CreateRules: memberRules,
    EditRules:   memberRules,
    DeletedAt:   "deleted_at",
}
router.Post("/members/editor", members.Process)
```

- Use a model with an `ID` field and matching `json` tags. Declare writable fields by JSON name. The server rejects unknown keys, the primary key and the deletion marker. `EditRules` validates the merged model, so partial changes retain existing values. Return `editor.Field` or `editor.Message` from a hook to report a business error.
- `Scope` limits the model query. Set `Connection` for a named database. Use `Before` to assign server-owned values on creation. Each create, edit or remove batch runs in one transaction, including validation and the `Before` and `After` hooks. Use the hook's context for more database calls. An error rolls back the batch, including inside a caller's transaction.
- Set `DeletedAt` to a nullable timestamp column for soft deletion, restore and permanent deletion. Leave it empty for ordinary delete. `ActiveQuery()` and the `read` action exclude deleted rows. `read` accepts an `ids` array. The editor accepts up to 100 rows and a 64 KiB form or JSON body.
- `Actions` maps custom names to Laravel handlers. Authorization runs first and the handler owns any transaction it needs.
- For multipart uploads, register `UploadRules` per field. Editor stores files on the `public` disk under `editor/` by default. Override `UploadDisk` and `UploadDirectory` for a different public location. The upload response contains `upload.id` and `files.files[id]`. Saving an attachment ID is a separate edit. Validate that the reference belongs to an allowed upload.
- The browser's Duplicate button submits a fresh create. Pass the licensed Editor instance to `mountDataTable(element, options, { editor })`. Supply `selectedRows` when using checkboxes instead of DataTables Select. Keep editable values raw and render them as text in the browser.

### Editor permissions

[PHP Editor 13.1.0](https://github.com/yajra/laravel-datatables-editor/releases/tag/v13.1.0) adds per-editor policies and per-action overrides. These checks are opt-in. Keep authentication middleware and the existing request-wide `Authorize` hook. Configure permissions before registering `members.Process`.

```go
members.Policy = editor.Policy[Member]{
    "update": func(ctx context.Context, record *Member) error {
        return auth.Authorize(ctx, func(_ context.Context, actor *User) error {
            return auth.Allow(actor.ID == record.ID)
        })
    },
}
members.ActionPermissions = map[string]editor.Permission{
    "read":   editor.Allow(),
    "remove": editor.Deny(),
    "edit":   editor.Ability("update"),
}
```

With a policy, `read`, `edit` and `remove` use `view`, `update` and `delete`. Other actions use their own names, including `restore`, `forceDelete`, `create`, `upload` and registered custom handlers. Missing abilities deny access. Only an explicit `editor.Ability` can fall back to a named check in `members.Gates` if the policy lacks that ability. With no policy, only mapped actions are checked.

Create, upload and custom actions pass a nil record before validation, storage or dispatch. Custom handlers authorize any records they load. Row checks receive the original scoped record before changes. Return a Laravel `*auth.Denial` for a safe Editor error with an HTTP status, an escaped message and empty data. Denying any row rolls back the batch.

## Checks

```sh
export GOWORK=off
gofmt -l .
go mod tidy -diff
go vet ./...
go test ./...
go test -race ./...
(cd examples/sqlite && go mod tidy -diff && go vet ./... && go test ./... && go test -race ./...)
node --check public/datatables.js
node --check examples/sqlite/public/demo.js
sh -n demo
python3 -B -m unittest discover -s .github/scripts
actionlint .github/workflows/*.yml
```

The request and response fixtures in `testdata/draws.json` were captured from `yajra/laravel-datatables-oracle` at `3ee68a8` with the page limit disabled, using Laravel 13, SQLite, `addIndexColumn()` and debug mode off. The additional query and model cases in `testdata/sql_filters.json` record row IDs from PHP for SearchPanes and ColumnControl.

Run `go test -run '^$' -bench BenchmarkCollection -benchmem .` to measure paging, sorting and filtering 100,000 loaded rows. Plain paging converts just the requested slice. Sorting and filtering process the collection in memory. Use a model or query builder to keep that work in SQL for large datasets.

The database tests use in-memory SQLite by default. Set `DATATABLES_TEST_DATABASE_URL` to a dedicated PostgreSQL, MariaDB or MySQL test database. Tests use temporary tables. MySQL also needs permission to create and drop a uniquely named fixture because it cannot read the same temporary table twice in one statement.

## Publishing

CI checks pull requests, manual CI runs and the exact commit selected for publication. It runs both Go modules on SQLite, checks the browser scripts, and exercises the library against PostgreSQL, MariaDB and MySQL.

Only a maintainer should run **Actions → Publish Go module → Run workflow** on `main`. Confirm the intended commit and version first. A pushed version tag makes the root Go module available to consumers. The example app is a separate development module.

- Enter an explicit first tag such as `v0.1.0`. Later, choose a newer stable version or leave the field blank to infer it from Conventional Commits. On v0 a feature or breaking change increments the minor version. Fixes, performance changes and reverts increment the patch version. Documentation or CI changes alone do not generate a tag.
- The workflow verifies that `main` still points to the tested commit, creates a new tag and publishes release notes. It leaves `go.mod` unchanged.
- If the tag exists and the GitHub Release is missing, verify the tag and commit, supply that exact tag and enable `sync_only`. This recovers the release without moving the tag or creating a second one.

[MIT license](LICENSE.md)
