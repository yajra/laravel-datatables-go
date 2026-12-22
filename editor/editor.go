// Package editor implements the server-side DataTables Editor protocol.
// Applications supply a model, writable fields, validation and authorization.
package editor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/web"
)

// Editor can be shared by handlers after configuration. Scope applies to
// reads and writes. Use Connection to select a named Laravel connection for
// the entire transaction. A scope should only add query constraints.
type Editor[T any] struct {
	Fields     []string
	Connection string
	DeletedAt  string
	Scope      func(*model.Builder[T]) *model.Builder[T]
	Authorize  func(*web.Request) error
	// A non-nil Policy requires a matching ability for every enabled action.
	// Only explicit Ability overrides may fall back to Gates.
	Policy, Gates                       Policy[T]
	ActionPermissions                   map[string]Permission
	CreateRules, EditRules, RemoveRules func(*T) validation.Rules
	// Hooks run inside the batch transaction. Before can set server-owned
	// fields. An error from either hook rolls back every row in the batch.
	Before, After               func(context.Context, string, *T) error
	Actions                     map[string]web.Handler
	UploadRules                 map[string][]validation.Rule
	UploadDisk, UploadDirectory string
}

// Error is a message safe to show in an Editor form.
type Error struct {
	Message string       `json:"error,omitempty"`
	Fields  []FieldError `json:"fieldErrors,omitempty"`
}

type FieldError struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

func (e *Error) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return "Editor validation failed"
}

func Message(text string) *Error     { return &Error{Message: text} }
func Field(name, text string) *Error { return &Error{Fields: []FieldError{{name, text}}} }

func failure(err error) *web.Response {
	var denied *actionDenial
	if errors.As(err, &denied) {
		return denied.response()
	}
	var invalid *Error
	if errors.As(err, &invalid) {
		return web.JSON(invalid)
	}
	return web.Fail(err)
}

// Query returns the application scope including soft-deleted rows.
func (e Editor[T]) Query() *model.Builder[T] {
	q := model.Query[T]()
	if e.Scope != nil {
		q = q.Scope(e.Scope)
	}
	return q
}

// ActiveQuery is the scope used for editing and reading.
func (e Editor[T]) ActiveQuery() *model.Builder[T] {
	q := e.Query()
	if e.DeletedAt != "" {
		q = q.WhereNull(e.DeletedAt)
	}
	return q
}

type row map[string]json.RawMessage

func serialize[T any](m T) (row, error) {
	b, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	var out row
	if err = json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	if out == nil {
		return nil, fmt.Errorf("editor: model must serialize to an object")
	}
	out["DT_RowId"], err = json.Marshal(fmt.Sprint(model.Keys([]T{m})[0]))
	return out, err
}

// Process is a POST handler. Install it in the application's web middleware
// group for session and CSRF protection. Custom actions own their transactions.
func (e Editor[T]) Process(r *web.Request) *web.Response {
	if r.Method != "POST" {
		return web.Abort(405)
	}
	if e.Authorize != nil {
		if err := e.Authorize(r); err != nil {
			return failure(err)
		}
	}
	cmd, err := parse(r)
	if err != nil {
		return failure(err)
	}
	custom := !cmd.mutates() && cmd.action != "read" && cmd.action != "upload"
	if custom && e.Actions[cmd.action] == nil {
		return failure(Message("Unsupported Editor action"))
	}
	var ctx context.Context = r
	if e.Connection != "" {
		// Selecting a connection directly replaces a transaction carried by
		// the caller. Within keeps it when it belongs to the same pool.
		target := db.From(db.Connection(ctx, e.Connection))
		ctx = target.Within(ctx).Context(ctx)
	}
	override, explicit := e.ActionPermissions[cmd.action]
	if custom || cmd.action == "upload" || cmd.action == "create" || (explicit && override == Deny()) {
		if err := e.check(ctx, cmd.action, nil); err != nil {
			return failure(err)
		}
	}
	if custom {
		return e.Actions[cmd.action](r)
	}
	if cmd.action == "upload" {
		return e.upload(r)
	}
	if cmd.mutates() && len(cmd.rows) == 0 {
		return failure(Message("No Editor rows were submitted"))
	}
	schema, err := e.schema()
	if err != nil {
		return web.Fail(err)
	}
	var result []row
	if cmd.action == "read" {
		result, err = e.read(ctx, schema, cmd.ids)
	} else {
		result, err = db.TransactionValue(ctx, func(tx context.Context) ([]row, error) {
			rows := make([]row, 0, len(cmd.rows))
			for _, id := range slices.Sorted(maps.Keys(cmd.rows)) {
				item, err := e.change(tx, schema, cmd.action, id, cmd.rows[id])
				if err != nil {
					return nil, err
				}
				if item != nil {
					rows = append(rows, item)
				}
			}
			return rows, nil
		})
	}
	if err != nil {
		return failure(err)
	}
	return web.JSON(map[string]any{"action": cmd.action, "data": result})
}

