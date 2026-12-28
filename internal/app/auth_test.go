package app_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/app"
	"github.com/devuo/opendx/internal/apptest"
	"github.com/devuo/opendx/internal/seed"
	"github.com/devuo/opendx/internal/slack"
)

// slackIdentity is the Slack account of a seeded Person.
func slackIdentity(p seed.FakePerson) apptest.SlackIdentity {
	return apptest.SlackIdentity{UserID: p.SlackUserID, TeamID: "T0000001", Name: p.Name, Email: p.Email, EmailVerified: true}
}

// activePerson returns a seeded Person: the dev Admin (the first seeded
// Person) when admin is true, or a Person who isn't an Admin.
func activePerson(t *testing.T, admin bool) seed.FakePerson {
	t.Helper()
	if admin {
		return seed.People[0]
	}
	return seed.People[1]
}

// deactivatedPerson is a seeded Person who deactivateInSlack is used on.
func deactivatedPerson(t *testing.T) seed.FakePerson {
	t.Helper()
	return seed.People[len(seed.People)-1]
}

// deactivateInSlack deactivates People in the in-memory Slack workspace and
// has the seeded Admin run "Sync now".
func deactivateInSlack(t *testing.T, h *apptest.Harness, people ...seed.FakePerson) {
	t.Helper()
	directory := make([]slack.Person, len(people))
	for i, p := range people {
		directory[i] = slack.Person{ID: p.SlackUserID, Name: p.Name, Email: p.Email, Deactivated: true}
	}
	h.Slack.SetPeople(directory)
	admin := h.Client()
	admin.LoginAs(activePerson(t, true).SlackUserID)
	if res := admin.PostForm("/admin/people/sync", nil); res.Status != http.StatusSeeOther {
		t.Fatalf("Sync now: status %d: %s", res.Status, res.Body)
	}
}

func signedInAs(t *testing.T, c *apptest.Client, p seed.FakePerson) bool {
	t.Helper()
	home := c.Get("/")
	return strings.Contains(home.Body, "Signed in as") && strings.Contains(home.Body, p.Name)
}

func withBootstrapAdmin(email string) apptest.Option {
	return apptest.WithConfig(func(c *app.Config) { c.BootstrapAdminEmail = email })
}

func TestSignedOutHomeLinksToSignInWithSlack(t *testing.T) {
	h := apptest.New(t)
	c := h.Client()
	if home := c.Get("/"); !strings.Contains(home.Body, `href="/login"`) {
		t.Fatalf("signed-out home page has no sign-in link:\n%s", home.Body)
	}
	login := c.Get("/login")
	if login.Status != http.StatusOK || !strings.Contains(login.Body, `href="/auth/slack"`) {
		t.Fatalf("GET /login: status %d, no Sign in with Slack link:\n%s", login.Status, login.Body)
	}
}

func TestSignInWithSlack(t *testing.T) {
	h := apptest.New(t)
	c := h.Client()
	who := activePerson(t, false)

	res := c.SignInWithSlack(slackIdentity(who))
	if res.Status != http.StatusSeeOther || res.Header.Get("Location") != "/" {
		t.Fatalf("callback: status %d, Location %q: %s", res.Status, res.Header.Get("Location"), res.Body)
	}
	if !signedInAs(t, c, who) {
		t.Fatalf("not signed in as %s after Sign in with Slack", who.Name)
	}
	if other := h.Client(); signedInAs(t, other, who) {
		t.Fatal("another browser is signed in too")
	}
}

func TestSignInWithSlackMatchesBySlackUserID(t *testing.T) {
	h := apptest.New(t)
	c := h.Client()
	who := activePerson(t, false)

	// Slack reports a different name and email than opendx has: the Slack user
	// ID decides who signs in.
	id := slackIdentity(who)
	id.Name, id.Email = "Someone Else", "someone.else@example.com"
	c.SignInWithSlack(id)
	if !signedInAs(t, c, who) {
		t.Fatalf("not signed in as the Person with Slack user ID %s", who.SlackUserID)
	}
}

func TestSignInWithSlackRefusesUnknownSlackUser(t *testing.T) {
	h := apptest.New(t)
	c := h.Client()
	res := c.SignInWithSlack(apptest.SlackIdentity{
		UserID: "UNOBODY01", TeamID: "T0000001", Name: "Stranger", Email: "stranger@example.com", EmailVerified: true,
	})
	if res.Status != http.StatusForbidden {
		t.Fatalf("callback for unknown Slack user: status %d, want 403", res.Status)
	}
	if home := c.Get("/"); strings.Contains(home.Body, "Signed in as") {
		t.Fatal("unknown Slack user is signed in")
	}
}

