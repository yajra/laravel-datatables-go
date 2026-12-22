package editor_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/mysql"
	"go.laravel.com/db/postgres"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/routing"
	"go.laravel.com/storage"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"
	"go.laravel.com/webtest"
	dt "go.yajrabox.com/datatables"
	"go.yajrabox.com/datatables/editor"
)

type member struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Team       string     `json:"team"`
	Attachment string     `json:"attachment"`
	Tenant     int        `json:"-"`
	DeletedAt  *time.Time `json:"deleted_at"`
}

type row = map[string]any

const endpoint = "/api/members"

func rules(m *member) validation.Rules {
	return validation.For(m,
		rule.Field(&m.Name, rule.Required.Message("Enter a name"), rule.Max(30)),
		rule.Field(&m.Team, rule.Required, rule.Max(30)),
	)
}

func newClient(t *testing.T, configure ...func(*editor.Editor[member])) *laraveltest.Client {
	t.Helper()
	url := os.Getenv("DATATABLES_TEST_DATABASE_URL")
	if url == "" {
		url = "sqlite::memory:"
	}
	edit := editor.Editor[member]{
		Fields: []string{"name", "team", "attachment"}, DeletedAt: "deleted_at",
		Scope:       func(q *model.Builder[member]) *model.Builder[member] { return q.WhereEq("tenant", 1) },
		CreateRules: rules, EditRules: rules,
		Before: func(ctx context.Context, action string, m *member) error {
			if !db.InTransaction(ctx) {
				t.Error("hook outside transaction")
			}
			if action == "create" {
				m.Tenant = 1
			}
			return nil
		},
		UploadRules: map[string][]validation.Rule{"attachment": {rule.Mimes("png", "pdf"), rule.Max(2048)}},
		Actions: map[string]web.Handler{"echo": func(r *web.Request) *web.Response {
			body, err := r.Bind[struct {
				Message string `json:"message"`
			}]()
			if err != nil {
				return web.Fail(err)
			}
			return web.JSON(body)
		}},
	}
	for _, fn := range configure {
		fn(&edit)
	}
	client := laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{dt.New()},
		Drivers:  []db.Driver{sqlite.Driver, postgres.Driver, mysql.Driver},
		Routes: laravel.Routes{API: func(router *routing.Router, _ *config.Config) {
			router.Post("/members", edit.Process)
			router.Post("/nested", func(r *web.Request) *web.Response {
				var result *web.Response
				err := db.Transaction(r, func(ctx context.Context) error {
					if _, err := db.Exec(ctx, "update members set name = ? where id = 1", "Outer transaction"); err != nil {
						return err
					}
					result = edit.Process(r.WithContext(ctx))
					return nil
				})
				if err != nil {
					return web.Fail(err)
				}
				return result
			})
		}},
	}, laraveltest.Env(map[string]string{"DATABASE_URL": url, "DB_MAX_CONNECTIONS": "1", "APP_URL": "http://localhost"}), laraveltest.FakeDisk("public"), laraveltest.FakeDisk("local"))
	ctx := client.Context()
	key := "integer primary key"
	switch db.From(ctx).Dialect() {
	case db.Postgres:
		key = "bigserial primary key"
	case db.MySQL, db.MariaDB:
		key = "bigint primary key auto_increment"
	}
	if _, err := db.Exec(ctx, "create temporary table members (id "+key+", name varchar(100), team varchar(100), attachment varchar(255), tenant integer, deleted_at timestamp null)"); err != nil {
		t.Fatal(err)
	}
	for _, m := range []member{{Name: "Ada", Team: "Red", Tenant: 1}, {Name: "Grace", Team: "Blue", Tenant: 1}, {Name: "Outside", Team: "Red", Tenant: 2}} {
		if err := model.Create(ctx, &m); err != nil {
			t.Fatal(err)
		}
	}
	return client
}

