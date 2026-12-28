package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/devuo/opendx/internal/ent"
)

const (
	sessionCookie   = "opendx_session"
	sessionLifetime = 30 * 24 * time.Hour
)

// signer seals cookie values with HMAC-SHA256 and an expiry, so the browser
// can carry them but not change them.
type signer struct {
	secret []byte
	now    func() time.Time
}

// seal returns fields joined with "|" plus the expiry, encoded and signed.
// Fields must not contain "|".
func (s signer) seal(exp time.Time, fields ...string) string {
	payload := strings.Join(append(fields, strconv.FormatInt(exp.Unix(), 10)), "|")
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + s.sign(payload)
}

// open returns the fields of a value made by seal, or false if the value was
// changed or has expired.
func (s signer) open(value string) ([]string, bool) {
	enc, sig, ok := strings.Cut(value, ".")
	if !ok {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil {
		return nil, false
	}
	payload := string(raw)
	if !hmac.Equal([]byte(sig), []byte(s.sign(payload))) {
		return nil, false
	}
	fields := strings.Split(payload, "|")
	exp, err := strconv.ParseInt(fields[len(fields)-1], 10, 64)
	if err != nil || !s.now().Before(time.Unix(exp, 0)) {
		return nil, false
	}
	return fields[:len(fields)-1], true
}

func (s signer) sign(payload string) string {
	m := hmac.New(sha256.New, s.secret)
	m.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// sessions issues and reads signed session cookies. A cookie holds the
// Person's Slack user ID and an expiry.
type sessions struct {
	signer
	secure bool
}

// An old grant must not work after the same Slack ID becomes active again.
func activation(p *ent.Person) string {
	if p.ReactivatedAt == nil {
		return "initial"
	}
	return p.ReactivatedAt.UTC().Format(time.RFC3339Nano)
}

func (s *sessions) set(w http.ResponseWriter, p *ent.Person) {
	exp := s.now().Add(sessionLifetime)
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    s.seal(exp, "session", p.SlackUserID, activation(p)),
		Path:     "/",
		Expires:  exp,
		HttpOnly: true,
		Secure:   s.secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *sessions) clear(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   s.secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// get validates the signed cookie. The caller also checks the current activation.
func (s *sessions) get(r *http.Request) (id, version string) {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return "", ""
	}
	fields, ok := s.open(c.Value)
	if !ok || len(fields) != 3 || fields[0] != "session" {
		return "", ""
	}
	return fields[1], fields[2]
}
