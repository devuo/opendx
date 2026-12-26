package slacksim

import (
	"crypto/rand"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strings"
)

// authorize plays the Slack consent screen. A browser whose fake Slack
// cookie says who is signed in to Slack always approves; a browser with no
// cookie first chooses an account on a picker page.
func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	switch {
	case q.Get("response_type") != "code":
		http.Error(w, "response_type must be code", http.StatusBadRequest)
		return
	case q.Get("client_id") != s.ClientID:
		http.Error(w, "unknown client_id", http.StatusBadRequest)
		return
	case q.Get("scope") != RequiredScope:
		http.Error(w, fmt.Sprintf("scope must be %q, got %q", RequiredScope, q.Get("scope")), http.StatusBadRequest)
		return
	case q.Get("redirect_uri") == "" || q.Get("state") == "" || q.Get("nonce") == "":
		http.Error(w, "redirect_uri, state and nonce are required", http.StatusBadRequest)
		return
	}
	redirect, err := url.Parse(q.Get("redirect_uri"))
	if err != nil {
		http.Error(w, "bad redirect_uri", http.StatusBadRequest)
		return
	}
	back := func(key, value string) {
		v := redirect.Query()
		v.Set(key, value)
		v.Set("state", q.Get("state"))
		redirect.RawQuery = v.Encode()
		http.Redirect(w, r, redirect.String(), http.StatusFound)
	}
	s.mu.Lock()
	cancel := s.cancel
	s.mu.Unlock()
	if cancel {
		back("error", "access_denied")
		return
	}
	c, err := r.Cookie(CookieName)
	if err != nil {
		s.renderPicker(w, r)
		return
	}
	s.mu.Lock()
	id, ok := s.identity(c.Value)
	code := rand.Text()
	if ok {
		s.codes[code] = grant{identity: id, nonce: q.Get("nonce"), redirectURI: q.Get("redirect_uri")}
	}
	s.mu.Unlock()
	if !ok {
		http.Error(w, "unknown Slack user", http.StatusUnauthorized)
		return
	}
	back("code", code)
}

var picker = template.Must(template.New("picker").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Fake Slack sign-in</title>
<style>
body{font-family:system-ui,sans-serif;max-width:32rem;margin:2rem auto;padding:0 1rem;color:#1d1c1d}
h1{font-size:1.25rem}p{color:#555}ul{list-style:none;padding:0}li{margin:.25rem 0}
button{width:100%;text-align:left;padding:.6rem .8rem;border:1px solid #ccc;border-radius:6px;background:#fff;cursor:pointer;font:inherit}
button:hover{background:#f4ede4}small{color:#666}
</style></head><body>
<h1>Sign in to the fake Slack workspace</h1>
<p>This is the local simulator's stand-in for Slack. Choose who you are signed in to Slack as.</p>
<ul>{{range .Choices}}
<li><form method="post" action="/openid/connect/choose">
<input type="hidden" name="user" value="{{.UserID}}"><input type="hidden" name="continue" value="{{$.Continue}}">
<button type="submit">{{.Name}} <small>{{.Email}} · {{.UserID}}</small></button>
</form></li>{{else}}<li>The workspace has no active People.</li>{{end}}
</ul></body></html>`))

func (s *Server) renderPicker(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = picker.Execute(w, map[string]any{
		"Choices":  s.signInChoices(),
		"Continue": s.URL + r.URL.RequestURI(),
	})
}

// choose signs the browser in to the fake Slack and continues the
// authorization it came from.
func (s *Server) choose(w http.ResponseWriter, r *http.Request) {
	user, next := r.PostFormValue("user"), r.PostFormValue("continue")
	s.mu.Lock()
	_, ok := s.identity(user)
	s.mu.Unlock()
	if !ok {
		http.Error(w, "unknown Slack user", http.StatusBadRequest)
		return
	}
	if !strings.HasPrefix(next, s.URL+"/openid/connect/authorize?") {
		http.Error(w, "continue must be an authorize URL", http.StatusBadRequest)
		return
	}
	http.SetCookie(w, SignInCookie(user))
	http.Redirect(w, r, next, http.StatusSeeOther)
}

// signOut signs the browser out of the fake Slack, so the next sign-in shows
// the picker again, and goes back to the return URL.
func (s *Server) signOut(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: CookieName, Value: "", Path: "/", MaxAge: -1})
	next := r.URL.Query().Get("return")
	if u, err := url.Parse(next); err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		next = s.URL + "/"
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}
