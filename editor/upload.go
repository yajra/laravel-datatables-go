package editor

import (
	"cmp"
	"context"
	"errors"

	"go.laravel.com/storage"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"
)

func (e Editor[T]) upload(r *web.Request) *web.Response {
	input, err := r.Bind[struct {
		Field string `json:"uploadField"`
	}]()
	if err != nil {
		return failure(err)
	}
	field := cmp.Or(input.Field, "file")
	invalid := func(message string) *web.Response {
		return web.JSON(map[string]any{"action": "upload", "data": []row{}, "fieldErrors": []FieldError{{field, message}}})
	}
	rules, ok := e.UploadRules[field]
	if !ok {
		return invalid("Uploads are disabled for this field")
	}
	var form struct {
		Upload *web.Upload `json:"upload"`
	}
	rules = append([]validation.Rule{rule.Required}, rules...)
	if err = r.ValidateInto(&form, rule.Field(&form.Upload, rules...)); err != nil {
		var input *web.InputError
		if errors.As(err, &input) {
			return invalid(input.Error())
		}
		return web.Fail(err)
	}
	diskName, dir := cmp.Or(e.UploadDisk, "public"), cmp.Or(e.UploadDirectory, "editor")
	disk := storage.From(r).Disk(diskName)
	id, err := form.Upload.Store(r, disk, dir)
	if err != nil {
		return web.Fail(err)
	}
	url, err := disk.URL(r, id)
	if err != nil {
		// A canceled request must not leave an inaccessible file behind.
		return web.Fail(errors.Join(err, disk.Delete(context.WithoutCancel(r), id)))
	}
	metadata := map[string]any{
		"filename": id, "original_name": form.Upload.Name, "size": form.Upload.Size,
		"directory": dir, "disk": diskName, "url": url,
	}
	return web.JSON(map[string]any{
		"action": "upload", "data": []row{}, "upload": map[string]string{"id": id},
		"files": map[string]any{"files": map[string]any{id: metadata}},
	})
}
