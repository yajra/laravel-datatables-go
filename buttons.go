package datatables

import (
	"encoding/json"
	"regexp"
	"strings"

	"go.laravel.com/web"
)

// Button describes an action for the embedded mountDataTable helper.
type Button struct {
	Kind     string `json:"kind"`
	Label    string `json:"text"`
	Filename string `json:"filename,omitempty"`
}

func CSV(filename string) Button { return Button{Kind: "csv", Label: "Export CSV", Filename: filename} }
func Reload() Button             { return Button{Kind: "reload", Label: "Reload"} }
func Reset() Button              { return Button{Kind: "reset", Label: "Reset search"} }
func Duplicate() Button          { return Button{Kind: "duplicate", Label: "Duplicate"} }
func DuplicateSingle() Button    { return Button{Kind: "duplicateSingle", Label: "Duplicate"} }
func Restore() Button            { return Button{Kind: "restore", Label: "Restore"} }
func ForceDelete() Button        { return Button{Kind: "forceDelete", Label: "Delete permanently"} }
func ForceDeleteSingle() Button {
	return Button{Kind: "forceDeleteSingle", Label: "Delete permanently"}
}
func (b Button) Text(label string) Button { b.Label = label; return b }

var safeFilename = regexp.MustCompile(`^[a-zA-Z0-9._ -]+$`)

// Respond serves JSON or, for action=csv, every matching row in the active
// order. CSV export requires an explicit set of server columns.
func (t *Table[T]) Respond() *web.Response { return t.respond(t.columns, "export.csv") }

func (t *Table[T]) respond(columns []Column, filename string) *web.Response {
	t.Columns(columns...)
	if t.err != nil {
		return web.Fail(t.err)
	}
	if t.input.Action != "csv" {
		return t.ToJSON()
	}
	if strings.TrimSpace(filename) == "" || !safeFilename.MatchString(filename) {
		return web.Abortf(500, "Invalid export filename")
	}
	var visible []Column
	for _, c := range columns {
		if c.visible && c.exportable {
			visible = append(visible, c)
		}
	}
	if len(visible) == 0 {
		return web.Abortf(422, "There are no visible columns to export")
	}
	rows, err := t.run(true)
	if err != nil {
		return web.Fail(err)
	}
	var csv strings.Builder
	csv.WriteString("\ufeff")
	for i, c := range visible {
		writeField(&csv, i, c.title, true)
	}
	csv.WriteString("\r\n")
	for _, row := range rows {
		if err := t.ctx.Err(); err != nil {
			return web.Fail(err)
		}
		for i, c := range visible {
			value := get(row, c.data)
			text, isText := value.(string)
			if value != nil && !isText {
				encoded, err := json.Marshal(value)
				if err != nil {
					return web.Fail(err)
				}
				text = string(encoded)
			}
			writeField(&csv, i, text, isText)
		}
		csv.WriteString("\r\n")
	}
	return web.Text(csv.String()).
		WithHeader("Content-Type", "text/csv; charset=utf-8").
		WithHeader("Content-Disposition", `attachment; filename="`+filename+`"`).
		WithHeader("Cache-Control", "private, no-store")
}

// All cells are quoted. Neutralize spreadsheet formulas only in text cells,
// so negative numbers stay numeric and leading whitespace cannot hide a formula.
func writeField(csv *strings.Builder, i int, text string, isText bool) {
	if i > 0 {
		csv.WriteByte(',')
	}
	csv.WriteByte('"')
	if isText && (strings.IndexAny(text, "\t\r\n") == 0 || strings.IndexAny(strings.TrimSpace(text), "=+-@＝＋－＠") == 0) {
		csv.WriteByte('\'')
	}
	csv.WriteString(strings.ReplaceAll(text, `"`, `""`))
	csv.WriteByte('"')
}