func TestSignInWithSlackRejectsForgedCallback(t *testing.T) {
	h := apptest.New(t)
	c := h.Client()
	// No sign-in was started in this browser, so the state can't match.
	res := c.Get("/auth/slack/callback?" + url.Values{"code": {"x"}, "state": {"forged"}}.Encode())
	if res.Status != http.StatusBadRequest {
		t.Fatalf("forged callback: status %d, want 400", res.Status)
	}

	// A started sign-in with a tampered state is rejected too.
	start := c.Get("/auth/slack")
	if start.Status != http.StatusFound && start.Status != http.StatusSeeOther {
		t.Fatalf("GET /auth/slack: status %d", start.Status)
	}
	res = c.Get("/auth/slack/callback?" + url.Values{"code": {"x"}, "state": {"forged"}}.Encode())
	if res.Status != http.StatusBadRequest {
		t.Fatalf("callback with wrong state: status %d, want 400", res.Status)
	}
}

func TestSignInWithSlackRejectsIDTokenWithWrongNonce(t *testing.T) {
	h := apptest.New(t)
	h.SlackOIDC.IssueWrongNonce()
	c := h.Client()
	who := activePerson(t, false)
	if res := c.SignInWithSlack(slackIdentity(who)); res.Status != http.StatusBadRequest {
		t.Fatalf("callback with a replayed ID token: status %d, want 400", res.Status)
	}
	if signedInAs(t, c, who) {
		t.Fatal("signed in with a replayed ID token")
	}
}

func TestSignInWithSlackNotConfigured(t *testing.T) {
	h := apptest.New(t, apptest.WithConfig(func(c *app.Config) { c.SlackClientID, c.SlackClientSecret = "", "" }))
	c := h.Client()
	if res := c.Get("/auth/slack"); res.Status != http.StatusServiceUnavailable {
		t.Fatalf("GET /auth/slack without Slack config: status %d, want 503", res.Status)
	}
	if login := c.Get("/login"); strings.Contains(login.Body, `href="/auth/slack"`) {
		t.Fatal("login page offers Sign in with Slack when it isn't configured")
	}
}

func TestBootstrapAdminBecomesAdminOnFirstSignIn(t *testing.T) {
	// A fresh deployment: no People yet, only the bootstrap Admin email.
	h := apptest.New(t, apptest.WithoutSeed(), withBootstrapAdmin("Founder@Example.com"))
	c := h.Client()
	founder := apptest.SlackIdentity{UserID: "UFOUNDER1", TeamID: "T0000001", Name: "Fran Founder", Email: "founder@example.com", EmailVerified: true}

	res := c.SignInWithSlack(founder)
	if res.Status != http.StatusSeeOther {
		t.Fatalf("bootstrap Admin sign-in: status %d: %s", res.Status, res.Body)
	}
	if home := c.Get("/"); !strings.Contains(home.Body, "Fran Founder") {
		t.Fatalf("bootstrap Admin isn't signed in:\n%s", home.Body)
	}
	if res := c.Get("/admin/people"); res.Status != http.StatusOK || !strings.Contains(res.Body, "Fran Founder") {
		t.Fatalf("bootstrap Admin can't open People admin: status %d", res.Status)
	}
}

func TestBootstrapAdminStopsWhenAnAdminExists(t *testing.T) {
	who := activePerson(t, false)
	h := apptest.New(t, withBootstrapAdmin(who.Email))
	c := h.Client()
	if res := c.SignInWithSlack(slackIdentity(who)); res.Status != http.StatusSeeOther || c.Get("/admin/people").Status != http.StatusForbidden {
		t.Fatal("existing Person unexpectedly promoted")
	}
	other := slackIdentity(who)
	other.UserID = "UOTHER"
	if res := h.Client().SignInWithSlack(other); res.Status != http.StatusForbidden {
		t.Fatal("unexpected second bootstrap identity")
	}
	h.Slack.SetPeople([]slack.Person{{ID: who.SlackUserID, Name: who.Name, Email: who.Email}})
	if res := admin(t, h).PostForm("/admin/people/sync", nil); res.Status != http.StatusSeeOther || c.Get("/admin/people").Status != http.StatusForbidden {
		t.Fatal("sync granted a second bootstrap")
	}
}