func TestActions(t *testing.T) {
	c := newClient(t)
	c.Post(endpoint, url.Values{"action": {"create"}, "data[0][name]": {"  Alan <A> "}, "data[0][team]": {" Gold "}}).
		AssertOK().AssertExactJSON(row{"action": "create", "data": []row{{"id": 4, "DT_RowId": "4", "team": "Gold", "name": "Alan <A>", "attachment": "", "deleted_at": nil}}})
	c.AssertDatabaseHas("members", db.Values{"id": 4, "name": "Alan <A>", "team": "Gold", "tenant": 1})
	c.PostJSON(endpoint, row{"action": "edit", "data": row{"4": row{"team": "Green"}}}).
		AssertOK().AssertJSONPath("data.0.name", "Alan <A>").AssertJSONPath("data.0.team", "Green")
	c.Post(endpoint, url.Values{"action": {"read"}, "ids[]": {"4", "3"}}).AssertJSONCount("data", 1).AssertJSONPath("data.0.DT_RowId", "4")
	c.PostJSON(endpoint, row{"action": "read", "ids": []int{1, 3, 4}}).AssertOK().AssertJSONCount("data", 2)
	c.PostJSON(endpoint, row{"action": "read", "ids": []int{}}).AssertExactJSON(row{"action": "read", "data": []row{}})
	c.PostJSON(endpoint, row{"action": "remove", "data": row{"4": row{}}}).AssertExactJSON(row{"action": "remove", "data": []row{}})
	c.AssertDatabaseCount("members", 4)
	c.PostJSON(endpoint, row{"action": "read", "ids": []int{4}}).AssertJSONCount("data", 0)
	c.PostJSON(endpoint, row{"action": "restore", "data": row{"4": row{}}}).AssertOK().AssertJSONPath("data.0.id", 4)
	c.Post(endpoint, url.Values{"action": {"remove"}, "data[4][id]": {"4"}}).AssertOK().AssertJSONCount("data", 0)
	c.PostJSON(endpoint, row{"action": "forceDelete", "data": row{"4": row{}}}).AssertExactJSON(row{"action": "forceDelete", "data": []row{}})
	c.AssertDatabaseMissing("members", db.Values{"id": 4})
}

func TestBatchRollback(t *testing.T) {
	c := newClient(t)
	c.PostJSON(endpoint, row{"action": "create", "data": []row{{"name": "New", "team": "Blue"}, {"name": " ", "team": "Red"}}}).
		AssertOK().AssertExactJSON(row{"fieldErrors": []row{{"name": "name", "status": "Enter a name"}}})
	c.AssertDatabaseCount("members", 3)
	c.PostJSON(endpoint, row{"action": "edit", "data": row{"1": row{"name": "Changed"}, "2": row{"team": ""}}}).
		AssertOK().AssertJSONPath("fieldErrors.0.name", "team")
	c.AssertDatabaseHas("members", db.Values{"id": 1, "name": "Ada"})
	c.PostJSON(endpoint, row{"action": "remove", "data": row{"1": row{}, "3": row{}}}).AssertExactJSON(row{"error": "This row is unavailable"})
	c.PostJSON(endpoint, row{"action": "read", "ids": []int{1}}).AssertJSONCount("data", 1)
	c.PostJSON("/api/nested", row{"action": "edit", "data": row{"1": row{"name": "Inner"}, "3": row{"name": "Outer"}}}).
		AssertOK().AssertJSONPath("error", "This row is unavailable")
	c.AssertDatabaseHas("members", db.Values{"id": 1, "name": "Outer transaction"})
	c.AssertDatabaseHas("members", db.Values{"id": 3, "name": "Outside"})
}

func TestHookRollbackAndPlainDelete(t *testing.T) {
	c := newClient(t, func(e *editor.Editor[member]) {
		e.DeletedAt = ""
		e.After = func(ctx context.Context, action string, m *member) error {
			if m.ID == 2 {
				return editor.Field("team", "Locked team")
			}
			return nil
		}
	})
	c.PostJSON(endpoint, row{"action": "remove", "data": row{"1": row{}, "2": row{}}}).AssertJSONPath("fieldErrors.0.status", "Locked team")
	c.AssertDatabaseCount("members", 3)
	c.PostJSON(endpoint, row{"action": "remove", "data": row{"1": row{}}}).AssertJSONCount("data", 0)
	c.AssertDatabaseMissing("members", db.Values{"id": 1})
	c.PostJSON(endpoint, row{"action": "restore", "data": row{"1": row{}}}).AssertJSONPath("error", "This editor does not use soft deletes")
}

