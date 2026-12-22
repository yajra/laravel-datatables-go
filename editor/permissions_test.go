package editor_test

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"testing"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/storage"
	"go.laravel.com/webtest"
	"go.yajrabox.com/datatables/editor"
)

type actor struct{ ID int64 }

func (a actor) AuthIdentifier() string  { return fmt.Sprint(a.ID) }
func (actor) AuthPassword() string      { return "" }
func (actor) AuthRememberToken() string { return "" }

func TestEditorPolicyUsesTheRequestActorInsideTransaction(t *testing.T) {
	c := newClient(t, func(e *editor.Editor[member]) {
		e.Policy = editor.Policy[member]{
			"update": func(ctx context.Context, m *member) error {
				return auth.Authorize(ctx, func(_ context.Context, user *actor) error {
					return auth.Allow(user.ID == m.ID)
				})
			},
		}
	})
	edit := row{"action": "edit", "data": row{"1": row{"team": "New"}}}
	c.ActingAs(&actor{2}).PostJSON(endpoint, edit).AssertForbidden()
	c.ActingAs(&actor{1}).PostJSON(endpoint, edit).AssertOK().AssertJSONPath("data.0.team", "New")
}

func TestPolicyChecksEachScopedRowBeforeChanges(t *testing.T) {
	for action, ability := range map[string]string{
		"read": "view", "edit": "update", "remove": "delete",
		"restore": "restore", "forceDelete": "forceDelete",
	} {
		t.Run(action, func(t *testing.T) {
			c := newClient(t, func(e *editor.Editor[member]) {
				e.Policy = editor.Policy[member]{
					ability: func(ctx context.Context, m *member) error {
						if m.Tenant != 1 || m.Name == "Changed" || db.InTransaction(ctx) != (action != "read") {
							t.Errorf("unexpected policy context for %+v", m)
						}
						if m.ID == 2 {
							return &auth.Denial{Status: 404, Message: "Hidden <row> & team"}
						}
						return nil
					},
				}
			})
			trashed := action == "restore" || action == "forceDelete"
			if trashed {
				if _, err := db.Exec(c.Context(), "update members set deleted_at = CURRENT_TIMESTAMP"); err != nil {
					t.Fatal(err)
				}
			}
			input := row{"action": action, "data": row{"1": row{"name": "Changed"}, "2": row{"name": "Changed"}}}
			if action == "read" {
				input = row{"action": action, "ids": []int{1, 2, 3}}
			} else if action != "edit" {
				input["data"] = row{"1": []any{}, "2": []any{}}
			}
			c.PostJSON(endpoint, input).AssertStatus(404).AssertExactJSON(row{
				"action": action, "data": []row{}, "error": `<div class="DTE_Form_Error_Item">Hidden &lt;row&gt; &amp; team</div>`,
			})
			c.AssertDatabaseCount("members", 3)
			c.AssertDatabaseHas("members", db.Values{"id": 1, "name": "Ada"})
			c.AssertDatabaseHas("members", db.Values{"id": 2, "name": "Grace"})
			count, err := db.Table("members").WhereNotNull("deleted_at").Count(c.Context())
			if err != nil || (trashed && count != 3) || (!trashed && count != 0) {
				t.Fatalf("deleted rows after denial: %d, %v", count, err)
			}
			if action == "read" {
				c.PostJSON(endpoint, row{"action": action, "ids": []int{1, 3}}).AssertOK().AssertJSONCount("data", 1)
			} else {
				c.PostJSON(endpoint, row{"action": action, "data": row{"1": row{"name": "Changed"}}}).AssertOK().AssertJSONPath("action", action)
			}
		})
	}
}

