package datatables_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/laraveltest"
	"go.laravel.com/pagination"
	"go.laravel.com/routing"
	"go.laravel.com/web"
	dt "go.yajrabox.com/datatables"
)

type user struct {
	ID    int     `json:"id"`
	Name  string  `json:"name"`
	Color *string `json:"color"`
}

func (user) TableName() string { return "users" }

type fixture struct {
	Rows  []user
	Cases map[string]struct{ Input, Want, SQL dt.Row }
}

// Captured from the PHP core at 3ee68a8 with debugging disabled. Each
// input was POSTed through each of the three engines with addIndexColumn.
func baseline(t *testing.T) fixture {
	t.Helper()
	b, err := os.ReadFile("testdata/draws.json")
	if err != nil {
		t.Fatal(err)
	}
	var f fixture
	if err = json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

func testApp(t *testing.T, handler web.Handler, configure ...func(*dt.Config)) *laraveltest.Client {
	t.Helper()
	return laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{dt.New(configure...)},
		Routes: laravel.Routes{API: func(router *routing.Router, _ *config.Config) {
			router.Get("/users", handler)
			router.Post("/users", handler)
		}},
	}, laraveltest.Env(map[string]string{"APP_DEBUG": "false"}))
}

func TestCollectionPHP(t *testing.T) {
	f := baseline(t)
	for name, tc := range f.Cases {
		t.Run(name, func(t *testing.T) {
			client := testApp(t, func(r *web.Request) *web.Response {
				return dt.From(r).Collection(f.Rows).IgnoreMaxLength().AddIndexColumn().ToJSON()
			})
			client.PostJSON("/api/users", tc.Input).AssertOK().AssertHeader("Content-Type", "application/json").AssertExactJSON(tc.Want)
		})
	}
}

func TestRequestForms(t *testing.T) {
	f := baseline(t)
	client := testApp(t, func(r *web.Request) *web.Response {
		return dt.From(r).Collection(f.Rows).AddIndexColumn().ToJSON()
	})
	params := url.Values{
		"columns[0][data]": {"id"}, "columns[1][data]": {"name"}, "columns[2][data]": {"color"},
		"search[value]": {"A"}, "order[0][column]": {"0"}, "order[0][dir]": {"desc"},
		"start": {"1"}, "length": {"2"}, "draw": {"5"},
	}
	want := f.Cases["global"].Want
	client.GetJSON("/api/users?" + params.Encode()).AssertOK().AssertExactJSON(want)
	params.Del("length")
	client.Post("/api/users?length=2&draw=8", params).AssertOK().AssertExactJSON(want)
	client.PostJSON("/api/users?draw=7&start=0", f.Cases["global"].Input).AssertOK().AssertExactJSON(want)
	client.PostJSON("/api/users", dt.Row{"columns": []dt.Row{{"data": "name"}}, "search": dt.Row{"value": []string{"a", "da"}}}).AssertJSONPath("recordsFiltered", 2)
}

func TestCollectionFormattingAndNaturalOrder(t *testing.T) {
	type item struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
		RN   int    `json:"rn"`
	}
	list := []item{{1, "Item10", 9}, {2, "item2", 8}, {3, "Other", 7}}
	client := testApp(t, func(r *web.Request) *web.Response {
		return dt.From(r).Collection(list).
			Columns(dt.Col("name")).
			AllowRegex("name").
			EditColumn("name", func(i item) any { return i.Name + "<&" }).
			AddColumn("action", func(i item) any { return "<i>" + i.Name + "</i>" }).
			SetRowID("id").SetRowClass("item").AddRowData("old", func(i item) any { return i.Name }).
			AddRowAttr("title", func(i item) any { return "<" + i.Name + ">" }).
			EditIndexColumn(func(n int, i item) any { return fmt.Sprintf("#%d", n) }).
			With("type", "items").ToJSON()
	})
	client.PostJSON("/api/users", dt.Row{"draw": 1, "start": 1, "length": 1,
		"columns": []dt.Row{{"data": "id", "search": dt.Row{"regex": true, "value": "^item[0-9]+&lt;"}}},
		"order":   []dt.Order{{Column: 0, Dir: "asc"}},
	}).AssertOK().AssertExactJSON(dt.Row{
		"draw": 1, "recordsTotal": 3, "recordsFiltered": 2, "type": "items", "data": []dt.Row{
			{"id": 1, "name": "Item10&lt;&amp;", "action": "<i>Item10</i>", "DT_RowId": 1, "DT_RowClass": "item", "DT_RowIndex": "#2", "DT_RowData": dt.Row{"old": "Item10"}, "DT_RowAttr": dt.Row{"title": "&lt;Item10&gt;"}},
		},
	})
	if list[0].Name != "Item10" {
		t.Fatal("mutated original row")
	}
}

