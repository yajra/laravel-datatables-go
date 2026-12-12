package datatables

import (
	"embed"
	"encoding/json"
	"html/template"
	"io/fs"
	"slices"
	"strings"

	laravel "go.laravel.com"
)

//go:embed public/datatables.js
var assets embed.FS

func registerAssets(app *laravel.Registrar) error {
	public, err := fs.Sub(assets, "public")
	if err != nil {
		return err
	}
	app.Assets("datatables", public)
	return nil
}

// HTMLBuilder defines both the table markup and the browser's JSON options.
type HTMLBuilder struct {
	id, class, label string
	options          options
}

type options struct {
	Ajax       any      `json:"ajax"`
	Columns    []Column `json:"columns"`
	ServerSide bool     `json:"serverSide"`
	Processing bool     `json:"processing"`
	Searching  bool     `json:"searching"`
	Paging     bool     `json:"paging"`
	PagingType string   `json:"pagingType,omitempty"`
	PageLength int      `json:"pageLength"`
	LengthMenu []int    `json:"lengthMenu"`
	Order      [][2]any `json:"order"`
	OrderMulti bool     `json:"orderMulti"`
	Buttons    []Button `json:"buttons,omitempty"`
}

// HTML starts a server-side table. Serialize the builder directly with web.JSON
// or pass it into a script expression in an html/template view.
func HTML(id string) *HTMLBuilder {
	return &HTMLBuilder{id: id, class: "display", options: options{
		Ajax: "", Columns: []Column{}, ServerSide: true, Processing: true, Searching: true, Paging: true,
		PageLength: 10, LengthMenu: []int{10, 25, 50, 100}, Order: [][2]any{},
	}}
}

func (h *HTMLBuilder) Ajax(url string) *HTMLBuilder { h.options.Ajax = url; return h }
func (h *HTMLBuilder) PostAjax(url string) *HTMLBuilder {
	h.options.Ajax = map[string]string{"url": url, "type": "POST"}
	return h
}
func (h *HTMLBuilder) Columns(columns ...Column) *HTMLBuilder {
	h.options.Columns = append([]Column{}, columns...)
	return h
}
func (h *HTMLBuilder) Class(css string) *HTMLBuilder       { h.class = css; return h }
func (h *HTMLBuilder) Label(label string) *HTMLBuilder     { h.label = label; return h }
func (h *HTMLBuilder) ServerSide(on bool) *HTMLBuilder     { h.options.ServerSide = on; return h }
func (h *HTMLBuilder) Processing(on bool) *HTMLBuilder     { h.options.Processing = on; return h }
func (h *HTMLBuilder) Searching(on bool) *HTMLBuilder      { h.options.Searching = on; return h }
func (h *HTMLBuilder) Paging(on bool) *HTMLBuilder         { h.options.Paging = on; return h }
func (h *HTMLBuilder) PagingType(kind string) *HTMLBuilder { h.options.PagingType = kind; return h }
func (h *HTMLBuilder) PageLength(n int) *HTMLBuilder       { h.options.PageLength = n; return h }
func (h *HTMLBuilder) LengthMenu(lengths ...int) *HTMLBuilder {
	h.options.LengthMenu = slices.Clone(lengths)
	return h
}
func (h *HTMLBuilder) OrderMulti(on bool) *HTMLBuilder { h.options.OrderMulti = on; return h }
func (h *HTMLBuilder) OrderBy(index int, direction string) *HTMLBuilder {
	if !strings.EqualFold(direction, "desc") {
		direction = "asc"
	}
	h.options.Order = append(h.options.Order, [2]any{index, strings.ToLower(direction)})
	return h
}
func (h *HTMLBuilder) Buttons(buttons ...Button) *HTMLBuilder {
	h.options.Buttons = slices.Clone(buttons)
	return h
}

func (h HTMLBuilder) MarshalJSON() ([]byte, error) { return json.Marshal(h.options) }

func (c Column) MarshalJSON() ([]byte, error) {
	out := Row{"data": c.data, "name": c.name, "title": entities.Replace(c.title),
		"orderable": c.orderable, "searchable": c.searchable, "exportable": c.exportable,
		"printable": c.printable, "visible": c.visible}
	if c.titleAttr != "" {
		out["titleAttr"] = c.titleAttr
	}
	if c.className != "" {
		out["className"] = c.className
	}
	if c.width != "" {
		out["width"] = c.width
	}
	if c.defaultContent != "" {
		out["defaultContent"] = c.defaultContent
	}
	if c.renderText {
		out["render"] = []string{"text"}
	}
	return json.Marshal(out)
}

// Table returns trusted markup built from escaped text and attribute values.
// It never interpolates executable JavaScript.
func (h *HTMLBuilder) Table() template.HTML {
	var html strings.Builder
	attr := func(name, value string) {
		html.WriteString(" " + name + `="` + entities.Replace(value) + `"`)
	}
	html.WriteString("<table")
	attr("id", h.id)
	attr("class", h.class)
	if h.label != "" {
		attr("aria-label", h.label)
	}
	html.WriteString("><thead><tr>")
	footer := false
	for _, c := range h.options.Columns {
		html.WriteString(`<th scope="col"`)
		if c.titleAttr != "" {
			attr("title", c.titleAttr)
		}
		html.WriteString(">" + entities.Replace(c.title) + "</th>")
		footer = footer || c.footer != ""
	}
	html.WriteString("</tr></thead><tbody></tbody>")
	if footer {
		html.WriteString("<tfoot><tr>")
		for _, c := range h.options.Columns {
			html.WriteString("<th>" + entities.Replace(c.footer) + "</th>")
		}
		html.WriteString("</tr></tfoot>")
	}
	html.WriteString("</table>")
	return template.HTML(html.String())
}