func TestRejectsMalformedRows(t *testing.T) {
	c := newClient(t)
	for _, key := range []string{"id", "deleted_at", "tenant", "other"} {
		c.PostJSON(endpoint, row{"action": "edit", "data": row{"1": row{key: "3"}}}).AssertExactJSON(row{"error": "This field cannot be edited"})
	}
	c.Post(endpoint, url.Values{"action": {"remove", "edit"}, "data[1][name]": {"B"}}).AssertJSONPath("error", "Expected one Editor action")
	c.Post(endpoint, url.Values{"action": {"edit"}, "data[1][name]": {"B", "C"}}).AssertJSONPath("error", "Duplicate Editor field")
	c.PostJSON(endpoint, row{"action": "edit", "data": row{"01": row{"name": "B"}}}).AssertJSONPath("error", "Invalid row ID")
	c.PostJSON(endpoint, row{"action": "edit", "data": row{}}).AssertJSONPath("error", "No Editor rows were submitted")
	c.PostBody(endpoint, "application/json", []byte(`{"action":"edit","data":{"1":{"name":"Invalid"}}} {}`)).AssertBadRequest()
	c.PostJSON(endpoint, row{"action": "read", "ids": make([]int, 101)}).AssertJSONPath("error", "Too many Editor rows")
	c.PostJSON(endpoint, row{"action": "read", "ids": []string{strings.Repeat("x", 65536)}}).AssertJSONPath("error", "Editor submission exceeds the body limit or could not be read")
	c.AssertDatabaseHas("members", db.Values{"id": 1, "name": "Ada"})
}

func TestActionAuthorization(t *testing.T) {
	c := newClient(t)
	c.PostJSON(endpoint, row{"action": "echo", "message": "json"}).AssertExactJSON(row{"message": "json"})
	c.Post(endpoint, url.Values{"action": {"echo"}, "message": {"form"}}).AssertExactJSON(row{"message": "form"})
	c.PostJSON(endpoint, row{"action": "unknown"}).AssertJSONPath("error", "Unsupported Editor action")
	locked := newClient(t, func(e *editor.Editor[member]) {
		e.Authorize = func(*web.Request) error { return web.Errorf(403, "Denied") }
	})
	for _, action := range []string{"echo", "create", "upload", "read", "remove"} {
		locked.PostJSON(endpoint, row{"action": action}).AssertForbidden()
	}
}

func TestUploads(t *testing.T) {
	c := newClient(t)
	pdf := webtest.File{Field: "upload", Name: "notes.pdf", Content: []byte("%PDF-1.4\ncontents\n%%EOF")}
	form := url.Values{"action": {"upload"}, "uploadField": {"attachment"}}
	c.Upload(endpoint, url.Values{"action": {"upload"}, "uploadField": {"other"}}, pdf).AssertJSONPath("fieldErrors.0.name", "other")
	c.Upload(endpoint, form, webtest.File{Field: "upload", Name: "wrong.pdf", Content: []byte("invalid")}).AssertJSONPath("fieldErrors.0.name", "attachment")
	oversize := pdf
	oversize.Content = append(oversize.Content, make([]byte, 2<<20)...)
	c.Upload(endpoint, form, oversize).AssertJSONPath("fieldErrors.0.name", "attachment")
	res := c.Upload(endpoint, form, pdf).AssertOK().AssertJSONPath("action", "upload").AssertJSONCount("data", 0)
	var out struct {
		Upload struct{ ID string }
		Files  map[string]map[string]struct {
			URL      string
			Original string `json:"original_name"`
		}
	}
	if err := json.Unmarshal([]byte(res.Body), &out); err != nil {
		t.Fatal(err)
	}
	id := out.Upload.ID
	meta := out.Files["files"][id]
	if !strings.HasPrefix(id, "editor/") || !strings.HasSuffix(id, ".pdf") || !strings.HasSuffix(meta.URL, id) || meta.Original != "notes.pdf" {
		t.Fatal(res.Body)
	}
	c.Disk("public").AssertExists(id).AssertContents(id, string(pdf.Content))
	c.PostJSON(endpoint, row{"action": "edit", "data": row{"1": row{"attachment": id}}}).AssertJSONPath("data.0.attachment", id)
	c.PostJSON(endpoint, row{"action": "edit", "data": row{"1": row{"attachment": nil}}}).AssertJSONPath("data.0.attachment", "")
	c.AssertDatabaseHas("members", db.Values{"id": 1, "attachment": ""})
	private := newClient(t, func(e *editor.Editor[member]) { e.UploadDisk = "local" })
	failed := private.Upload(endpoint, form, pdf).AssertStatus(500)
	if !errors.Is(failed.Cause, errors.ErrUnsupported) {
		t.Fatal(failed.Cause)
	}
	for file, err := range storage.From(private.Context()).Disk("local").Files(private.Context(), "editor") {
		if err != nil {
			t.Fatal(err)
		}
		t.Errorf("unreachable file left behind: %v", file)
	}
}

