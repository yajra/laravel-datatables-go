package datatables

import (
	"strings"
	"unicode"
)

// Column binds a JSON field to a server field. Its methods return updated
// copies, so a definition can safely be shared across requests.
type Column struct {
	data, name, title                                                 string
	titleAttr, footer, className, width, defaultContent               string
	searchable, orderable, visible, exportable, printable, renderText bool
}

// Col makes a visible, searchable, orderable and exportable column.
func Col(data string) Column {
	return Column{data: data, name: data, title: headline(data), searchable: true, orderable: true, visible: true, exportable: true, printable: true}
}

// Computed is a display column with server search and ordering disabled.
func Computed(data string) Column { return Col(data).Searchable(false).Orderable(false) }

func (c Column) Name(name string) Column           { c.name = name; return c }
func (c Column) Title(title string) Column         { c.title = title; return c }
func (c Column) Searchable(on bool) Column         { c.searchable = on; return c }
func (c Column) Orderable(on bool) Column          { c.orderable = on; return c }
func (c Column) Exportable(on bool) Column         { c.exportable = on; return c }
func (c Column) Printable(on bool) Column          { c.printable = on; return c }
func (c Column) Visible(on bool) Column            { c.visible = on; return c }
func (c Column) TitleAttr(text string) Column      { c.titleAttr = text; return c }
func (c Column) Footer(text string) Column         { c.footer = text; return c }
func (c Column) ClassName(name string) Column      { c.className = name; return c }
func (c Column) Width(width string) Column         { c.width = width; return c }
func (c Column) DefaultContent(text string) Column { c.defaultContent = text; return c }
func (c Column) RenderText() Column                { c.renderText = true; return c }

func headline(data string) string {
	var s strings.Builder
	start, lower := true, false
	for _, r := range data {
		if strings.ContainsRune("._- ", r) {
			start, lower = true, false
			continue
		}
		if start || lower && unicode.IsUpper(r) {
			if s.Len() != 0 {
				s.WriteByte(' ')
			}
			s.WriteRune(unicode.ToUpper(r))
		} else {
			s.WriteRune(r)
		}
		start, lower = false, unicode.IsLower(r) || unicode.IsDigit(r)
	}
	return s.String()
}