func TestPolicyChecksBeforeValidationUploadAndDispatch(t *testing.T) {
	calls := 0
	c := newClient(t, func(e *editor.Editor[member]) {
		e.Policy = editor.Policy[member]{
			"create": func(ctx context.Context, m *member) error {
				calls++
				if m != nil || db.InTransaction(ctx) {
					t.Error("create should be checked once before the transaction")
				}
				return auth.Deny("")
			},
			"echo": func(context.Context, *member) error { return auth.Deny("No echo") },
		}
		e.Gates = editor.Policy[member]{"upload": func(context.Context, *member) error { return nil }}
	})
	c.PostJSON(endpoint, row{"action": "create", "data": []row{{"name": ""}, {"name": ""}}}).
		AssertForbidden().AssertExactJSON(row{"action": "create", "data": []row{}, "error": `<div class="DTE_Form_Error_Item">This action is unauthorized.</div>`})
	if calls != 1 {
		t.Fatalf("create checks: %d", calls)
	}
	c.PostJSON(endpoint, row{"action": "echo"}).AssertForbidden().AssertJSONPath("action", "echo").AssertJSONPath("error", `<div class="DTE_Form_Error_Item">No echo</div>`)
	c.PostJSON(endpoint, row{"action": "missing"}).AssertOK().AssertJSONPath("error", "Unsupported Editor action")
	pdf := webtest.File{Field: "upload", Name: "notes.pdf", Content: []byte("%PDF-1.4\ncontents\n%%EOF")}
	c.Upload(endpoint, url.Values{"action": {"upload"}, "uploadField": {"attachment"}}, pdf).AssertForbidden()
	for file, err := range storage.From(c.Context()).Disk("public").Files(c.Context(), "editor") {
		t.Fatalf("denied upload: %v, %v", file, err)
	}
}

func TestActionOverridesAndNamedGates(t *testing.T) {
	c := newClient(t, func(e *editor.Editor[member]) {
		e.Policy = editor.Policy[member]{"change": func(context.Context, *member) error { return auth.Deny("Blocked") }}
		e.Gates = editor.Policy[member]{
			"change":  func(context.Context, *member) error { return nil },
			"preview": func(_ context.Context, m *member) error { return auth.Allow(m == nil) },
		}
		e.ActionPermissions = map[string]editor.Permission{
			"read": editor.Allow(), "remove": editor.Deny(),
			"edit": editor.Ability("change"), "echo": editor.Ability("preview"),
			"create": editor.Ability("missing"),
		}
	})
	c.PostJSON(endpoint, row{"action": "read", "ids": []int{1}}).AssertOK().AssertJSONCount("data", 1)
	c.PostJSON(endpoint, row{"action": "edit", "data": row{"1": []any{}}}).AssertOK().AssertJSONPath("error", "Invalid Editor rows")
	c.PostJSON(endpoint, row{"action": "remove", "data": row{"1": []any{"invalid"}}}).AssertOK().AssertJSONPath("error", "Invalid Editor rows")
	for _, data := range []row{{}, {"999": row{}}, {"1": []any{}}} {
		c.PostJSON(endpoint, row{"action": "remove", "data": data}).AssertForbidden().AssertJSONCount("data", 0)
	}
	c.PostJSON(endpoint, row{"action": "edit", "data": row{"1": row{"team": "Gold"}}}).AssertForbidden().AssertJSONPath("error", `<div class="DTE_Form_Error_Item">Blocked</div>`)
	c.PostJSON(endpoint, row{"action": "create", "data": []row{{"name": "A"}}}).AssertForbidden()
	c.PostJSON(endpoint, row{"action": "echo", "message": "kept"}).AssertOK().AssertJSONPath("message", "kept")
}

func TestGatesAreOptInAndDoNotExposeOtherErrors(t *testing.T) {
	failed := errors.New("internal policy failure")
	c := newClient(t, func(e *editor.Editor[member]) {
		e.Gates = editor.Policy[member]{
			"view":   func(context.Context, *member) error { return auth.Deny("Not selected") },
			"change": func(_ context.Context, m *member) error { return auth.Allow(m.ID == 1) },
			"new":    func(context.Context, *member) error { return failed },
		}
		e.ActionPermissions = map[string]editor.Permission{"edit": editor.Ability("change"), "create": editor.Ability("new")}
	})
	c.PostJSON(endpoint, row{"action": "read", "ids": []int{2}}).AssertOK().AssertJSONCount("data", 1)
	c.PostJSON(endpoint, row{"action": "edit", "data": row{"2": row{"team": "Gold"}}}).AssertForbidden()
	c.PostJSON(endpoint, row{"action": "edit", "data": row{"1": row{"team": "Gold"}}}).AssertOK().AssertJSONPath("data.0.team", "Gold")
	response := c.PostJSON(endpoint, row{"action": "create", "data": []row{{"name": "New"}}}).AssertStatus(500)
	if !errors.Is(response.Cause, failed) {
		t.Fatalf("unexpected error: %v", response.Cause)
	}
}