func TestScopedSettings(t *testing.T) {
	f := baseline(t)
	client := testApp(t, func(r *web.Request) *web.Response {
		table := dt.From(r).Collection(f.Rows).AddIndexColumn()
		if r.URL.Query().Has("all") {
			table.IgnoreMaxLength()
		}
		return table.ToJSON()
	}, func(c *dt.Config) {
		c.MaxLength = 2
		c.IndexColumn = "position"
		c.Headers["X-Draw"] = "yes"
		c.Pretty = true
	})
	client.GetJSON("/api/users?all=1").AssertOK().AssertJSONCount("data", 6)
	for _, q := range []string{"", "?start=0&length=-1", "?start=0&length=0", "?start=0&length=900"} {
		res := client.GetJSON("/api/users"+q).AssertOK().AssertHeader("X-Draw", "yes").AssertJSONCount("data", 2).AssertJSONPath("data.1.position", 2)
		if !strings.Contains(res.Body, "\n    ") {
			t.Fatal("missing indentation")
		}
	}
	input := dt.Input{Start: 1, Length: 1}
	page := pagination.New(f.Rows[1:2], 45, pagination.Page{})
	got := dt.For(client.Context(), input).Paginator(page).AddIndexColumn().ToJSON()
	if !strings.Contains(string(got.Body), `"recordsFiltered": 45`) || !strings.Contains(string(got.Body), `"position": 2`) {
		t.Fatalf("unexpected paginator: %s", got.Body)
	}
	ctx, cancel := context.WithCancel(client.Context())
	cancel()
	if _, err := dt.For(ctx, input).Collection(f.Rows).ToArray(); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
}

func TestStartupRejectsBadSettings(t *testing.T) {
	for _, v := range []string{"-1", "many"} {
		app, err := laravel.New(laravel.Options{Env: config.NewEnv(map[string]string{"APP_ENV": "testing", "DATATABLES_MAX_LENGTH": v}), Packages: []laravel.Package{dt.New()}})
		if err == nil {
			app.Close()
			t.Fatal("expected startup to fail")
		}
		if !strings.Contains(err.Error(), "DATATABLES_MAX_LENGTH") {
			t.Fatal(err)
		}
	}
}

func TestErrorMessages(t *testing.T) {
	handler := func(r *web.Request) *web.Response { return dt.From(r).Collection([]user{}).MinSearchLength(3).ToJSON() }
	const endpoint = "/api/users?draw=1&search[value]=é"
	testApp(t, handler, func(c *dt.Config) { c.Error = "throw" }).GetJSON(endpoint).AssertBadRequest()
	testApp(t, handler, func(c *dt.Config) { c.Error = "Try again" }).GetJSON(endpoint).AssertOK().AssertExactJSON(dt.Row{
		"data": []dt.Row{}, "recordsTotal": 0, "recordsFiltered": 0, "draw": 1, "error": "Try again",
	})
	testApp(t, handler, func(c *dt.Config) { c.Debug = true }).GetJSON(endpoint).AssertOK().AssertJSONPath("error", "Exception Message:\n\nPlease enter at least 3 characters to search.")
}

func TestNestedAndPositional(t *testing.T) {
	f := baseline(t)
	client := testApp(t, func(r *web.Request) *web.Response {
		return dt.From(r).Collection(f.Rows[:1]).AddColumnAt(1, "hello", func(u user) any { return "Hi " + u.Name }).RemoveColumn("color").SetRowID("id").Make(false)
	})
	client.GetJSON("/api/users").AssertExactJSON(dt.Row{"draw": 0, "recordsTotal": 1, "recordsFiltered": 1,
		"data": []dt.Row{{"0": 1, "1": "Hi Ada", "2": "Ada", "DT_RowId": 1}}})
	rows := []dt.Row{{"id": uint64(9007199254740993), "customer": dt.Row{"name": "<Grace>", "private": "omit"}, "tags": []string{"<A>"}, "ignored": true}}
	projected := testApp(t, func(r *web.Request) *web.Response {
		return dt.From(r).Collection(rows).Only("id", "customer.name", "tags", "unknown").ToJSON()
	})
	res := projected.GetJSON("/api/users?columns[0][data]=customer.name&search[value]=grace").AssertJSONPath("data.0.customer.name", "&lt;Grace&gt;").AssertJSONPath("data.0.tags.0", "&lt;A&gt;")
	if strings.Contains(res.Body, "private") || !strings.Contains(res.Body, "9007199254740993") || !strings.Contains(res.Body, `"unknown":null`) {
		t.Fatal(res.Body)
	}
	if rows[0]["customer"].(dt.Row)["name"] != "<Grace>" {
		t.Fatal("mutated nested input")
	}
}

