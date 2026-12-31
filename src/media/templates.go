package media

import (
	"html/template"

	"media-roller/templates"
)

func pageTemplate(name string, funcs template.FuncMap) *template.Template {
	page := template.New(name).Funcs(template.FuncMap{"queueEnabled": isMediaListEnabled}).Funcs(funcs)
	return template.Must(page.ParseFS(templates.Files, "media/"+name, "media/masthead.html"))
}