type score struct {
	ID       int64   `json:"id"`
	Value    float64 `json:"value"`
	Verified bool    `json:"verified"`
	Note     *string `json:"note"`
}

func TestNamedConnectionUsesCallerTransaction(t *testing.T) {
	e := editor.Editor[score]{Fields: []string{"value", "verified", "note"}, Connection: "grading"}
	e.ActionPermissions = map[string]editor.Permission{"create": editor.Ability("create")}
	e.Gates = editor.Policy[score]{"create": func(ctx context.Context, _ *score) error {
		// Only the configured grading connection has this table.
		_, err := db.Table("scores").Count(ctx)
		return err
	}}
	rollback := errors.New("rollback outer transaction")
	client := laraveltest.New(t, laravel.Options{
		Drivers: []db.Driver{sqlite.Driver},
		Configure: func(cfg *config.Config, _ *config.Env) {
			cfg.Database.Connections = map[string]config.Connection{"grading": {URL: "sqlite::memory:", MaxConnections: 1}}
		},
		Routes: laravel.Routes{API: func(router *routing.Router, _ *config.Config) {
			router.Post("/scores", e.Process)
			router.Post("/nested", func(r *web.Request) *web.Response {
				// A second transaction would wait forever for the only connection.
				ctx, cancel := context.WithTimeout(db.Connection(r, "grading"), 2*time.Second)
				defer cancel()
				var result *web.Response
				err := db.Transaction(ctx, func(tx context.Context) error {
					result = e.Process(r.WithContext(tx))
					return rollback
				})
				if !errors.Is(err, rollback) {
					return web.Fail(err)
				}
				return result
			})
		}},
	}, laraveltest.Env(map[string]string{"DATABASE_URL": "sqlite::memory:"}))
	ctx := db.Connection(client.Context(), "grading")
	if _, err := db.Exec(ctx, "create table scores (id integer primary key, value real, verified boolean, note text)"); err != nil {
		t.Fatal(err)
	}
	client.PostJSON("/api/scores", row{"action": "create", "data": []row{{"value": 1.5, "verified": true, "note": "pending"}}}).
		AssertOK().AssertJSONPath("data.0.value", 1.5).AssertJSONPath("data.0.verified", true)
	client.PostJSON("/api/nested", row{"action": "create", "data": []row{{"value": 3.5}}}).
		AssertOK().AssertJSONPath("data.0.value", 3.5)
	client.Post("/api/nested", url.Values{"action": {"edit"}, "data[1][value]": {"2.75"}, "data[1][verified]": {"0"}, "data[1][note]": {""}}).
		AssertOK().AssertJSONPath("data.0.value", 2.75).AssertJSONPath("data.0.verified", false).AssertJSONPath("data.0.note", nil)
	client.PostJSON("/api/scores", row{"action": "read", "ids": []int{1}}).
		AssertOK().AssertJSONPath("data.0.value", 1.5).AssertJSONPath("data.0.note", "pending")
	for _, invalid := range []string{"NaN", "+Inf", "-Inf", "unknown"} {
		client.Post("/api/scores", url.Values{"action": {"edit"}, "data[1][value]": {invalid}}).
			AssertOK().AssertJSONPath("fieldErrors.0.name", "value")
	}
}