func TestCollectionStreamAndNaturalOrder(t *testing.T) {
	client := testApp(t, func(r *web.Request) *web.Response { return web.JSON(nil) })
	const last = ^uint64(0)
	rows := []dt.Row{
		{"id": last, "name": "Équipe10", "body": strings.Repeat("x", 65536)},
		{"id": last - 1, "name": "équipe2", "body": "<note>"},
		{"id": last - 2, "name": "Équipe2", "body": nil},
	}
	input := dt.Input{Columns: []dt.InputColumn{{Data: "name"}}, Order: []dt.Order{{Column: 0, Dir: "asc"}}}
	draw := func(in dt.Input) []dt.Row {
		t.Helper()
		out, err := dt.For(client.Context(), in).Collection(rows).ToArray()
		if err != nil {
			t.Fatal(err)
		}
		return out["data"].([]dt.Row)
	}
	data := draw(input)
	if data[0]["body"] != "&lt;note&gt;" || data[1]["body"] != nil || data[2]["body"] != rows[0]["body"] {
		t.Fatal("unstable order or corrupt stream")
	}
	input.Columns[0].Data = "id"
	data = draw(input)
	for i, row := range data {
		if fmt.Sprint(row["id"]) != fmt.Sprint(last-2+uint64(i)) {
			t.Errorf("ID %d lost precision or order: %v", i, row["id"])
		}
	}
}

func TestCollectionPageKeepsCountsAndCallbacks(t *testing.T) {
	f := baseline(t)
	client := testApp(t, func(r *web.Request) *web.Response { return web.JSON(nil) })
	d := dt.For(client.Context(), dt.Input{Start: 21, Length: 2})
	page := d.Collection(f.Rows).SetOffset(20).SetTotalRecords(101).SetFilteredRecords(80).AddIndexColumn()
	result, err := page.ToArray()
	if err != nil {
		t.Fatal(err)
	}
	data := result["data"].([]dt.Row)
	if result["recordsTotal"] != 101 || result["recordsFiltered"] != 80 || len(data) != 2 || data[0]["name"] != "Grace" || data[1]["DT_RowIndex"] != 23 {
		t.Fatalf("pre-sliced page: %#v", result)
	}
	n := 0
	_, err = d.Collection(f.Rows).ProcessWith(func(*user) { n++ }).ToArray()
	if err != nil || n != len(f.Rows) {
		t.Fatalf("visited %d of %d: %v", n, len(f.Rows), err)
	}
}

func TestComputedObjectsAreIsolatedAndEscaped(t *testing.T) {
	type label string
	type detail struct {
		Label string `json:"label"`
	}
	supplied := dt.Row{"nested": dt.Row{"name": "<original>"}, "flags": []string{"<flag>"}}
	client := testApp(t, func(r *web.Request) *web.Response {
		return dt.From(r).Collection([]dt.Row{{"id": 1, "class": "selected"}}).
			AddColumn("shared", func(dt.Row) any { return supplied }).
			AddColumn("details.badge", func(dt.Row) any { return detail{Label: "<typed>"} }).
			AddColumn("details.raw", func(dt.Row) any { return "<b>OK</b>" }).
			EditColumn("shared.nested.name", func(dt.Row) any { return label("<edited>") }).
			SetRowClass("class").SetRowID("id").
			AddRowData("meta", func(dt.Row) any { return map[string]string{"title": "<title>"} }).
			MergeRawColumns("details.raw").
			EditIndexColumn(func(int, dt.Row) any { return label("<index>") }).ToJSON()
	})
	for range 2 {
		client.GetJSON("/api/users").AssertOK().AssertJSONPath("data.0.shared.nested.name", "&lt;edited&gt;").
			AssertJSONPath("data.0.shared.flags.0", "&lt;flag&gt;").AssertJSONPath("data.0.details.badge.label", "&lt;typed&gt;").
			AssertJSONPath("data.0.details.raw", "<b>OK</b>").AssertJSONPath("data.0.DT_RowClass", "selected").
			AssertJSONPath("data.0.DT_RowData.meta.title", "&lt;title&gt;").AssertJSONPath("data.0.DT_RowIndex", "&lt;index&gt;")
	}
	if supplied["nested"].(dt.Row)["name"] != "<original>" {
		t.Fatalf("callback input changed: %#v", supplied)
	}
	if _, err := dt.For(client.Context(), dt.Input{}).Collection([]dt.Row{{"id": 1}}).
		AddColumn("invalid", func(dt.Row) any { return make(chan int) }).ToArray(); err == nil {
		t.Error("expected an error for an invalid computed object")
	}
}

