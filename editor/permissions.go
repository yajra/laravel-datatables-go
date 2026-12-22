package editor

import (
	"context"
	"errors"
	"html"
	"net/http"

	"go.laravel.com/auth"
	"go.laravel.com/web"
)

// Policy maps abilities to checks on the scoped, unmodified record. The record
// is nil for create, upload and custom actions. Return nil to allow the action,
// an auth.Denial to explain a refusal, or another error to fail the request.
type Policy[T any] map[string]func(context.Context, *T) error

// Permission overrides the policy for one action. Its zero value denies access.
type Permission struct {
	allow   bool
	ability string
}

// Allow skips the policy for this action. The request-wide Authorize still runs.
func Allow() Permission { return Permission{allow: true} }

// Deny disables the action, even for empty batches.
func Deny() Permission { return Permission{} }

// Ability checks the editor policy first, then a named gate if the method is absent.
func Ability(name string) Permission { return Permission{ability: name} }

func defaultAbility(action string) string {
	switch action {
	case "read":
		return "view"
	case "edit":
		return "update"
	case "remove":
		return "delete"
	}
	return action
}

// Only denials from an action check are rendered as Editor errors. In
// particular, authentication failures still go to Laravel's error handler.
type actionDenial struct {
	action string
	*auth.Denial
}

func (d *actionDenial) response() *web.Response {
	message := d.Message
	if message == "" {
		message = "This action is unauthorized."
	}
	status := d.Status
	if status == 0 {
		status = http.StatusForbidden
	}
	return web.JSON(map[string]any{
		"action": d.action, "data": []row{},
		"error": `<div class="DTE_Form_Error_Item">` + html.EscapeString(message) + "</div>",
	}).WithStatus(status)
}

func (e Editor[T]) check(ctx context.Context, action string, record *T) error {
	override, explicit := e.ActionPermissions[action]
	if override.allow || (!explicit && e.Policy == nil) {
		return nil
	}
	name := override.ability
	if !explicit {
		name = defaultAbility(action)
	}
	check, found := e.Policy[name]
	if explicit && !found {
		check = e.Gates[name]
	}
	if name == "" || check == nil {
		return &actionDenial{action, &auth.Denial{Status: http.StatusForbidden}}
	}
	err := check(ctx, record)
	var denied *auth.Denial
	if errors.As(err, &denied) {
		return &actionDenial{action, denied}
	}
	return err
}
