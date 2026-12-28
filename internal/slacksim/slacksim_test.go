package slacksim_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/devuo/opendx/internal/clock"
	"github.com/devuo/opendx/internal/slack"
	"github.com/devuo/opendx/internal/slacksim"
)

func start(t *testing.T) (*slacksim.Server, *clock.Fake) {
	t.Helper()
	c := clock.NewFake(time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC))
	s := slacksim.New(c)
	if err := s.Start("127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, c
}

func workspace(n int) []slack.Person {
	people := make([]slack.Person, n)
	for i := range people {
		people[i] = slack.Person{
			ID: fmt.Sprintf("U%07d", i+1), Name: fmt.Sprintf("Person %d", i+1),
			Email: fmt.Sprintf("p%d@example.com", i+1), Timezone: "Europe/Lisbon",
		}
	}
	people[n-1].Deactivated = true
	return people
}

// The real Web API client talks to the loopback fake: it pages through the
// directory, opens a DM and posts a message with a link button, and every
// request is captured.
func TestWebAPIClientAgainstLoopbackFake(t *testing.T) {
	s, _ := start(t)
	people := workspace(20)
	s.SetPeople(people)
	api := slack.NewWebAPI(s.APIURL(), s.Token, slack.NewMetrics(prometheus.NewRegistry()))
	ctx := context.Background()

	got, err := api.ListPeople(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(people) {
		t.Fatalf("listed %d People, want %d", len(got), len(people))
	}
	for i := range people {
		if got[i] != people[i] {
			t.Errorf("Person %d = %+v, want %+v", i, got[i], people[i])
		}
	}
	listCalls := 0
	for _, r := range s.Requests() {
		if r.Method == "users.list" {
			listCalls++
		}
	}
	if listCalls < 2 {
		t.Errorf("users.list called %d times, want the directory paged", listCalls)
	}

	channel, err := api.OpenDM(ctx, people[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	err = api.PostMessage(ctx, channel, slack.Message{
		Title: "Welcome", Context: "Due Friday", Text: "The Snapshot has begun.", SenderName: "Person 2",
		Action: &slack.LinkButton{Label: "Take survey", URL: "http://localhost:8080/survey/1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	messages := s.Messages()
	if len(messages) != 1 {
		t.Fatalf("got %d delivered messages, want 1", len(messages))
	}
	m := messages[0]
	if m.Title != "Welcome" || m.Context != "Due Friday" || m.Recipient != people[0].ID || m.Text != "The Snapshot has begun." || m.SenderName != "Person 2" ||
		m.ButtonLabel != "Take survey" || m.ButtonURL != "http://localhost:8080/survey/1" {
		t.Errorf("unexpected delivered message: %+v", m)
	}

	bad := slack.NewWebAPI(s.APIURL(), "xoxb-wrong", slack.NewMetrics(prometheus.NewRegistry()))
	if _, err := bad.OpenDM(ctx, people[0].ID); err == nil || !strings.Contains(err.Error(), "invalid_auth") {
		t.Errorf("wrong token: %v", err)
	}
}

func TestRateLimitedPostIsCapturedAndThenAccepted(t *testing.T) {
	s, clk := start(t)
	s.SetPeople(workspace(3))
	api := slack.NewWebAPIWithClock(s.APIURL(), s.Token, slack.NewMetrics(prometheus.NewRegistry()), clk)
	ctx := context.Background()
	s.RateLimit(1)
	if s.RateLimited() != 1 {
		t.Fatalf("pending rate limits = %d, want 1", s.RateLimited())
	}
	channel, err := api.OpenDM(ctx, "U0000001")
	if err != nil {
		t.Fatal(err)
	}
	message := slack.Message{Text: "hello"}
	if err := api.PostMessage(ctx, channel, message); !errors.Is(err, slack.ErrRateLimited) {
		t.Fatalf("first post: %v, want rate limited", err)
	}
	if err := api.PostMessage(ctx, channel, message); !errors.Is(err, slack.ErrRateLimited) {
		t.Fatalf("immediate retry: %v, want local rate limit", err)
	}
	clk.Advance(slacksim.RetryAfterSeconds * time.Second)
	if err := api.PostMessage(ctx, channel, message); err != nil {
		t.Fatalf("retried post: %v", err)
	}
	var statuses []int
	for _, r := range s.Requests() {
		if r.Method == "chat.postMessage" {
			statuses = append(statuses, r.Status)
			if r.Status == http.StatusTooManyRequests && r.RetryAfter == "" {
				t.Error("429 without Retry-After")
			}
		}
	}
	if fmt.Sprint(statuses) != "[429 200]" {
		t.Errorf("chat.postMessage statuses = %v, want [429 200]", statuses)
	}
	if len(s.Messages()) != 1 || s.RateLimited() != 0 {
		t.Errorf("delivered %d messages with %d rate limits left", len(s.Messages()), s.RateLimited())
	}
}

// A real browser has no cookie saying who is signed in to Slack, so the
// authorize page lets it choose one of the workspace's active People.
func TestAuthorizeLetsABrowserChooseWhoIsSignedIn(t *testing.T) {
	s, _ := start(t)
	s.SetPeople(workspace(3))
	jar, _ := cookiejar.New(nil)
	browser := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	authorize := s.URL + "/openid/connect/authorize?" + url.Values{
		"response_type": {"code"}, "client_id": {s.ClientID}, "scope": {slacksim.RequiredScope},
		"redirect_uri": {"http://localhost:8080/auth/slack/callback"}, "state": {"st"}, "nonce": {"n"},
	}.Encode()

	res, body := get(t, browser, authorize)
	if res.StatusCode != http.StatusOK || !strings.Contains(body, "Person 1") || !strings.Contains(body, "Person 2") ||
		strings.Contains(body, "Person 3") {
		t.Fatalf("picker: %d %s", res.StatusCode, body)
	}
	res, err := browser.PostForm(s.URL+"/openid/connect/choose", url.Values{"user": {"U0000002"}, "continue": {authorize}})
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != authorize {
		t.Fatalf("choose: %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	res, _ = get(t, browser, authorize)
	location, _ := url.Parse(res.Header.Get("Location"))
	if res.StatusCode != http.StatusFound || location.Host != "localhost:8080" || location.Query().Get("code") == "" ||
		location.Query().Get("state") != "st" {
		t.Fatalf("authorize after choosing: %d %s", res.StatusCode, location)
	}

	res, _ = get(t, browser, s.URL+"/signout?return="+url.QueryEscape("http://localhost:8080/"))
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "http://localhost:8080/" {
		t.Fatalf("sign out: %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	if res, body := get(t, browser, authorize); res.StatusCode != http.StatusOK || !strings.Contains(body, "Person 1") {
		t.Fatalf("picker after sign out: %d", res.StatusCode)
	}
}

func get(t *testing.T, c *http.Client, u string) (*http.Response, string) {
	t.Helper()
	res, err := c.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, string(b)
}