func TestPositionalNestedProjectionAndAliases(t *testing.T) {
	rows := []dt.Row{{"id": 1, "detail": dt.Row{"name": "Ada", "age": 30}, "label.raw": "<A>", "hide.me": true}}
	client := testApp(t, func(r *web.Request) *web.Response {
		table := dt.From(r).Collection(rows)
		if r.URL.Query().Has("replace") {
			return table.With("data", []string{"custom"}).Make(false)
		}
		if r.URL.Query().Has("all") {
			return table.RemoveColumn(`hide\.me`).ToJSON()
		}
		return table.Only("detail.name", "id", "detail.age", `label\.raw`).AddIndexColumn().Make(false)
	})
	client.GetJSON("/api/users").AssertExactJSON(dt.Row{
		"draw": 0, "recordsTotal": 1, "recordsFiltered": 1, "data": []any{[]any{dt.Row{"name": "Ada", "age": 30}, 1, "&lt;A&gt;", 1}},
	})
	client.GetJSON("/api/users?replace").AssertOK().AssertJSONPath("data.0", "custom")
	if res := client.GetJSON("/api/users?all").AssertOK(); strings.Contains(res.Body, "hide.me") {
		t.Error(res.Body)
	}
}

func TestConfigUsesRegistrationSnapshot(t *testing.T) {
	whitelist, raw := []string{"name"}, []string{"action"}
	client := testApp(t, func(r *web.Request) *web.Response {
		return dt.From(r).Collection([]dt.Row{{"name": "<Ada>"}, {"name": "Grace"}}).ToJSON()
	}, func(cfg *dt.Config) {
		cfg.Whitelist = whitelist
		cfg.Raw = raw
	})
	whitelist[0] = "other"
	raw[0] = "name"
	client.GetJSON("/api/users?columns[0][data]=name&search[value]=Ada").
		AssertOK().AssertJSONPath("recordsFiltered", 1).AssertJSONPath("data.0.name", "&lt;Ada&gt;")
}

func TestDefaultPageLimit(t *testing.T) {
	rows := make([]user, 102)
	for i := range rows {
		rows[i] = user{ID: i + 1, Name: "match"}
	}
	rows[101].Name = "other"
	handler := func(r *web.Request) *web.Response {
		return dt.From(r).Collection(rows).Columns(dt.Col("id"), dt.Col("name")).Respond()
	}
	client := testApp(t, handler)
	for _, params := range []string{"", "length=-1", "start=0&length=0", "start=0&length=-2", "length=101"} {
		client.GetJSON("/api/users?"+params).AssertOK().AssertJSONCount("data", 100).
			AssertJSONPath("recordsTotal", 102).AssertJSONPath("recordsFiltered", 102)
	}
	client.GetJSON("/api/users?start=1").AssertJSONPath("data.0.id", 2).AssertJSONCount("data", 100)
	client.GetJSON("/api/users?length=3").AssertJSONCount("data", 3)
	client.GetJSON("/api/users?length=bad").AssertJSONCount("data", 10)
	res := client.GetJSON("/api/users?action=csv&search[value]=match&start=5&length=-1").AssertOK()
	if strings.Count(res.Body, "\r\n") != 102 || strings.Contains(res.Body, "other") {
		t.Fatalf("expected header and all 101 matches, got %q", res.Body)
	}
	client.GetJSON("/api/users").AssertJSONCount("data", 100)
	testApp(t, handler, func(c *dt.Config) { c.MaxLength = 0 }).GetJSON("/api/users").AssertJSONCount("data", 102)
}

