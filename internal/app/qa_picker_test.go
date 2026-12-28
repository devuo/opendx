//go:build slackqa

package app_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/devuo/opendx/internal/slacksim"
)

func TestQAPickerBoundary(t *testing.T) {
	const base = "https://127.0.0.1:12345"
	h := qaPicker(http.NotFoundHandler(), base, []string{"U1", "U2", "U3"})
	for _, tc := range []struct {
		method, path, origin, user string
		status                     int
	}{
		{"GET", "/qa", "", "", 200},
		{"GET", "/qa?user=U4", "", "", 200},
		{"GET", "/other", "", "", 404},
		{"POST", "/qa", "https://example.org", "1", 403},
		{"POST", "/qa", "", "1", 403},
		{"POST", "/qa", base, "U4", 400},
		{"POST", "/qa", base, "4", 400},
		{"POST", "/qa", base, "1", 303},
	} {
		req := httptest.NewRequest(tc.method, base+tc.path, strings.NewReader(url.Values{"identity": {tc.user}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", tc.origin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Errorf("%+v: status %d", tc, w.Code)
		}
		if tc.status != 303 && len(w.Result().Cookies()) != 0 {
			t.Fatal("unexpected session change")
		}
		if tc.status == 303 && (w.Header().Get("Location") != "/auth/slack" || len(w.Result().Cookies()) != 1 || w.Result().Cookies()[0].Value != "U1") {
			t.Fatal("wrong local identity")
		}
		if tc.status == 200 && strings.Count(w.Body.String(), "<button") != 3 {
			t.Fatal("expected exactly three choices")
		}
	}
}

// qaPicker exists only in this test binary. The cookie selects a local
// slacksim identity. opendx still performs its complete OIDC callback.
func qaPicker(next http.Handler, base string, ids []string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/qa" {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'")
		if r.TLS == nil || "https://"+r.Host != base || len(ids) != 3 {
			w.WriteHeader(403)
			return
		}
		switch r.Method {
		case "GET":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			io.WriteString(w, `<!doctype html><html lang="en"><meta name="viewport" content="width=device-width, initial-scale=1"><title>OpenDX QA · Identity</title>
<style>body{background:#f5f6fb;color:#17233c;font:16px/1.5 system-ui;margin:12vh auto;padding:1rem;max-width:28rem}main{background:white;border:1px solid #dfe3ef;border-radius:20px;padding:2rem}b{color:#5145ca}h1{font-size:1.55rem}button{border:1px solid #bcc4de;background:white;border-radius:10px;padding:1rem;width:100%;margin-top:.6rem;font:bold 1rem system-ui;cursor:pointer;color:#342b95}button:hover,button:focus-visible{background:#ecebff}</style>
<main><b>OpenDX / QA</b><h1>Choose a test identity</h1><p>Simulated sign-in. OPENDX1 is the test Admin. Switching replaces the current OpenDX session.</p><form method="post" action="/qa"><button name="identity" value="1">OPENDX1</button><button name="identity" value="2">OPENDX2</button><button name="identity" value="3">OPENDX3</button></form></main></html>`)
		case "POST":
			if r.Header.Get("Origin") != base {
				w.WriteHeader(403)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 128)
			if r.ParseForm() != nil || len(r.PostForm["identity"]) != 1 {
				w.WriteHeader(400)
				return
			}
			i := slices.Index([]string{"1", "2", "3"}, r.PostForm.Get("identity"))
			if i < 0 {
				w.WriteHeader(400)
				return
			}
			c := slacksim.SignInCookie(ids[i])
			c.Path = "/openid/connect/authorize"
			c.HttpOnly = true
			c.SameSite = http.SameSiteLaxMode
			c.MaxAge = 30
			http.SetCookie(w, c)
			http.Redirect(w, r, "/auth/slack", http.StatusSeeOther)
		default:
			w.WriteHeader(405)
		}
	})
}
