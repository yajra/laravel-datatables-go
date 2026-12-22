package editor

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"mime"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/web"
)

const (
	maxBody = 64 << 10
	maxRows = 100
)

type submission struct {
	action string
	ids    []string
	rows   map[string]map[string]any
}

func parse(r *web.Request) (submission, error) {
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if kind == "multipart/form-data" {
		data, err := r.Bind[struct {
			Action string `json:"action"`
		}]()
		if err != nil || data.Action != "upload" {
			return submission{}, Message("Expected an Editor upload")
		}
		return submission{action: "upload"}, nil
	}
	// Laravel has already parsed the body. Inspect the buffered bytes so
	// duplicate form fields and numeric row IDs survive input normalization.
	raw, err := r.PeekBody(maxBody + 1)
	if err != nil || len(raw) > maxBody {
		return submission{}, Message("Editor submission exceeds the body limit or could not be read")
	}
	var s submission
	switch {
	case kind == "application/x-www-form-urlencoded":
		values, err := url.ParseQuery(string(raw))
		if err != nil {
			return s, Message("Expected an Editor form submission")
		}
		if len(values["action"]) > 1 {
			return s, Message("Expected one Editor action")
		}
		s.action = values.Get("action")
		if s.action == "read" {
			for _, k := range slices.Sorted(maps.Keys(values)) {
				if strings.HasPrefix(k, "ids[") && strings.HasSuffix(k, "]") {
					s.ids = append(s.ids, values[k]...)
				}
			}
		} else if s.mutates() {
			if err = s.parseForm(values); err != nil {
				return s, err
			}
		}
	case r.IsJSON():
		var body struct {
			Action string `json:"action"`
			Data   any    `json:"data"`
			IDs    any    `json:"ids"`
		}
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		if err := decoder.Decode(&body); err != nil {
			return s, Message("Expected an Editor form or JSON object with an action")
		}
		s.action = body.Action
		if s.action == "read" && body.IDs != nil {
			ids, ok := body.IDs.([]any)
			if !ok {
				return s, Message("Invalid Editor IDs")
			}
			for _, id := range ids {
				if !scalar(id) || id == nil {
					return s, Message("Invalid Editor IDs")
				}
				s.ids = append(s.ids, fmt.Sprint(id))
			}
		} else if s.mutates() {
			if err = s.parseRows(body.Data); err != nil {
				return s, err
			}
		}
	default:
		return s, Message("Expected an Editor form or JSON object with an action")
	}
	if s.action == "" {
		return s, Message("Missing Editor action")
	}
	if len(s.ids) > maxRows || len(s.rows) > maxRows {
		return s, Message("Too many Editor rows")
	}
	for id, fields := range s.rows {
		if id == "" || len(id) > 128 || strings.ContainsAny(id, "[]") {
			return s, Message("Invalid Editor row or field")
		}
		for key, v := range fields {
			if key == "" || strings.ContainsAny(key, "[]") || !scalar(v) {
				return s, Message("Invalid Editor row or field")
			}
			if str, ok := v.(string); ok {
				fields[key] = strings.TrimSpace(str)
			}
		}
	}
	return s, nil
}

func (s submission) mutates() bool {
	switch s.action {
	case "create", "edit", "remove", "restore", "forceDelete":
		return true
	}
	return false
}

func scalar(v any) bool {
	switch v.(type) {
	case nil, string, json.Number, bool:
		return true
	}
	return false
}

func (s *submission) parseForm(values url.Values) error {
	s.rows = map[string]map[string]any{}
	for key, items := range values {
		name, ok := strings.CutPrefix(key, "data[")
		if !ok {
			continue
		}
		name, closed := strings.CutSuffix(name, "]")
		id, field, split := strings.Cut(name, "][")
		if !closed || !split {
			return Message("Invalid Editor row or field")
		}
		if len(items) != 1 {
			return Message("Duplicate Editor field")
		}
		if s.rows[id] == nil {
			s.rows[id] = map[string]any{}
		}
		s.rows[id][field] = items[0]
	}
	return nil
}

func (s *submission) parseRows(data any) error {
	s.rows = map[string]map[string]any{}
	switch rows := data.(type) {
	case []any:
		for i, row := range rows {
			fields, ok := row.(map[string]any)
			if !ok {
				return Message("Invalid Editor rows")
			}
			s.rows[strconv.Itoa(i)] = fields
		}
	case map[string]any:
		for id, row := range rows {
			// PHP serializes an empty keyed row as [] when a delete or
			// restore has no fields. It still needs its per-row check.
			if empty, ok := row.([]any); ok && len(empty) == 0 && s.action != "create" && s.action != "edit" {
				s.rows[id] = map[string]any{}
				continue
			}
			fields, ok := row.(map[string]any)
			if !ok {
				return Message("Invalid Editor rows")
			}
			s.rows[id] = fields
		}
	default:
		return Message("Invalid Editor rows")
	}
	return nil
}