func (e Editor[T]) read(ctx context.Context, s schema, ids []string) ([]row, error) {
	keys := make([]any, len(ids))
	for i, id := range ids {
		key, err := s.key(id)
		if err != nil {
			return nil, err
		}
		keys[i] = key
	}
	rows := make([]row, 0, len(ids))
	if len(keys) == 0 {
		return rows, nil
	}
	items, err := e.ActiveQuery().FindMany(ctx, keys)
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		if err := e.check(ctx, "read", &item); err != nil {
			return nil, err
		}
		r, err := serialize(item)
		if err != nil {
			return nil, err
		}
		rows = append(rows, r)
	}
	return rows, nil
}

func (e Editor[T]) change(ctx context.Context, s schema, action, id string, fields map[string]any) (row, error) {
	var item T
	var key any
	var err error
	if action != "create" {
		q := e.ActiveQuery()
		if action == "restore" || action == "forceDelete" {
			if e.DeletedAt == "" {
				return nil, Message("This editor does not use soft deletes")
			}
			q = e.Query()
			if action == "restore" {
				q = q.WhereNotNull(e.DeletedAt)
			}
		}
		key, err = s.key(id)
		if err != nil {
			return nil, err
		}
		item, err = q.LockForUpdate().Find(ctx, key)
		if err != nil {
			return nil, unavailable(err)
		}
		if err := e.check(ctx, action, &item); err != nil {
			return nil, err
		}
	}
	if action == "create" || action == "edit" {
		if err = s.fill(&item, fields); err != nil {
			return nil, err
		}
	}
	rules := e.EditRules
	switch action {
	case "create":
		rules = e.CreateRules
	case "remove", "forceDelete":
		rules = e.RemoveRules
	}
	if rules != nil {
		v := validation.Validator{Rules: rules(&item)}
		failed, err := v.Validate(ctx, validation.Input{Target: &item})
		if err != nil {
			return nil, err
		}
		if len(failed) > 0 {
			invalid := &Error{}
			for name, messages := range failed.All() {
				if len(messages) > 0 {
					invalid.Fields = append(invalid.Fields, FieldError{name, messages[0]})
				}
			}
			return nil, invalid
		}
	}
	if e.Before != nil {
		if err = e.Before(ctx, action, &item); err != nil {
			return nil, err
		}
	}
	switch action {
	case "create":
		err = model.Create(ctx, &item)
		key = model.Keys([]T{item})[0]
	case "edit":
		err = model.Save(ctx, &item)
	case "restore":
		err = model.Update(ctx, &item, db.Values{e.DeletedAt: nil})
	case "remove", "forceDelete":
		if action == "remove" && e.DeletedAt != "" {
			err = model.Update(ctx, &item, db.Values{e.DeletedAt: db.Raw("CURRENT_TIMESTAMP")})
		} else {
			err = model.Delete(ctx, &item)
		}
	}
	if err != nil {
		return nil, unavailable(err)
	}
	if e.After != nil {
		if err = e.After(ctx, action, &item); err != nil {
			return nil, err
		}
	}
	if action == "remove" || action == "forceDelete" {
		return nil, nil
	}
	// Never return or commit a row that left the authorized scope.
	stored, err := e.ActiveQuery().Find(ctx, key)
	if err != nil {
		return nil, unavailable(err)
	}
	return serialize(stored)
}

func unavailable(err error) error {
	var missing *db.NotFoundError
	if errors.As(err, &missing) {
		return Message("This row is unavailable")
	}
	return err
}
