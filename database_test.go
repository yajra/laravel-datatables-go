package datatables_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/routing"
	"go.laravel.com/web"
	dt "go.yajrabox.com/datatables"
)

func databaseClient(t *testing.T, handler web.Handler) (*laraveltest.Client, *[]string) {
	t.Helper()
	url := os.Getenv("DATATABLES_TEST_DATABASE_URL")
	if url == "" {
		url = "sqlite::memory:"
	}
	var queries []string
	client := laraveltest.New(t, laravel.Options{
		Drivers:       []db.Driver{sqlite.Driver, postgres.Driver, mysql.Driver},
		Packages:      []laravel.Package{dt.New()},
		QueryListener: func(_ context.Context, q db.ExecutedQuery) { queries = append(queries, strings.ToLower(q.SQL)) },
		Routes: laravel.Routes{API: func(router *routing.Router, _ *config.Config) {
			router.Post("/users", handler)
			router.Get("/users", handler)
		}},
	}, laraveltest.Env(map[string]string{"DATABASE_URL": url, "DB_MAX_CONNECTIONS": "1", "APP_DEBUG": "false"}))
	ctx := client.Context()
	if _, err := db.Exec(ctx, "create temporary table users (id integer primary key, name varchar(100), color varchar(100))"); err != nil {
		t.Fatal(err)
	}
	for _, u := range baseline(t).Rows {
		if err := db.Table("users").Insert(ctx, db.Values{"id": u.ID, "name": u.Name, "color": u.Color}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Table("users").Insert(ctx, db.Values{"id": 7, "name": "Ada outside the scope", "color": "Blue"}); err != nil {
		t.Fatal(err)
	}
	queries = nil
	return client, &queries
}

func TestSQLParity(t *testing.T) {
	for _, source := range []string{"query", "model"} {
		for name, tc := range baseline(t).Cases {
			t.Run(source+"/"+name, func(t *testing.T) {
				client, queries := databaseClient(t, func(r *web.Request) *web.Response {
					if source == "query" {
						return dt.From(r).Query[user](db.Table("users").WhereLe("id", 6).OrderByDesc("id")).IgnoreMaxLength().AddIndexColumn().ToJSON()
					}
					return dt.From(r).Model(model.Query[user]().WhereLe("id", 6).OrderByDesc("id")).IgnoreMaxLength().AddIndexColumn().ToJSON()
				})
				if tc.SQL != nil {
					tc.Want = tc.SQL
				}
				tc.Want["disableOrdering"] = false
				client.PostJSON("/api/users", tc.Input).AssertOK().AssertExactJSON(tc.Want)
				if name == "global" {
					if len(*queries) != 3 {
						t.Fatalf("expected two counts and one page: %v", *queries)
					}
					sql := *queries
					if !strings.Contains(sql[0], "count(") || strings.Contains(sql[0], "like") || !strings.Contains(sql[1], "count(") || !strings.Contains(sql[1], "like") {
						t.Fatalf("counts not scoped correctly: %v", sql)
					}
					for _, part := range []string{"where", "like", "order by", "desc", "limit", "offset"} {
						if !strings.Contains(sql[2], part) {
							t.Errorf("missing %q in %s", part, sql[2])
						}
					}
				}
				if name == "second" && len(*queries) != 2 {
					t.Fatalf("extra unfiltered count: %v", *queries)
				}
			})
		}
	}
}

func TestSQLHooksAndCounts(t *testing.T) {
	client, sql := databaseClient(t, func(r *web.Request) *web.Response {
		table := dt.From(r).Model(model.Query[user]().WhereLe("id", 6)).
			Columns(dt.Col("label"), dt.Col("color")).
			FilterColumn("label", func(q *model.Builder[user], term string) *model.Builder[user] {
				return q.WhereLike("name", term+"%", false)
			}).
			OrderColumn("label", func(q *model.Builder[user], dir db.Direction) *model.Builder[user] {
				return q.OrderByDirection("id", dir)
			}).
			AddColumn("label", func(u user) any { return u.Name + "!" }).Only("label")
		switch r.URL.Query().Get("mode") {
		case "known":
			table.SetTotalRecords(0).SetFilteredRecords(0)
		case "skip":
			table.SkipTotalRecords()
		}
		return table.ToJSON()
	})
	in := dt.Row{"columns": []dt.Row{{"data": "password", "search": dt.Row{"value": "Ad", "regex": true}}}, "order": []dt.Order{{Column: 0, Dir: "desc"}}}
	client.PostJSON("/api/users?mode=known", in).AssertOK().AssertExactJSON(dt.Row{
		"draw": 0, "disableOrdering": false, "recordsTotal": 0, "recordsFiltered": 0, "data": []dt.Row{{"label": "Adam!"}, {"label": "Ada!"}},
	})
	if len(*sql) != 1 {
		t.Fatalf("unexpected counts: %v", *sql)
	}
	*sql = nil
	client.PostJSON("/api/users?mode=skip", in).AssertOK().AssertJSONPath("recordsTotal", 2).AssertJSONPath("recordsFiltered", 2)
	if len(*sql) != 2 {
		t.Fatalf("expected just a filtered count: %v", *sql)
	}
	client.PostJSON("/api/users", dt.Row{"search": dt.Search{Value: "Ad Blue"}}).AssertJSONCount("data", 1).AssertJSONPath("data.0.label", "Ada!")
}

func TestSQLConstraintsAndInput(t *testing.T) {
	client, _ := databaseClient(t, func(r *web.Request) *web.Response {
		return dt.From(r).Model(model.Query[user]().WhereEq("id", 2).OrWhereEq("id", 5)).ToJSON()
	})
	client.GetJSON("/api/users?columns[0][data]=users.name&search[value]=ad").AssertOK().AssertJSONPath("recordsFiltered", 1).AssertJSONPath("data.0.id", 5)
	client.GetJSON("/api/users?columns[0][data]=unknown&order[0][column]=0").AssertOK().AssertJSONCount("data", 2)
	client.GetJSON("/api/users?columns[0][data]=name%28%29").AssertBadRequest()
	client.GetJSON("/api/users?columns[0][data]=name&columns[0][search][regex]=true&columns[0][search][value]=A").AssertBadRequest()
}

func TestSQLTransactionAndAggregation(t *testing.T) {
	client, _ := databaseClient(t, func(r *web.Request) *web.Response {
		type group struct {
			Color *string `json:"color"`
			Total int     `json:"total"`
		}
		q := db.Table("users").Select("color").SelectRaw("count(*) as total").GroupBy("color")
		return dt.From(r).Query[group](q).
			Filter(func(q *db.Query) *db.Query { return q.WhereNotNull("color") }, false).
			Order(func(q *db.Query) *db.Query { return q.OrderByDesc("total") }).
			WithQuery("groups", func(ctx context.Context, q *db.Query) (any, error) { return q.Count(ctx) }).
			ToJSON()
	})
	client.GetJSON("/api/users").AssertOK().AssertJSONPath("recordsTotal", 3).AssertJSONPath("recordsFiltered", 2).AssertJSONPath("groups", 2).AssertJSONPath("data.0.total", 4)
	ctx := client.Context()
	rollback := errors.New("rollback test")
	err := db.Transaction(ctx, func(tx context.Context) error {
		if err := db.Table("users").Insert(tx, db.Values{"id": 8, "name": "In progress"}); err != nil {
			return err
		}
		out, err := dt.For(tx, dt.Input{}).Model(model.Query[user]().WhereEq("id", 8)).ToArray()
		if err != nil {
			return err
		}
		if out["recordsTotal"] != 1 {
			t.Error("transaction not visible")
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	client.AssertDatabaseCount("users", 7)
}

type author struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Posts []post `json:"posts" model:"has_many,foreign_key=user_id"`
}

func (author) TableName() string { return "users" }

type post struct {
	ID     int     `json:"id"`
	UserID int     `json:"user_id"`
	Title  *string `json:"title"`
}

func TestEagerLoadedRelation(t *testing.T) {
	client, queries := databaseClient(t, func(r *web.Request) *web.Response {
		query := model.Query[author]().WhereLe("id", 6).With("posts")
		return dt.From(r).Model(query).
			FilterColumn("posts.title", func(q *model.Builder[author], term string) *model.Builder[author] {
				return q.WhereRelation("posts", "title", "like", "%"+term+"%")
			}).ToJSON()
	})
	ctx := client.Context()
	if _, err := db.Exec(ctx, "create temporary table posts (id integer primary key, user_id integer, title varchar(100))"); err != nil {
		t.Fatal(err)
	}
	if err := db.Table("posts").Insert(ctx, db.Values{"id": 10, "user_id": 2, "title": "Go & PHP"}, db.Values{"id": 11, "user_id": 7, "title": "Go elsewhere"}); err != nil {
		t.Fatal(err)
	}
	*queries = nil
	client.GetJSON("/api/users?columns[0][data]=posts.title&search[value]=Go&start=0&length=1").AssertOK().AssertJSONPath("recordsFiltered", 1).AssertJSONPath("data.0.id", 2).AssertJSONPath("data.0.posts.0.title", "Go &amp; PHP")
	if len(*queries) != 4 {
		t.Fatalf("expected two counts, one select, one eager load: %v", *queries)
	}
}

func TestQualifiedColumnPermissions(t *testing.T) {
	client, _ := databaseClient(t, func(r *web.Request) *web.Response {
		table := dt.From(r).Model(model.Query[user]().WhereLe("id", 6))
		mode := r.URL.Query().Get("mode")
		if mode == "browser" {
			return table.Whitelist("name").ToJSON()
		}
		table.Columns(dt.Col("name").Name("users.name"))
		if mode == "denied" {
			return table.Whitelist("users.name").Blacklist("name").ToJSON()
		}
		return table.Whitelist(mode).ToJSON()
	})
	for _, name := range []string{"name", "users.name"} {
		client.GetJSON("/api/users?mode="+name+"&columns[0][data]=color&search[value]=Grace").
			AssertOK().AssertJSONPath("recordsFiltered", 1).AssertJSONPath("data.0.id", 2)
	}
	// Browser aliases must never grant access to an unlisted SQL name.
	client.GetJSON("/api/users?mode=browser&columns[0][data]=name&columns[0][name]=color&search[value]=Red").
		AssertOK().AssertJSONPath("recordsFiltered", 6)
	client.GetJSON("/api/users?mode=denied&search[value]=Grace").AssertOK().AssertJSONPath("recordsFiltered", 6)
}

func TestSQLDefaultPageLimit(t *testing.T) {
	client, _ := databaseClient(t, func(r *web.Request) *web.Response {
		return dt.From(r).Model(model.Query[user]().OrderBy("id")).ToJSON()
	})
	for id := 8; id <= 101; id++ {
		if err := db.Table("users").Insert(client.Context(), db.Values{"id": id, "name": "extra"}); err != nil {
			t.Fatal(err)
		}
	}
	client.GetJSON("/api/users?start=1&length=-1").AssertOK().AssertJSONCount("data", 100).
		AssertJSONPath("data.0.id", 2).AssertJSONPath("recordsTotal", 101).AssertJSONPath("recordsFiltered", 101)
}

func TestSQLiteModelQualifier(t *testing.T) {
	client, _ := databaseClient(t, func(r *web.Request) *web.Response {
		table := dt.From(r).Model(model.Query[user]().WhereLe("id", 6))
		if r.URL.Query().Has("restricted") {
			table.Blacklist("users.name")
		}
		return table.ToJSON()
	})
	if db.From(client.Context()).Dialect() != db.SQLite {
		t.Skip("SQLite table qualifiers")
	}
	const path = "/api/users?columns[0][data]=name&columns[0][name]=UsErS.name&search[value]=Grace"
	client.GetJSON(path).AssertOK().AssertJSONPath("recordsFiltered", 1)
	client.GetJSON(path+"&restricted=1").AssertOK().AssertJSONPath("recordsFiltered", 6)
}

func TestSQLiteModelQualifierCallbacks(t *testing.T) {
	const name = "UsErS.name"
	client, _ := databaseClient(t, func(r *web.Request) *web.Response {
		table := dt.From(r).Model(model.Query[user]().WhereLe("id", 6))
		if r.URL.Query().Has("configured") {
			table.Columns(dt.Col("name").Name(name))
		}
		return table.FilterColumn(name, func(q *model.Builder[user], term string) *model.Builder[user] {
			return q.WhereEq("color", term)
		}).OrderColumn(name, func(q *model.Builder[user], dir db.Direction) *model.Builder[user] {
			return q.OrderByDirection("id", dir)
		}).ToJSON()
	})
	if db.From(client.Context()).Dialect() != db.SQLite {
		t.Skip("SQLite table qualifiers")
	}
	for _, url := range []string{"/api/users?configured=1", "/api/users"} {
		input := dt.Row{"columns": []dt.Row{{"data": "name", "name": name, "search": dt.Row{"value": "Blue", "regex": true}}}, "order": []dt.Order{{Column: 0, Dir: "desc"}}}
		client.PostJSON(url, input).AssertOK().AssertJSONPath("recordsFiltered", 3).AssertJSONPath("data.0.id", 4)
	}
}

func TestQualifiedBlacklistAppliesToSearchControlsAndOrder(t *testing.T) {
	client, queries := databaseClient(t, func(r *web.Request) *web.Response {
		return dt.From(r).Query[user](db.Table("users").OrderBy("id")).Blacklist("UsErS.NaMe").ToJSON()
	})
	input := dt.Row{
		"search": dt.Search{Value: "Ada"},
		"columns": []dt.Row{{"data": "name", "search": dt.Search{Value: "Ada"},
			"columnControl": dt.ColumnControl{Search: dt.ControlSearch{Value: "Ada"}}}},
		"order": []dt.Order{{Column: 0, Dir: "desc"}},
	}
	client.PostJSON("/api/users", input).AssertOK().AssertJSONPath("recordsFiltered", 7).AssertJSONPath("data.0.id", 1)
	if len(*queries) != 2 {
		t.Fatalf("unexpected filtered count: %v", *queries)
	}
}

func TestSelectedAliasFollowsItsSource(t *testing.T) {
	type result struct {
		ID    int    `json:"id"`
		Label string `json:"label"`
	}
	client, _ := databaseClient(t, func(r *web.Request) *web.Response {
		q := db.Table("users").Select("users.id", "users.name as label").OrderBy("users.id")
		return dt.From(r).Query[result](q).Blacklist(r.URL.Query().Get("deny")).ToJSON()
	})
	input := dt.Row{
		"columns": []dt.Row{{"data": "label", "search": dt.Search{Value: "Grace"},
			"columnControl": dt.ColumnControl{Search: dt.ControlSearch{Value: "Grace"}}}},
		"search": dt.Search{Value: "Grace"},
		"order":  []dt.Order{{Column: 0, Dir: "desc"}},
	}
	for _, deny := range []string{"users.name", "Name", "LABEL"} {
		client.PostJSON("/api/users?deny="+deny, input).AssertOK().AssertJSONPath("recordsFiltered", 7).AssertJSONPath("data.0.id", 1)
	}
	client.PostJSON("/api/users?deny=posts.name", input).AssertOK().AssertJSONPath("recordsFiltered", 1).AssertJSONPath("data.0.id", 2)
}

func TestLiteralSelectedAliasPrecedesArrayNotation(t *testing.T) {
	client, _ := databaseClient(t, func(r *web.Request) *web.Response {
		q := db.Table("users").Select("id", "name", "color as label", "users.name as label[0]")
		return dt.From(r).Query[user](q).PushToBlacklist("color").ToJSON()
	})
	client.PostJSON("/api/users", dt.Row{
		"columns": []dt.Row{{"data": "label[0]", "search": dt.Search{Value: "Grace"}}},
		"order":   []dt.Order{{Column: 0, Dir: "desc"}},
	}).AssertOK().AssertJSONPath("recordsFiltered", 1).AssertJSONPath("data.0.id", 2)
}

func TestBlockedAliasAllowsOnlyExplicitOrdering(t *testing.T) {
	type result struct {
		ID    int    `json:"id"`
		Label string `json:"label"`
	}
	client, _ := databaseClient(t, func(r *web.Request) *web.Response {
		q := db.Table("users").Select("users.id", "users.name as label")
		return dt.From(r).Query[result](q).
			OrderColumn("label", func(q *db.Query, direction db.Direction) *db.Query {
				return q.OrderByDirection("users.id", direction)
			}).PushToBlacklist("name").PushToBlacklist("label").ToJSON()
	})
	in := dt.Row{
		"columns": []dt.Row{{"data": "label", "name": "users.name AS label", "search": dt.Search{Value: "Ada"}}, {"data": "password"}, {"data": "users.remember_token"}},
		"order":   []dt.Order{{Column: 0, Dir: "desc"}},
		"search":  dt.Search{Value: "Ada"},
	}
	client.PostJSON("/api/users", in).AssertOK().AssertJSONPath("recordsFiltered", 7).AssertJSONPath("data.0.id", 7)
}

func TestJoinedWildcardUsesRootForSharedColumns(t *testing.T) {
	client, queries := databaseClient(t, func(r *web.Request) *web.Response {
		q := db.Table("users as u").Join("posts", "u.id", "=", "posts.user_id")
		if r.URL.Query().Has("both") {
			q = q.Select("u.*", "posts.*")
		}
		return dt.From(r).Query[user](q).ToJSON()
	})
	ctx := client.Context()
	if _, err := db.Exec(ctx, "create temporary table posts (id integer, user_id integer, title varchar(100))"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "insert into posts values (9,2,'title'), (8,1,'other')"); err != nil {
		t.Fatal(err)
	}
	for _, url := range []string{"/api/users", "/api/users?both=1"} {
		client.PostJSON(url, dt.Row{
			"columns": []dt.Row{{"data": "id", "search": dt.Search{Value: "2"}}, {"data": "title", "search": dt.Search{Value: "title"}}},
			"order":   []dt.Order{{Column: 0, Dir: "asc"}},
		}).AssertOK().AssertJSONPath("recordsFiltered", 1).AssertJSONPath("data.0.name", "Grace")
	}
	*queries = nil
	client.PostJSON("/api/users", dt.Row{
		"columns": []dt.Row{{"data": "u.id", "search": dt.Search{Value: "2"}}},
	}).AssertOK().AssertJSONPath("recordsFiltered", 1)
	if len(*queries) != 3 {
		t.Fatalf("qualified names should need only two counts and a page: %v", *queries)
	}
}