func TestCollectionLiteralRegexAndNestedRawPaths(t *testing.T) {
	rows := []dt.Row{
		{"name": "Record-1"},
		{"name": "Record-[12]", "posts": []dt.Row{
			{"title": "<b>first</b>", "body": "<p>body</p>"},
			{"title": "<b>second</b>"},
		}},
	}
	client := testApp(t, func(r *web.Request) *web.Response {
		return dt.From(r).Collection(rows).RawColumns("posts", "posts.0.title").ToJSON()
	})
	client.PostJSON("/api/users", dt.Row{"columns": []dt.Row{
		{"data": "name", "search": dt.Search{Regex: true, Value: "Record-[12]"}},
	}}).AssertOK().AssertJSONPath("recordsFiltered", 1).AssertJSONPath("data.0.name", "Record-[12]").
		AssertJSONPath("data.0.posts.0.title", "<b>first</b>").
		AssertJSONPath("data.0.posts.0.body", "&lt;p&gt;body&lt;/p&gt;").
		AssertJSONPath("data.0.posts.1.title", "&lt;b&gt;second&lt;/b&gt;")
	client.GetJSON("/api/users?columns[0][data]=name&columns[0][search][value]=%5B&columns[0][search][regex]=true").
		AssertOK().AssertJSONPath("recordsFiltered", 1)
}

func TestBooleanColumnSearchUsesPHPScalarText(t *testing.T) {
	client := testApp(t, func(r *web.Request) *web.Response {
		return dt.From(r).Collection([]dt.Row{{"flag": false}, {"flag": true}, {"flag": nil}}).AllowRegex("flag").ToJSON()
	})
	for pattern, flag := range map[string]bool{"^$": false, "^1$": true} {
		client.PostJSON("/api/users", dt.Row{"columns": []dt.Row{
			{"data": "flag", "search": dt.Search{Regex: true, Value: pattern}},
		}}).AssertOK().AssertJSONPath("recordsFiltered", 1).AssertJSONPath("data.0.flag", flag)
	}
	client.GetJSON("/api/users?columns[0][data]=flag&search[value]=0").
		AssertOK().AssertJSONPath("recordsFiltered", 1).AssertJSONPath("data.0.flag", false)
}

func TestCollectionRegexApprovalAndLimits(t *testing.T) {
	app := laraveltest.New(t, laravel.Options{Packages: []laravel.Package{dt.New()}})
	search := func(name, term string) dt.InputColumn {
		return dt.InputColumn{Data: name, Search: dt.Search{Value: term, Regex: true}}
	}
	draw := func(rows []dt.Row, columns ...dt.InputColumn) *dt.Table[dt.Row] {
		return dt.For(app.Context(), dt.Input{Columns: columns}).Collection(rows).AllowRegex("name")
	}
	rows := []dt.Row{{"name": "Ada"}, {"name": ""}, {}, {"name": nil}, {"name": dt.Row{}}, {"name": []string{}}}
	for _, insensitive := range []bool{true, false} {
		out, err := draw(rows, search("name", "^Ada$|^$")).CaseInsensitive(insensitive).ToArray()
		if err != nil || out["recordsFiltered"] != 2 {
			t.Fatalf("expected only the two strings, got %v, %v", out, err)
		}
	}
	out, err := draw([]dt.Row{{"other": "Ada"}, {"other": "^Ada$"}}, search("other", "^Ada$")).ToArray()
	if err != nil || out["data"].([]dt.Row)[0]["other"] != "^Ada$" {
		t.Fatalf("unexpected unapproved search: %v, %v", out, err)
	}
	long := strings.Repeat("é", 2048)
	limit := make([]dt.Row, 501)
	for i := range limit {
		limit[i] = dt.Row{"name": long, "color": "Blue"}
	}
	columns := []dt.InputColumn{search("name", strings.Repeat("é", 128)), search("color", "blue")}
	out, err = draw(limit[:500], columns...).AllowRegex("color").ToArray()
	if err != nil || out["recordsFiltered"] != 500 {
		t.Fatalf("expected the exact limits to pass, got %v", err)
	}
	for name, tc := range map[string]*dt.Table[dt.Row]{
		"invalid":         draw(rows, search("name", "[")),
		"empty approval":  draw(rows).AllowRegex(""),
		"pattern bytes":   draw(rows, search("name", strings.Repeat("é", 128)+".")),
		"subject bytes":   draw([]dt.Row{{"name": long + "!"}}, search("name", ".")),
		"shared attempts": draw(limit, columns...).AllowRegex("color"),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := tc.ToArray(); err == nil {
				t.Fatal("expected a bounded regex error")
			}
		})
	}
}