func TestLastActiveAdminRecovery(t *testing.T) {
	who := activePerson(t, false)
	h := apptest.New(t, withBootstrapAdmin(who.Email), apptest.WithConfig(func(c *app.Config) { c.RecoveryAdminID = who.SlackUserID }))
	c := h.Client()
	if res := c.SignInWithSlack(slackIdentity(who)); res.Status != http.StatusSeeOther || c.Get("/admin/people").Status != http.StatusForbidden {
		t.Fatal("recovery while an active Admin exists")
	}
	// An hourly sync sees the last Admin leave and the replacement remains
	// enrolled. Neither bootstrap nor recovery may grant Admin at sync time.
	old := activePerson(t, true)
	h.Slack.SetPeople([]slack.Person{
		{ID: old.SlackUserID, Name: old.Name, Email: old.Email, Deactivated: true},
		{ID: who.SlackUserID, Name: "New directory name", Email: who.Email},
	})
	h.Clock.Advance(time.Hour)
	waitForPage(t, h.Client(), "/dev/login", "New directory name")
	if c.Get("/admin/people").Status != http.StatusForbidden {
		t.Fatal("directory sync granted recovery access")
	}
	bad := slackIdentity(who)
	bad.EmailVerified = false
	if res := c.SignInWithSlack(bad); res.Status != http.StatusSeeOther || c.Get("/admin/people").Status != http.StatusForbidden {
		t.Fatal("recovery without verified email")
	}
	wrong := slackIdentity(who)
	wrong.Email = "other@example.org"
	if res := c.SignInWithSlack(wrong); res.Status != http.StatusSeeOther || c.Get("/admin/people").Status != http.StatusForbidden {
		t.Fatal("recovery without matching email")
	}
	if res := c.SignInWithSlack(slackIdentity(who)); res.Status != http.StatusSeeOther || c.Get("/admin/people").Status != http.StatusOK {
		t.Fatal("verified recovery failed")
	}
	if row, ok := findAudit(auditLog(t, c), "Recover Admin", "New directory name"); !ok || !strings.Contains(row.who, who.SlackUserID) {
		t.Fatalf("missing recovery audit entry: %+v", row)
	}
}

func TestLastActiveAdminLossDoesNotReopenBootstrap(t *testing.T) {
	who := activePerson(t, false)
	h := apptest.New(t, withBootstrapAdmin(who.Email))
	deactivateInSlack(t, h, activePerson(t, true))
	c := h.Client()
	if res := c.SignInWithSlack(slackIdentity(who)); res.Status != http.StatusSeeOther || c.Get("/admin/people").Status != http.StatusForbidden {
		t.Fatal("bootstrap repeated after deactivation")
	}
}

func TestBootstrapAdminNeedsVerifiedEmail(t *testing.T) {
	h := apptest.New(t, apptest.WithoutSeed(), withBootstrapAdmin("founder@example.com"))
	c := h.Client()
	res := c.SignInWithSlack(apptest.SlackIdentity{UserID: "UFOUNDER1", TeamID: "T0000001", Name: "Fran Founder", Email: "founder@example.com", EmailVerified: false})
	if res.Status != http.StatusForbidden {
		t.Fatalf("unverified bootstrap email: status %d, want 403", res.Status)
	}
}

func TestAdminGrantsAndRemovesAdmin(t *testing.T) {
	h := apptest.New(t)
	admin := h.Client()
	admin.LoginAs(activePerson(t, true).SlackUserID)
	other := activePerson(t, false)
	c := h.Client()
	c.LoginAs(other.SlackUserID)

	list := admin.Get("/admin/people")
	if list.Status != http.StatusOK {
		t.Fatalf("GET /admin/people as Admin: status %d", list.Status)
	}
	if !strings.Contains(list.Body, other.Name) || !strings.Contains(list.Body, "/admin/people/"+other.SlackUserID+"/admin") {
		t.Fatalf("People admin doesn't list %s with an Admin toggle:\n%s", other.Name, list.Body)
	}
	if res := c.Get("/admin/people"); res.Status != http.StatusForbidden {
		t.Fatalf("before grant: status %d, want 403", res.Status)
	}

	if res := admin.PostForm("/admin/people/"+other.SlackUserID+"/admin", url.Values{"admin": {"true"}}); res.Status != http.StatusSeeOther {
		t.Fatalf("grant Admin: status %d: %s", res.Status, res.Body)
	}
	if res := c.Get("/admin/people"); res.Status != http.StatusOK {
		t.Fatalf("after grant: status %d, want 200", res.Status)
	}
	if !adminNavShown(t, c.Get("/").Body) {
		t.Fatal("a new Admin has no Manage group in the navigation")
	}

	if res := admin.PostForm("/admin/people/"+other.SlackUserID+"/admin", url.Values{"admin": {"false"}}); res.Status != http.StatusSeeOther {
		t.Fatalf("remove Admin: status %d: %s", res.Status, res.Body)
	}
	if res := c.Get("/admin/people"); res.Status != http.StatusForbidden {
		t.Fatalf("after removal: status %d, want 403", res.Status)
	}
	if adminNavShown(t, c.Get("/").Body) {
		t.Fatal("the navigation still has the Manage group after removal")
	}
}

