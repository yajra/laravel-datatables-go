package datatables_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"os"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"
	dt "go.yajrabox.com/datatables"
)

type datedUser struct {
	ID        int        `json:"id"`
	Name      string     `json:"name"`
	Color     *string    `json:"color"`
	CreatedAt *time.Time `json:"created_at"`
}

func (datedUser) TableName() string { return "users" }

// The expected IDs were recorded for both the PHP Eloquent and query
// builders. All draws have the same deterministic order and pane options.
func TestSQLControlParity(t *testing.T) {
	raw, err := os.ReadFile("testdata/sql_filters.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases map[string]struct {
		Params dt.Row
		IDs    []int
	}
	if err = json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	options := []dt.Row{{"label": "Blue", "value": "Blue"}, {"label": "Red", "value": "Red"}}
	for _, source := range []string{"model", "query"} {
		t.Run(source, func(t *testing.T) {
			client, _ := databaseClient(t, func(r *web.Request) *web.Response {
				d := dt.From(r)
				if source == "model" {
					return d.Model(model.Query[datedUser]().WhereLe("id", 6)).SearchPane("color", options).ToJSON()
				}
				return d.Query[datedUser](db.Table("users").WhereLe("id", 6)).SearchPane("color", options).ToJSON()
			})
			ctx := client.Context()
			if _, err := db.Exec(ctx, "alter table users add column created_at timestamp null"); err != nil {
				t.Fatal(err)
			}
			for _, id := range []int{1, 2, 4, 5, 6} {
				if _, err := db.Exec(ctx, "update users set created_at = ? where id = ?", fmt.Sprintf("2025-02-%02d 12:00:00", id), id); err != nil {
					t.Fatal(err)
				}
			}
			for name, tc := range cases {
				t.Run(name, func(t *testing.T) {
					params := dt.Row{"draw": 6, "start": 0, "length": 10, "order": []dt.Order{{Column: 0, Dir: "asc"}},
						"columns": []dt.Row{{"data": "id"}, {"data": "name"}, {"data": "color"}, {"data": "created_at"}}}
					maps.Copy(params, tc.Params)
					res := client.PostJSON("/api/users", params).AssertOK().AssertJSONPath("draw", 6).AssertJSONPath("recordsTotal", 6).
						AssertJSONPath("recordsFiltered", len(tc.IDs)).AssertJSONCount("data", len(tc.IDs)).
						AssertJSONCount("searchPanes.options.color", 2).AssertJSONPath("searchPanes.options.color.0.value", "Blue")
					for i, id := range tc.IDs {
						res.AssertJSONPath(fmt.Sprintf("data.%d.id", i), id)
					}
				})
			}
		})
	}
}

func TestColumnControlFormAndCustomPanes(t *testing.T) {
	var received string
	client, _ := databaseClient(t, func(r *web.Request) *web.Response {
		return dt.From(r).Query[user](db.Table("users").WhereLe("id", 6)).
			SearchPane("group", []string{"B"}).
			FilterPane("group", func(q *db.Query, values []any) *db.Query {
				return q.WhereLike("color", fmt.Sprint(values[0])+"%", false)
			}).
			FilterColumn("name", func(q *db.Query, term string) *db.Query {
				received = term
				return q.WhereLike("name", term, false)
			}).ToJSON()
	})
	params := url.Values{
		"columns[0][data]": {"name"}, "columns[0][columnControl][search][value]": {"A"},
		"columns[0][columnControl][search][logic]": {"starts"}, "searchPanes[group][0]": {"B"},
	}
	client.Post("/api/users?searchPanes[group][0]=R", params).AssertOK().AssertJSONPath("recordsFiltered", 2)
	params.Del("searchPanes[group][0]")
	client.Post("/api/users?searchPanes[group][0]=R", params).AssertOK().AssertJSONPath("recordsFiltered", 1).AssertJSONPath("data.0.id", 5)
	params = url.Values{"columns[0][data]": {"name"}, "columns[0][columnControl][list][0]": {"Ada"}, "columns[0][columnControl][list][1]": {"Adam"}}
	client.Post("/api/users", params).AssertOK().AssertJSONPath("recordsFiltered", 0)
	if received != "Ada, Adam" {
		t.Errorf("expected a comma-separated list, got %q", received)
	}
}

func TestNullsLast(t *testing.T) {
	client, _ := databaseClient(t, func(r *web.Request) *web.Response {
		return dt.From(r).Model(model.Query[user]().WhereLe("id", 6)).OrderByNullsLast().ToJSON()
	})
	for _, dir := range []string{"asc", "desc"} {
		client.GetJSON("/api/users?columns[0][data]=color&order[0][column]=0&order[0][dir]="+dir).AssertOK().AssertJSONPath("data.5.id", 2)
	}
}

func TestColumnControlArrayKeyword(t *testing.T) {
	var term string
	client, _ := databaseClient(t, func(r *web.Request) *web.Response {
		return dt.From(r).Query[user](db.Table("users")).FilterColumn("name", func(q *db.Query, value string) *db.Query {
			term = value
			return q.WhereLike("name", value, false)
		}).ToJSON()
	})
	search := dt.ControlSearch{Logic: "starts", Value: []string{"Ada", "outside"}}
	in := dt.Row{"columns": []dt.Row{{"data": "name", "columnControl": dt.ColumnControl{Search: search}}}}
	client.PostJSON("/api/users", in).AssertOK().AssertJSONPath("recordsFiltered", 1).AssertJSONPath("data.0.id", 7)
	if term != "Ada outside%" {
		t.Fatalf("unexpected ColumnControl term %q", term)
	}
	params := url.Values{
		"columns[0][data]": {"name"}, "columns[0][columnControl][search][logic]": {"starts"},
		"columns[0][columnControl][search][value][0]": {"Ada"}, "columns[0][columnControl][search][value][1]": {"outside"},
	}
	client.Post("/api/users", params).AssertOK().AssertJSONPath("recordsFiltered", 1).AssertJSONPath("data.0.id", 7)
}
