package login

import (
	"crypto/sha256"
	"encoding/base64"
	"html/template"
	"net/http"
	"unicode"
)

func printable(r rune) bool { return unicode.IsPrint(r) } // no control characters, and nothing that turns text around

const style = `:root{color-scheme:light dark}
body{margin:0;min-height:100vh;display:grid;place-items:center;font:16px/1.5 system-ui,sans-serif;background:light-dark(#f6f6f7,#131316);color:light-dark(#1c1c1f,#ececef)}
main{box-sizing:border-box;width:min(28rem,100vw);padding:2rem}
h1{font-size:1.375rem;line-height:1.3;margin:0 0 1rem}
p{margin:0 0 1rem;overflow-wrap:anywhere}
button{font:inherit;font-weight:600;padding:.625rem 1.25rem;border:0;border-radius:.5rem;background:#c2410c;color:#fff;cursor:pointer}
button:focus-visible{outline:3px solid #fb923c;outline-offset:2px}
footer{margin-top:2.5rem;font-size:.8125rem;color:light-dark(#5c5c66,#a0a0ab);overflow-wrap:anywhere}
a{color:inherit}`

// Policy lets the pages do nothing but show themselves, and send the one form. The answer to it leads to the app.
var Policy = func() string {
	h := sha256.Sum256([]byte(style))
	return "default-src 'none'; style-src 'sha256-" + base64.StdEncoding.EncodeToString(h[:]) + "'; form-action 'self' http://127.0.0.1:*; frame-ancestors 'none'; base-uri 'none'"
}()

// Protect sets the headers for everything that the server answers.
func Protect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", Policy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		h.Set("Strict-Transport-Security", "max-age=31536000")
		next.ServeHTTP(w, r)
	})
}

var pages = template.Must(template.New("").Parse(`
{{define "top"}}<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>FoxTerm Server</title><style>{{.Style}}</style></head><body><main>{{end}}
{{define "bottom"}}<footer>{{.About.Server}}<br>FoxTerm Server {{.About.Release}}, <a href="{{.About.Source}}" rel="noreferrer">source code</a></footer></main></body></html>{{end}}

{{define "home"}}{{template "top" .}}<h1>This is a FoxTerm Server</h1>
<p>To use it, enter its address in FoxTerm: <b>{{.About.Server}}</b></p>{{template "bottom" .}}{{end}}

{{define "invite"}}{{template "top" .}}<h1>You are invited</h1>
<p>Copy the whole address of this page. Then open FoxTerm, go to Organizations, and choose <b>Join with an invitation</b>. You can also choose <b>Sign in to a server</b> there and enter <b>{{.About.Server}}</b>.</p>
<p>You sign in with {{.Provider}}. The invitation is for you alone, so do not pass it on.</p>{{template "bottom" .}}{{end}}

{{define "problem"}}{{template "top" .}}<h1>You are not signed in</h1><p>{{.Data}}</p>{{template "bottom" .}}{{end}}

{{define "question"}}{{template "top" .}}<h1>Sign in to FoxTerm on {{.Data.Device}}?</h1>
<p>You are <b>{{.Data.Who.Name}}</b>{{with .Data.Who.Email}} ({{.}}){{end}}.</p>
<p>Only continue if you have just chosen Sign in, in FoxTerm on this computer. Otherwise close this page.</p>
<form method="post" action="/approve"><input type="hidden" name="form" value="{{.Data.Form}}"><button>Sign in</button></form>{{template "bottom" .}}{{end}}
`))