func TestNonAdminIsRefusedOnManagementRoutes(t *testing.T) {
	h := apptest.New(t)
	who := activePerson(t, false)
	target := seed.People[len(seed.People)-2]
	c := h.Client()
	c.LoginAs(who.SlackUserID)

	if res := c.Get("/admin/people"); res.Status != http.StatusForbidden {
		t.Errorf("GET /admin/people: status %d, want 403", res.Status)
	}
	for _, id := range []string{who.SlackUserID, target.SlackUserID} {
		if res := c.PostForm("/admin/people/"+id+"/admin", url.Values{"admin": {"true"}}); res.Status != http.StatusForbidden {
			t.Errorf("POST grant Admin to %s: status %d, want 403", id, res.Status)
		}
	}
	if res := c.Get("/admin/people"); res.Status != http.StatusForbidden {
		t.Errorf("non-Admin made themselves Admin: status %d", res.Status)
	}
	if home := c.Get("/"); adminNavShown(t, home.Body) || strings.Contains(home.Body, `href="/admin/people"`) {
		t.Error("a non-Admin's navigation links to People admin")
	}
}

func TestSignedOutManagementRoutesAreRefused(t *testing.T) {
	h := apptest.New(t)
	c := h.Client()
	res := c.Get("/admin/people")
	if res.Status != http.StatusForbidden || !strings.Contains(res.Body, `href="/login"`) {
		t.Fatalf("signed-out GET /admin/people: status %d, want 403 with a sign-in link", res.Status)
	}
	res = c.PostForm("/admin/people/"+seed.People[1].SlackUserID+"/admin", url.Values{"admin": {"true"}})
	if res.Status != http.StatusForbidden {
		t.Fatalf("signed-out POST: status %d, want 403", res.Status)
	}
}

func TestLastAdminCantBeRemoved(t *testing.T) {
	h := apptest.New(t)
	me := activePerson(t, true)
	admin := h.Client()
	admin.LoginAs(me.SlackUserID)
	if res := admin.PostForm("/admin/people/"+me.SlackUserID+"/admin", url.Values{"admin": {"false"}}); res.Status != http.StatusConflict || !strings.Contains(res.Body, `id="brand-header"`) || !strings.Contains(res.Body, `href="/admin/people"`) {
		t.Fatalf("removing the last Admin: expected a branded 409 with a link to People, got status %d", res.Status)
	}
	if res := admin.Get("/admin/people"); res.Status != http.StatusOK {
		t.Fatalf("last Admin lost access: status %d", res.Status)
	}
}

func TestAdminFlagForUnknownPerson(t *testing.T) {
	h := apptest.New(t)
	admin := h.Client()
	admin.LoginAs(activePerson(t, true).SlackUserID)
	if res := admin.PostForm("/admin/people/UNOBODY01/admin", url.Values{"admin": {"true"}}); res.Status != http.StatusNotFound {
		t.Fatalf("status %d, want 404", res.Status)
	}
	if res := admin.PostForm("/admin/people/"+seed.People[1].SlackUserID+"/admin", url.Values{"admin": {"maybe"}}); res.Status != http.StatusBadRequest {
		t.Fatalf("bad admin value: status %d, want 400", res.Status)
	}
}

func TestDeactivatedPersonCantSignIn(t *testing.T) {
	h := apptest.New(t)
	gone := deactivatedPerson(t)
	deactivateInSlack(t, h, gone)

	c := h.Client()
	if res := c.SignInWithSlack(slackIdentity(gone)); res.Status != http.StatusForbidden {
		t.Fatalf("Slack sign-in of deactivated Person: status %d, want 403", res.Status)
	}
	if signedInAs(t, c, gone) {
		t.Fatal("deactivated Person is signed in")
	}

	dev := h.Client()
	if res := dev.PostForm("/dev/login", url.Values{"slack_user_id": {gone.SlackUserID}}); res.Status != http.StatusBadRequest {
		t.Fatalf("dev login of deactivated Person: status %d, want 400", res.Status)
	}
	if signedInAs(t, dev, gone) {
		t.Fatal("deactivated Person is signed in through the dev login")
	}
	if res := dev.Get("/dev/login"); strings.Contains(res.Body, gone.SlackUserID) {
		t.Fatal("dev login offers a deactivated Person")
	}
}

