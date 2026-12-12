package handlers

import (
	"context"
	"os"
	"regexp"
	"time"

	dt "github.com/yajra/laravel-datatables-go"
	"github.com/yajra/laravel-datatables-go/editor"
	"go.laravel.com/config"
	"go.laravel.com/storage"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"
)

type EditorUser struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Team       string     `json:"team"`
	Attachment string     `json:"attachment"`
	DeletedAt  *time.Time `json:"deleted_at"`
}

var attachmentPath = regexp.MustCompile(`^editor/[a-zA-Z0-9]{40}\.(png|jpg|jpeg|pdf)$`)

func storedAttachment(ctx context.Context, f validation.Field) error {
	id := f.String()
	if id == "" {
		return nil
	}
	if attachmentPath.MatchString(id) {
		exists, err := storage.From(ctx).Disk("public").Exists(ctx, id)
		if err != nil {
			return err
		}
		if exists {
			return nil
		}
	}
	return f.Fail("Choose an uploaded attachment.")
}

func rules(m *EditorUser) validation.Rules {
	required := rule.Required.Message("Enter between 1 and 100 characters")
	max := rule.Max(100).Message("Enter between 1 and 100 characters")
	return validation.For(m,
		rule.Field(&m.Name, required, max),
		rule.Field(&m.Team, required, max),
		rule.Field(&m.Attachment, rule.Func(storedAttachment)),
	)
}

func members() editor.Editor[EditorUser] {
	return editor.Editor[EditorUser]{
		Fields: []string{"name", "team", "attachment"}, DeletedAt: "deleted_at",
		CreateRules: rules, EditRules: rules,
		UploadRules: map[string][]validation.Rule{"attachment": {rule.Mimes("png", "jpg", "jpeg", "pdf"), rule.Max(2048)}},
		Authorize: func(r *web.Request) error {
			if env := config.From(r).App.Env; env != config.Local && env != config.Testing {
				return web.Errorf(404, "Not found")
			}
			return nil
		},
		Actions: map[string]web.Handler{"countUsers": countUsers},
	}
}

func countUsers(r *web.Request) *web.Response {
	n, err := members().ActiveQuery().Count(r)
	if err != nil {
		return web.Fail(err)
	}
	return web.JSON(n)
}

func editorTable(r *web.Request) dt.DataTable {
	trash := r.URL.Query().Get("trash") == "1"
	endpoint := "/editor/data"
	buttons := []dt.Button{dt.Duplicate()}
	title := "Editor"
	if trash {
		endpoint += "?trash=1"
		buttons = []dt.Button{dt.Restore(), dt.ForceDelete()}
		title = "Trash"
	}
	return dt.DataTable{
		HTML: dt.HTML("users").Label(title+" users").PostAjax(endpoint).
			Columns(dt.Col("id").Title("ID"), dt.Col("name").RenderText(), dt.Col("team").RenderText(), dt.Computed("attachment")).
			OrderBy(0, "asc").Buttons(buttons...),
		Source: func(d *dt.DataTables) (dt.Source, error) {
			edit := members()
			q := edit.ActiveQuery()
			if trash {
				q = edit.Query().WhereNotNull(edit.DeletedAt)
			}
			return d.Model(q).EscapeColumns(), nil
		},
		ViewData: dt.Row{"page": "editor", "title": title, "trash": trash},
	}
}

func EditorIndex(r *web.Request) *web.Response {
	table := editorTable(r)
	app := config.From(r).App
	_, js := os.Stat(app.PublicPath("editor", "dataTables.editor.js"))
	_, css := os.Stat(app.PublicPath("editor", "editor.dataTables.css"))
	table.ViewData["licensed"] = js == nil && css == nil
	return table.Render(r, "table")
}
func EditorStore(r *web.Request) *web.Response     { return members().Process(r) }
func EditorDataStore(r *web.Request) *web.Response { return editorTable(r).Respond(dt.From(r)) }
