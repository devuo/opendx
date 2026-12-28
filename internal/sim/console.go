package sim

import (
	"encoding/json"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/devuo/opendx/internal/seed"
)

func (s *Sim) consoleHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.page(home))
	mux.HandleFunc("GET /requests", s.page(requests))
	mux.HandleFunc("GET /api/state", s.apiState)
	mux.HandleFunc("POST /reset", s.action(func(r *http.Request) error {
		return s.Reset(r.PostFormValue("fixture"))
	}))
	mux.HandleFunc("POST /advance", s.action(func(r *http.Request) error {
		if by := r.PostFormValue("by"); by != "" {
			d, err := time.ParseDuration(by)
			if err != nil || d <= 0 {
				return badInput("by must be a positive duration such as 1m, 1h or 24h")
			}
			return s.AdvanceBy(d)
		}
		t, err := time.Parse(time.RFC3339, r.PostFormValue("to"))
		if err != nil {
			return badInput("to must be an RFC 3339 time")
		}
		return s.Advance(t)
	}))
	mux.HandleFunc("POST /restart", s.action(func(*http.Request) error { return s.Restart() }))
	mux.HandleFunc("POST /rate-limit", s.action(func(r *http.Request) error {
		n, err := strconv.Atoi(r.PostFormValue("count"))
		if err != nil || n < 0 {
			return badInput("count must be a whole number")
		}
		s.RateLimit(n)
		return nil
	}))
	return mux
}

type badInput string

func (e badInput) Error() string { return string(e) }

// action runs a console form and goes back to the console. Every action
// finishes, including opendx's scheduler pass, before the browser is
// redirected, so a scenario can be stepped deterministically.
func (s *Sim) action(run func(*http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := run(r); err != nil {
			status := http.StatusInternalServerError
			if _, ok := err.(badInput); ok {
				status = http.StatusBadRequest
			}
			http.Error(w, err.Error(), status)
			return
		}
		back := "/"
		if ref, err := url.Parse(r.Referer()); err == nil && ref.Path == "/requests" {
			back = "/requests"
		}
		http.Redirect(w, r, back, http.StatusSeeOther)
	}
}

func (s *Sim) apiState(w http.ResponseWriter, r *http.Request) {
	st, err := s.State(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(st)
}

type pageData struct {
	State
	Fixtures       []Fixture
	URL, SlackURL  string
	Names          map[string]string
	SignOutOfSlack string
	NewestMessages []Message
	NewestRequests []Request
}

func (s *Sim) page(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		st, err := s.State(r.Context())
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		names := map[string]string{}
		for _, p := range seed.People {
			names[p.SlackUserID] = p.Name
		}
		messages, reqs := slices.Clone(st.Messages), slices.Clone(st.Requests)
		slices.Reverse(messages)
		slices.Reverse(reqs)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = t.Execute(w, pageData{
			State: st, Fixtures: Fixtures, URL: s.URL, SlackURL: s.SlackURL, Names: names,
			SignOutOfSlack: s.SlackURL + "/signout?return=" + url.QueryEscape(s.URL+"/login"),
			NewestMessages: messages, NewestRequests: reqs,
		})
	}
}

var funcs = template.FuncMap{
	"when": func(t time.Time) string { return t.UTC().Format("Mon 2006-01-02 15:04 MST") },
	"rfc":  func(t time.Time) string { return t.UTC().Format(time.RFC3339) },
}