func TestDeactivatedBootstrapAdminCantSignIn(t *testing.T) {
	gone := deactivatedPerson(t)
	h := apptest.New(t, withBootstrapAdmin(gone.Email))
	deactivateInSlack(t, h, gone)
	if res := h.Client().SignInWithSlack(slackIdentity(gone)); res.Status != http.StatusForbidden {
		t.Fatalf("status %d, want 403", res.Status)
	}
}

func TestDeactivationEndsExistingSessions(t *testing.T) {
	h := apptest.New(t)
	who := activePerson(t, false)
	admin := activePerson(t, true)

	c := h.Client()
	c.SignInWithSlack(slackIdentity(who))
	a := h.Client()
	a.SignInWithSlack(slackIdentity(admin))
	// Keep a second Admin so the first can be deactivated.
	a.PostForm("/admin/people/"+seed.People[2].SlackUserID+"/admin", url.Values{"admin": {"true"}})
	if !signedInAs(t, c, who) || a.Get("/admin/people").Status != http.StatusOK {
		t.Fatal("setup: not signed in")
	}

	deactivateInSlack(t, h, who, admin)

	if signedInAs(t, c, who) {
		t.Fatal("deactivated Person's session still works")
	}
	if res := a.Get("/admin/people"); res.Status != http.StatusForbidden {
		t.Fatalf("deactivated Admin's session: GET status %d, want 403", res.Status)
	}
	if res := a.PostForm("/admin/people/"+seed.People[3].SlackUserID+"/admin", url.Values{"admin": {"true"}}); res.Status != http.StatusForbidden {
		t.Fatalf("deactivated Admin's session: POST status %d, want 403", res.Status)
	}
}

func TestReactivatedPersonCanSignInAgain(t *testing.T) {
	h := apptest.New(t)
	who := deactivatedPerson(t)
	deactivateInSlack(t, h, who)
	h.Slack.SetPeople([]slack.Person{{ID: who.SlackUserID, Name: who.Name, Email: who.Email}})
	admin := h.Client()
	admin.LoginAs(activePerson(t, true).SlackUserID)
	admin.PostForm("/admin/people/sync", nil)

	c := h.Client()
	if res := c.SignInWithSlack(slackIdentity(who)); res.Status != http.StatusSeeOther {
		t.Fatalf("reactivated Person's sign-in: status %d", res.Status)
	}
	if !signedInAs(t, c, who) {
		t.Fatal("reactivated Person isn't signed in")
	}
}

func TestSlackSignInReturnsToDeliveredLink(t *testing.T) {
	h := apptest.New(t)
	who := slackIdentity(activePerson(t, false))
	for _, path := range []string{"/survey/42", "/results/17"} {
		c := h.Client()
		res := c.Get(path)
		query := "?next=" + url.QueryEscape(path)
		if res.Status != http.StatusSeeOther || res.Header.Get("Location") != "/login"+query {
			t.Fatalf("GET %s: %d Location %q", path, res.Status, res.Header.Get("Location"))
		}
		login := c.Get(res.Header.Get("Location"))
		destination := "the survey"
		if strings.HasPrefix(path, "/results/") {
			destination = "Snapshot results"
		}
		if !strings.Contains(login.Body, "After sign-in") || !strings.Contains(login.Body, destination) {
			t.Errorf("missing destination guidance for %s", path)
		}
		start := "/auth/slack" + query
		if !strings.Contains(login.Body, `href="`+start+`"`) {
			t.Fatalf("missing Slack link %q in %s", start, login.Body)
		}
		if callback := c.SignInWithSlackAt(who, start); callback.Status != http.StatusSeeOther || callback.Header.Get("Location") != path {
			t.Fatalf("callback: %d Location %q, want %q", callback.Status, callback.Header.Get("Location"), path)
		}
	}
}

