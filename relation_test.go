package datatables_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/web"
	dt "go.yajrabox.com/datatables"
)

func relationClient(t *testing.T, source string, distinct bool) *laraveltest.Client {
	t.Helper()
	tableName := "posts"
	client, _ := databaseClient(t, func(r *web.Request) *web.Response {
		rows := db.Table(tableName+" as p").Select("p.id").WhereEq("p.kind", "public").OrWhereEq("p.kind", "editor")
		columns := map[string]string{"title": "p.title", "priority": "p.priority", "hidden": "p.password"}
		if source == "query" {
			q := db.Table("users as u").Select("u.*").WhereLe("u.id", 5)
			if distinct {
				q = q.Distinct()
			}
			return dt.From(r).Query[user](q).Relation("posts", rows, "p.user_id", "u.id", columns).ToJSON()
		}
		q := model.Query[author]().WhereLe("id", 5).With("posts")
		if distinct {
			q = q.Distinct()
		}
		table := dt.From(r).Model(q).Relation("posts", rows, "p.user_id", "users.id", columns)
		if r.URL.Query().Has("last") {
			table.OrderByNullsLast()
		}
		return table.ToJSON()
	})
	for _, statement := range []string{
		"create temporary table posts (id integer primary key, user_id integer, title varchar(100), priority integer, kind varchar(10))",
		"insert into posts values (10,1,'Apple',9,'public'),(11,1,'Match Z',1,'editor'),(12,2,'Match B',3,'public'),(13,2,'Zulu',0,'editor'),(14,3,'Match B',2,'public'),(15,3,'Archived',1,'private'),(16,4,null,5,'public'),(17,6,'Match A',0,'public')",
	} {
		if _, err := db.Exec(client.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	// MySQL cannot open a temporary table twice in a single statement.
	ctx := client.Context()
	if db.From(ctx).Dialect() == db.MySQL {
		tableName = fmt.Sprintf("dt_posts_%d", time.Now().UnixNano())
		if _, err := db.Exec(ctx, "create table "+tableName+" as select * from posts"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if _, err := db.Exec(context.WithoutCancel(ctx), "drop table "+tableName); err != nil {
				t.Error(err)
			}
		})
	}
	return client
}

func TestRelationSearchAndOrder(t *testing.T) {
	for _, source := range []string{"model", "query"} {
		t.Run(source, func(t *testing.T) {
			c := relationClient(t, source, false)
			for _, test := range []struct {
				name   string
				column dt.Row
				order  []dt.Order
				ids    []int
			}{
				{"keyword", dt.Row{"search": dt.Search{Value: "Match"}}, []dt.Order{{Column: 0, Dir: "asc"}}, []int{2, 3, 1}},
				{"control", dt.Row{"columnControl": dt.Row{"search": dt.Row{"logic": "contains", "value": "Match"}}}, []dt.Order{{Column: 0, Dir: "desc"}}, []int{1, 2, 3}},
				{"list", dt.Row{"columnControl": dt.Row{"list": []string{"Apple", "Match B", "Match Z"}}}, []dt.Order{{Column: 0, Dir: "asc"}}, []int{1, 2, 3}},
				{"empty", dt.Row{"columnControl": dt.Row{"search": dt.Row{"logic": "empty"}}}, []dt.Order{{Column: 2, Dir: "asc"}}, []int{4, 5}},
				{"descending", dt.Row{"columnControl": dt.Row{"search": dt.Row{"logic": "notEmpty"}}}, []dt.Order{{Column: 0, Dir: "desc"}}, []int{2, 1, 3}},
				{"sibling filter", dt.Row{"search": dt.Search{Value: "Match"}}, []dt.Order{{Column: 1, Dir: "asc"}}, []int{1, 3, 2}},
				{"tie after requested keys", dt.Row{"search": dt.Search{Value: "Match"}}, []dt.Order{{Column: 0, Dir: "asc"}, {Column: 2, Dir: "desc"}}, []int{3, 2, 1}},
			} {
				t.Run(test.name, func(t *testing.T) {
					test.column["data"] = "posts.title"
					input := dt.Row{"columns": []dt.Row{test.column, {"data": "posts.priority"}, {"data": "id"}}, "order": test.order}
					result := c.PostJSON("/api/users", input).AssertOK().AssertJSONPath("recordsTotal", 5).AssertJSONPath("recordsFiltered", len(test.ids)).AssertJSONCount("data", len(test.ids))
					for i, id := range test.ids {
						result.AssertJSONPath(fmt.Sprintf("data.%d.id", i), id)
					}
				})
			}
			for _, name := range []string{"posts.hidden", "posts.not_exposed"} {
				c.GetJSON("/api/users?columns[0][data]="+name+"&search[value]=Missing&order[0][column]=0").AssertOK().AssertJSONPath("recordsFiltered", 5)
			}
			c.GetJSON("/api/users?columns[0][data]=posts.title&search[value]=Archived").AssertOK().AssertJSONPath("recordsFiltered", 0)
			c.GetJSON("/api/users?columns[0][data]=posts.title&columns[1][data]=name&search[value]=Grace").AssertOK().AssertJSONPath("recordsFiltered", 1)
			c.GetJSON("/api/users?columns[0][data]=posts.title&search[value]=Match").AssertOK().AssertJSONPath("recordsFiltered", 3)
			if source == "model" {
				c.GetJSON("/api/users?last&columns[0][data]=posts.title&order[0][column]=0&order[0][dir]=asc").AssertOK().
					AssertJSONPath("data.0.name", "Ada").AssertJSONCount("data.0.posts", 2).AssertJSONPath("data.3.id", 4).AssertJSONPath("data.4.id", 5)
			}
		})
	}
}

func TestComputedRelationColumnsRequireExplicitSQLCallbacks(t *testing.T) {
	client, _ := databaseClient(t, func(r *web.Request) *web.Response {
		q := db.Table("users").WhereLe("id", 5).OrderBy("id")
		table := dt.From(r).Query[user](q).
			Relation("posts", db.Table("posts"), "posts.user_id", "users.id", map[string]string{"title": "posts.title"})
		if r.URL.Query().Has("custom") {
			table.FilterColumn("posts.title", func(q *db.Query, term string) *db.Query {
				return q.WhereLike("name", term+"%", false)
			}).OrderColumn("posts.title", func(q *db.Query, dir db.Direction) *db.Query {
				return q.OrderByDirection("id", dir)
			})
		}
		return table.AddColumn("posts.title", func(u user) any { return u.Name }).ToJSON()
	})
	input := dt.Row{
		"columns": []dt.Row{{"data": "posts.title", "search": dt.Search{Value: "Ad"}}},
		"order":   []dt.Order{{Column: 0, Dir: "desc"}},
	}
	client.PostJSON("/api/users", input).AssertOK().AssertJSONPath("recordsFiltered", 5).AssertJSONPath("data.0.id", 1)
	client.PostJSON("/api/users?custom", input).AssertOK().AssertJSONPath("recordsFiltered", 2).
		AssertJSONPath("data.0.id", 5).AssertJSONPath("data.1.id", 1)
}

func TestDistinctJoinedWildcardKeepsParentColumnsWhenOrderingRelations(t *testing.T) {
	// The request database has no users table. Both the metadata lookup and
	// the draw must use the connection selected on the query.
	requestDB, err := db.Open(db.Config{URL: "sqlite::memory:"}, sqlite.Driver)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { requestDB.Close() })
	client, _ := databaseClient(t, func(r *web.Request) *web.Response {
		q := db.Table("users as u").On(db.From(r)).Join("memberships", "u.id", "=", "memberships.user_id").Distinct()
		d := dt.From(r.WithContext(requestDB.Context(r)))
		return d.Query[user](q).
			Relation("posts", db.Table("posts"), "posts.user_id", "u.id", map[string]string{"title": "posts.title"}).ToJSON()
	})
	for _, statement := range []string{
		"create temporary table memberships (user_id integer)",
		"insert into memberships values (1),(2),(2)",
		"create temporary table posts (user_id integer, title varchar(100))",
		"insert into posts values (1,'Zulu'),(2,'Apple')",
	} {
		if _, err := db.Exec(client.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	client.PostJSON("/api/users", dt.Row{
		"columns": []dt.Row{{"data": "id"}, {"data": "posts.title"}},
		"order":   []dt.Order{{Column: 1, Dir: "asc"}},
	}).AssertOK().AssertJSONCount("data", 2).AssertJSONPath("data.0.id", 2).
		AssertJSONPath("data.0.name", "Grace").AssertJSONPath("data.1.id", 1)
}

func TestDistinctRelationPages(t *testing.T) {
	for _, source := range []string{"query", "model"} {
		t.Run(source, func(t *testing.T) {
			c := relationClient(t, source, true)
			for start, id := range []int{2, 3, 1} {
				c.PostJSON("/api/users", dt.Row{
					"columns": []dt.Row{{"data": "posts.title", "search": dt.Search{Value: "Match"}}},
					"order":   []dt.Order{{Column: 0, Dir: "asc"}}, "start": start, "length": 1,
				}).AssertOK().AssertJSONPath("recordsFiltered", 3).AssertJSONCount("data", 1).AssertJSONPath("data.0.id", id)
			}
		})
	}
}

func TestScopedPivotAndNestedRelationOrdering(t *testing.T) {
	client, _ := databaseClient(t, func(r *web.Request) *web.Response {
		roles := db.Table("assignments as a").Join("roles as r", "r.id", "=", "a.role_id").
			WhereEq("a.kind", "user").WhereNull("a.deleted_at")
		return dt.From(r).Model(model.Query[user]().WhereLe("id", 3)).
			Relation("teams.roles", roles, "a.user_id", "users.id", map[string]string{"name": "r.label"}).
			Relation("notes", db.Table("notes"), "notes.user_id", "users.id", map[string]string{"body": "notes.body"}).
			ToJSON()
	})
	for _, sql := range []string{
		"create temporary table assignments (user_id integer, role_id integer, kind varchar(20), deleted_at timestamp null)",
		"create temporary table roles (id integer, label varchar(100))",
		"create temporary table notes (user_id integer, body varchar(100))",
		"insert into roles values (1,'Admin'),(2,'Member'),(3,'Archived')",
		"insert into assignments values (1,1,'team',null),(1,3,'user',CURRENT_TIMESTAMP),(1,2,'user',null),(2,1,'user',null),(2,2,'user',null),(3,1,'user',null)",
		"insert into notes values (1,'A'),(2,'Z'),(3,'B')",
	} {
		if _, err := db.Exec(client.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	client.PostJSON("/api/users", dt.Row{
		"columns": []dt.Row{{"data": "teams.roles.name"}, {"data": "notes.body"}},
		"order":   []dt.Order{{Column: 0, Dir: "asc"}, {Column: 1, Dir: "asc"}},
	}).AssertOK().AssertJSONCount("data", 3).AssertJSONPath("data.0.id", 3).AssertJSONPath("data.1.id", 2).AssertJSONPath("data.2.id", 1)
	for term, count := range map[string]int{"Admin": 2, "Archived": 0} {
		client.GetJSON("/api/users?columns[0][data]=teams.roles.name&search[value]="+term).AssertOK().AssertJSONPath("recordsFiltered", count)
	}
}
