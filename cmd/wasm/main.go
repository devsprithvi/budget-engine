//go:build js && wasm

// Command wasm is the Budget Engine calculator compiled to WebAssembly for
// the static site. It exposes budgetCalc(catalogJSON, query, base), which
// renders the calculator template with the same engine and template the live
// server uses, and returns the page's main HTML.
//
//	GOOS=js GOARCH=wasm go build -o dist/static/budget.wasm ./cmd/wasm
package main

import (
	"bytes"
	"encoding/json"
	"html/template"
	"net/url"
	"strings"
	"syscall/js"

	"budgetengine/internal/catalog"
	"budgetengine/internal/ui"
)

func main() {
	tpl := template.Must(template.New("").Funcs(ui.Funcs()).ParseFS(ui.FS, "templates/calc.html"))
	js.Global().Set("budgetCalc", js.FuncOf(func(this js.Value, args []js.Value) any {
		if len(args) != 3 {
			return errorHTML("budgetCalc(catalogJSON, query, base) needs 3 arguments")
		}
		c := catalog.New()
		if err := json.Unmarshal([]byte(args[0].String()), c); err != nil {
			return errorHTML("catalog.json: " + err.Error())
		}
		qs, err := url.ParseQuery(strings.TrimPrefix(args[1].String(), "?"))
		if err != nil {
			return errorHTML("query: " + err.Error())
		}
		data := ui.CalcData(c, qs)
		data["Static"] = true
		var buf bytes.Buffer
		if err := tpl.ExecuteTemplate(&buf, "content", data); err != nil {
			return errorHTML(err.Error())
		}
		return ui.Rewrite(buf.String(), args[2].String())
	}))
	select {} // keep the exported function alive
}

func errorHTML(msg string) string {
	return `<p class="alert err">` + template.HTMLEscapeString(msg) + `</p>`
}