const layout = `{{define "top"}}<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>OpenDX simulator</title>
<style>
:root{--fg:#1f2328;--muted:#59636e;--line:#d1d9e0;--bg:#fff;--panel:#f6f8fa;--accent:#0969da;--warn:#9a6700}
@media (prefers-color-scheme: dark){:root{--fg:#e6edf3;--muted:#9198a1;--line:#3d444d;--bg:#0d1117;--panel:#151b23;--accent:#4493f8;--warn:#d29922}}
body{font-family:system-ui,sans-serif;color:var(--fg);background:var(--bg);max-width:72rem;margin:0 auto;padding:1rem}
a{color:var(--accent)}h1{font-size:1.3rem;margin:.2rem 0}h2{font-size:1.05rem;margin:1.4rem 0 .5rem}
nav a{margin-right:1rem}.muted{color:var(--muted)}.warn{color:var(--warn)}
section{background:var(--panel);border:1px solid var(--line);border-radius:8px;padding:.8rem 1rem;margin:.8rem 0}
form{display:inline-block;margin:.2rem .4rem .2rem 0}button,select,input{font:inherit;padding:.3rem .6rem}
table{border-collapse:collapse;width:100%;font-size:.9rem}td,th{border-top:1px solid var(--line);padding:.35rem;text-align:left;vertical-align:top}
pre{white-space:pre-wrap;word-break:break-word;margin:0;font-size:.85rem}
.dm{border-top:1px solid var(--line);padding:.5rem 0}.dm:first-child{border-top:0}
.dm a{display:inline-block;background:#007a5a;color:white;font-weight:600;text-decoration:none;padding:.35rem .85rem;border-radius:.3rem}
.dm h3{margin:.5rem 0}.dm pre{font:inherit;white-space:pre-wrap;overflow-wrap:anywhere;margin:.5rem 0}
</style></head><body>
<h1>OpenDX release simulator</h1>
<nav><a href="/">Scenario</a><a href="/requests">Slack requests</a><a href="{{.URL}}" target="_blank">Open OpenDX</a><a href="{{.SignOutOfSlack}}">Sign out of the fake Slack</a></nav>
<p class="muted">Clock: <strong data-clock>{{when .Now}}</strong> · Fixture: <strong data-fixture>{{.Fixture}}</strong>{{if .Snapshot}} · Snapshot: <strong data-snapshot>{{.Snapshot}}</strong>{{end}}
{{if .RateLimited}} · <span class="warn" data-rate-limit>The fake Slack will answer the next {{.RateLimited}} chat.postMessage with HTTP 429</span>{{end}}</p>
<div>
<form method="post" action="/advance"><input type="hidden" name="by" value="1m"><button type="submit">+1 minute</button></form>
<form method="post" action="/advance"><input type="hidden" name="by" value="1h"><button type="submit">+1 hour</button></form>
<form method="post" action="/advance"><input type="hidden" name="by" value="24h"><button type="submit">+1 day</button></form>
</div>
{{end}}`

var home = template.Must(template.Must(template.New("home").Funcs(funcs).Parse(layout)).Parse(`{{template "top" .}}
<section>
<h2>Fixture</h2>
<form method="post" action="/reset"><select name="fixture" aria-label="Fixture">{{range .Fixtures}}<option value="{{.Name}}"{{if eq .Name $.Fixture}} selected{{end}}>{{.Name}}</option>{{end}}</select>
<button type="submit">Reset scenario</button></form>
<form method="post" action="/restart"><button type="submit">Restart OpenDX</button></form>
<ul class="muted">{{range .Fixtures}}<li><strong>{{.Name}}</strong>: {{.Description}}</li>{{end}}</ul>
</section>
<section>
<h2>Time</h2>
{{range .Milestones}}<form method="post" action="/advance"><input type="hidden" name="to" value="{{rfc .At}}"><button type="submit">Advance to {{.Name}} ({{when .At}})</button></form>{{else}}<p class="muted">No upcoming Snapshot milestones.</p>{{end}}
</section>
<section>
<h2>Slack rate limits</h2>
<form method="post" action="/rate-limit"><label>Answer the next <input type="number" name="count" min="0" value="1" style="width:4rem"> chat.postMessage requests with HTTP 429</label> <button type="submit">Rate limit</button></form>
<p class="muted">OpenDX leaves a rate-limited Notification pending and retries it on the next scheduler tick: advance a minute to see the retry under <a href="/requests">Slack requests</a>.</p>
</section>
<section>
<h2>Delivered Slack DMs ({{len .NewestMessages}})</h2>
{{range .NewestMessages}}<div class="dm" data-dm data-recipient="{{.Recipient}}">
<div><strong>{{index $.Names .Recipient}}</strong> <span class="muted">{{.Recipient}} · {{when .At}}{{if .SenderName}} · from {{.SenderName}}{{end}}</span></div>
{{if .Title}}<h3>{{.Title}}</h3>{{end}}
<pre>{{.Text}}</pre>
{{if .Context}}<p class="muted">{{.Context}}</p>{{end}}
{{if .ButtonURL}}<a href="{{.ButtonURL}}" target="_blank">{{.ButtonLabel}}</a>{{end}}
</div>{{else}}<p class="muted">No DMs yet.</p>{{end}}
</section>
</body></html>`))

var requests = template.Must(template.Must(template.New("requests").Funcs(funcs).Parse(layout)).Parse(`{{template "top" .}}
<h2>Captured Slack Web API requests ({{len .NewestRequests}}, newest first)</h2>
<table><thead><tr><th>Clock</th><th>Method</th><th>Status</th><th>Request</th><th>Response</th></tr></thead><tbody>
{{range .NewestRequests}}<tr data-request data-method="{{.Method}}" data-status="{{.Status}}"><td>{{when .At}}</td><td>{{.Method}}</td><td>{{.Status}}{{if .RetryAfter}} <span class="warn">Retry-After: {{.RetryAfter}}</span>{{end}}</td><td><pre>{{.Body}}</pre></td><td><pre>{{.Response}}</pre></td></tr>
{{else}}<tr><td colspan="5" class="muted">No requests yet.</td></tr>{{end}}
</tbody></table>
</body></html>`))