func TestSlackSignInIgnoresOtherDestinations(t *testing.T) {
	h := apptest.New(t)
	who := slackIdentity(activePerson(t, false))
	for _, next := range []string{"https://example.org", "//example.org", "/admin/people", "/survey/0", "/survey/1/finish", "/results/42?filter=x", "/results/1|extra"} {
		if login := h.Client().Get("/login?next=" + url.QueryEscape(next)); strings.Contains(login.Body, "After sign-in") || !strings.Contains(login.Body, `href="/auth/slack"`) {
			t.Errorf("unexpected destination on sign-in page for %q", next)
		}
		res := h.Client().SignInWithSlackAt(who, "/auth/slack?next="+url.QueryEscape(next))
		if res.Status != http.StatusSeeOther || res.Header.Get("Location") != "/" {
			t.Errorf("next %q: %d Location %q, want home", next, res.Status, res.Header.Get("Location"))
		}
	}
}

func TestSlackSignInCookiesOnSelfHostedHTTPS(t *testing.T) {
	h := apptest.New(t, apptest.WithHTTPS(), apptest.WithConfig(func(c *app.Config) { c.DevLogin = false }))
	c := h.Client()
	checkCookies := func(res *apptest.Response, want ...string) {
		t.Helper()
		cookies := (&http.Response{Header: res.Header}).Cookies()
		if len(cookies) != len(want) {
			t.Fatalf("got %d cookies, want %d", len(cookies), len(want))
		}
		for i, cookie := range cookies {
			if cookie.Name != want[i] || !cookie.Secure || !cookie.HttpOnly {
				t.Errorf("cookie %q: Secure=%t HttpOnly=%t, want secure HTTP-only %q", cookie.Name, cookie.Secure, cookie.HttpOnly, want[i])
			}
		}
	}
	start := c.Get("/auth/slack")
	checkCookies(start, "opendx_slack_auth")
	location, err := url.Parse(start.Header.Get("Location"))
	if err != nil || location.Query().Get("redirect_uri") != h.URL+"/auth/slack/callback" {
		t.Fatal("expected HTTPS callback on the configured origin")
	}
	who := activePerson(t, false)
	callback := c.SignInWithSlackAt(slackIdentity(who), "/auth/slack?next=/survey/42")
	if callback.Status != http.StatusSeeOther || callback.Header.Get("Location") != "/survey/42" {
		t.Fatalf("unexpected callback status or destination: %d", callback.Status)
	}
	checkCookies(callback, "opendx_slack_auth", "opendx_session", "opendx_landing")
	if !signedInAs(t, c, who) {
		t.Fatal("session missing after HTTPS login")
	}
}

func TestProductionSignInMatchesBotWorkspace(t *testing.T) {
	who := activePerson(t, false)
	h := apptest.New(t, apptest.WithoutSeed(), apptest.WithHTTPS(), withBootstrapAdmin(who.Email), apptest.WithConfig(func(c *app.Config) { c.DevLogin = false; c.SlackBotToken = "xoxb-fake-bot-token" }))
	for _, team := range []string{"", "TOTHER", "T0000001", "TOTHER"} {
		id := slackIdentity(who)
		id.TeamID = team
		c := h.Client()
		res := c.SignInWithSlack(id)
		if team == "T0000001" {
			if res.Status != http.StatusSeeOther || c.Get("/admin/people").Status != http.StatusOK {
				t.Fatalf("expected valid bootstrap login: %d", res.Status)
			}
		} else if res.Status != http.StatusForbidden || signedInAs(t, c, who) {
			t.Fatalf("accepted team %q: %d", team, res.Status)
		}
	}
}

func TestReactivationRequiresFreshSessionAndMCPConsent(t *testing.T) {
	h := apptest.New(t)
	who := activePerson(t, false)
	a := admin(t, h)
	for i := 0; i < 2; i++ {
		c := h.Client()
		c.SignInWithSlack(slackIdentity(who))
		token, err := h.MCPAccessToken(slackIdentity(who))
		if err != nil || !signedInAs(t, c, who) || connectWithToken(h, token) != nil {
			t.Fatalf("fresh authorization failed: %v", err)
		}
		deactivateInSlack(t, h, who)
		h.Slack.SetPeople([]slack.Person{{ID: who.SlackUserID, Name: who.Name, Email: who.Email}})
		if res := a.PostForm("/admin/people/sync", nil); res.Status != http.StatusSeeOther {
			t.Fatal(res.Status)
		}
		if signedInAs(t, c, who) {
			t.Error("old browser session resumed after reactivation")
		}
		if connectWithToken(h, token) == nil {
			t.Error("old MCP token resumed after reactivation")
		}
	}
}
