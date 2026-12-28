package sim_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/seed"
	"github.com/devuo/opendx/internal/sim"
	"github.com/devuo/opendx/internal/slacksim"
)

func start(t *testing.T, dir string) *sim.Sim {
	t.Helper()
	s, err := sim.Start(sim.Config{
		Dir: dir, Addr: "localhost:0", ConsoleAddr: "localhost:0", SlackAddr: "localhost:0", LogOutput: io.Discard,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

type browser struct {
	t    *testing.T
	http *http.Client
}

func newBrowser(t *testing.T) *browser {
	jar, _ := cookiejar.New(nil)
	return &browser{t: t, http: &http.Client{Jar: jar}}
}

func (b *browser) get(u string) (int, string, *url.URL) {
	b.t.Helper()
	res, err := b.http.Get(u)
	if err != nil {
		b.t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(body), res.Request.URL
}

func (b *browser) post(u string, form url.Values) (int, string) {
	b.t.Helper()
	res, err := b.http.PostForm(u, form)
	if err != nil {
		b.t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(body)
}

func state(t *testing.T, s *sim.Sim) sim.State {
	t.Helper()
	status, body, _ := newBrowser(t).get(s.ConsoleURL + "/api/state")
	if status != http.StatusOK {
		t.Fatalf("state: %d %s", status, body)
	}
	var st sim.State
	if err := json.Unmarshal([]byte(body), &st); err != nil {
		t.Fatal(err)
	}
	return st
}

// console posts one of the console's forms, the way its buttons do.
func console(t *testing.T, s *sim.Sim, path string, form url.Values) string {
	t.Helper()
	status, body := newBrowser(t).post(s.ConsoleURL+path, form)
	if status != http.StatusOK {
		t.Fatalf("POST %s: %d %s", path, status, body)
	}
	return body
}

// page gets one of the console's pages.
func page(t *testing.T, s *sim.Sim, path string) string {
	t.Helper()
	status, body, _ := newBrowser(t).get(s.ConsoleURL + path)
	if status != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, status, body)
	}
	return body
}

func milestone(t *testing.T, st sim.State, name string) sim.Milestone {
	t.Helper()
	for _, m := range st.Milestones {
		if m.Name == name {
			return m
		}
	}
	t.Fatalf("no %q milestone in %+v", name, st.Milestones)
	return sim.Milestone{}
}

func hasMilestone(st sim.State, name string) bool {
	for _, m := range st.Milestones {
		if m.Name == name {
			return true
		}
	}
	return false
}

func respondents() int {
	n := 0
	for _, p := range seed.People {
		if p.Team != "" {
			n++
		}
	}
	return n
}

func TestResetAndAdvanceThroughSnapshotMilestones(t *testing.T) {
	s := start(t, t.TempDir())
	console(t, s, "/reset", url.Values{"fixture": {"kickoff"}})
	st := state(t, s)
	if st.Fixture != "kickoff" || !st.Now.Equal(time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC)) || st.Snapshot != "Draft" {
		t.Fatalf("after reset: %+v", st)
	}
	send := milestone(t, st, sim.MilestoneSendDate)
	if !send.At.Equal(time.Date(2027, 1, 11, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("send date milestone at %s", send.At)
	}
	// The Draft's only delivery day is today (a week before the send date),
	// and today's delivery time has come, so there is nothing to step to.
	if hasMilestone(st, sim.MilestoneDelivery) {
		t.Fatalf("Draft offers a delivery time with nothing to deliver: %+v", st.Milestones)
	}
	if len(st.Messages) != 0 {
		t.Fatalf("messages before kickoff: %+v", st.Messages)
	}

	console(t, s, "/advance", url.Values{"to": {send.At.Format(time.RFC3339)}})
	st = state(t, s)
	if !st.Now.Equal(send.At) || st.Snapshot != "Open" || hasMilestone(st, sim.MilestoneSendDate) {
		t.Fatalf("after send date: %+v", st)
	}
	// Advancing waits for the scheduler, so kickoff has already gone out.
	kickoffs := 0
	for _, m := range st.Messages {
		if m.ButtonLabel == "Take survey" && strings.HasPrefix(m.ButtonURL, s.URL+"/survey/") {
			kickoffs++
		}
	}
	if kickoffs != respondents() {
		t.Fatalf("got %d kickoff DMs, want %d: %+v", kickoffs, respondents(), st.Messages)
	}
	methods := map[string]int{}
	for _, r := range st.Requests {
		methods[r.Method]++
	}
	if methods["conversations.open"] < respondents() || methods["chat.postMessage"] < respondents() {
		t.Fatalf("captured requests: %v", methods)
	}

	closeAt := milestone(t, st, sim.MilestoneDeadlinePassed)
	if !closeAt.At.Equal(time.Date(2027, 1, 16, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("deadline milestone at %s", closeAt.At)
	}
	console(t, s, "/advance", url.Values{"by": {"24h"}})
	if st := state(t, s); !st.Now.Equal(send.At.Add(24 * time.Hour)) {
		t.Fatalf("advancing a day: now %s", st.Now)
	}
	console(t, s, "/advance", url.Values{"to": {closeAt.At.Format(time.RFC3339)}})
	if st := state(t, s); !st.Now.Equal(closeAt.At) || st.Snapshot != "Open" {
		t.Fatalf("after deadline: %+v", st)
	}
	status, body := newBrowser(t).post(s.ConsoleURL+"/advance", url.Values{"to": {send.At.Format(time.RFC3339)}})
	if status != http.StatusBadRequest {
		t.Fatalf("moving back in time: %d %s", status, body)
	}

	console(t, s, "/reset", url.Values{"fixture": {"kickoff"}})
	if st := state(t, s); st.Snapshot != "Draft" || len(st.Messages) != 0 || len(st.Requests) != 0 ||
		!st.Now.Equal(time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("after second reset: %+v", st)
	}
}

func TestFixtures(t *testing.T) {
	s := start(t, t.TempDir())
	home := console(t, s, "/reset", url.Values{"fixture": {"seeded"}})
	for _, f := range sim.Fixtures {
		if !strings.Contains(home, f.Name) {
			t.Errorf("console doesn't offer fixture %q", f.Name)
		}
	}
	if st := state(t, s); st.Fixture != "seeded" || st.Snapshot != "Closed" || len(st.Milestones) != 0 {
		t.Fatalf("seeded fixture: %+v", st)
	}
	console(t, s, "/reset", url.Values{"fixture": {"open"}})
	if st := state(t, s); st.Snapshot != "Open" || len(st.Messages) != respondents() {
		t.Fatalf("open fixture: snapshot %q with %d messages", st.Snapshot, len(st.Messages))
	}
	if status, _ := newBrowser(t).post(s.ConsoleURL+"/reset", url.Values{"fixture": {"nope"}}); status != http.StatusBadRequest {
		t.Fatalf("unknown fixture: %d", status)
	}
}

// A rate-limited kickoff stays pending, and opendx retries it on the next
// scheduler tick.
func TestRateLimitedKickoffIsRetried(t *testing.T) {
	s := start(t, t.TempDir())
	console(t, s, "/reset", url.Values{"fixture": {"kickoff"}})
	limitPage := console(t, s, "/rate-limit", url.Values{"count": {"1"}})
	if !strings.Contains(limitPage, "next 1 chat.postMessage") {
		t.Errorf("console doesn't show the pending rate limit")
	}
	send := milestone(t, state(t, s), sim.MilestoneSendDate)
	console(t, s, "/advance", url.Values{"to": {send.At.Format(time.RFC3339)}})
	st := state(t, s)
	if st.RateLimited != 0 || len(st.Messages) != 0 {
		t.Fatalf("after the rate-limited tick: %d rate limits left, %d messages", st.RateLimited, len(st.Messages))
	}
	var limited *sim.Request
	for i, r := range st.Requests {
		if r.Method == "chat.postMessage" && r.Status == http.StatusTooManyRequests {
			limited = &st.Requests[i]
		}
	}
	if limited == nil || limited.RetryAfter == "" {
		t.Fatalf("no captured 429: %+v", st.Requests)
	}

	console(t, s, "/advance", url.Values{"by": {"1m"}})
	st = state(t, s)
	if len(st.Messages) != respondents() {
		t.Fatalf("after retry: %d messages, want %d", len(st.Messages), respondents())
	}
	requests := page(t, s, "/requests")
	if !strings.Contains(requests, "429") || !strings.Contains(requests, "chat.postMessage") {
		t.Errorf("requests page doesn't show the 429")
	}
}

func TestRestartKeepsTheScenario(t *testing.T) {
	dir := t.TempDir()
	s := start(t, dir)
	console(t, s, "/reset", url.Values{"fixture": {"open"}})
	before := state(t, s)
	console(t, s, "/advance", url.Values{"by": {"1h"}})
	now := before.Now.Add(time.Hour)

	console(t, s, "/restart", nil)
	st := state(t, s)
	if !st.Now.Equal(now) || st.Fixture != "open" || st.Snapshot != "Open" || len(st.Messages) != len(before.Messages) {
		t.Fatalf("after restarting opendx: %+v", st)
	}
	if status, body, _ := newBrowser(t).get(s.URL + "/healthz"); status != http.StatusOK {
		t.Fatalf("opendx after restart: %d %s", status, body)
	}

	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = start(t, dir)
	st = state(t, s)
	if !st.Now.Equal(now) || st.Fixture != "open" || st.Snapshot != "Open" || hasMilestone(st, sim.MilestoneSendDate) {
		t.Fatalf("after restarting the simulator: %+v", st)
	}
	// The kickoff was delivered before the restart and is not sent again.
	console(t, s, "/advance", url.Values{"by": {"1m"}})
	for _, m := range state(t, s).Messages {
		if m.ButtonLabel == "Take survey" {
			t.Fatalf("kickoff sent again after restart: %+v", m)
		}
	}
}

// Following a delivered link signs in with the fake Slack and opens the
// survey, the way a Respondent's browser would.
func TestDeliveredLinkOpensInABrowser(t *testing.T) {
	s := start(t, t.TempDir())
	console(t, s, "/reset", url.Values{"fixture": {"open"}})
	var link string
	respondent := seed.People[2]
	for _, m := range state(t, s).Messages {
		if m.Recipient == respondent.SlackUserID {
			link = m.ButtonURL
		}
	}
	if link == "" {
		t.Fatal("no kickoff link for the Respondent")
	}
	home := page(t, s, "/")
	if !strings.Contains(home, `href="`+link+`"`) || !strings.Contains(home, respondent.Name) {
		t.Errorf("console doesn't link the delivered message")
	}

	// The browser uses the configured host name throughout, so the cookies
	// opendx and the fake Slack set on "localhost" come back.
	for _, u := range []string{s.URL, s.SlackURL, link} {
		if parsed, _ := url.Parse(u); parsed.Hostname() != "localhost" {
			t.Fatalf("%s doesn't use the configured host name", u)
		}
	}
	b := newBrowser(t)
	status, body, at := b.get(link)
	if status != http.StatusOK || at.Path != "/login" || !strings.Contains(body, "Sign in with Slack") {
		t.Fatalf("signed-out link: %d %s %s", status, at, body)
	}
	start := regexp.MustCompile(`href="(/auth/slack[^"]*)"`).FindStringSubmatch(body)
	if start == nil {
		t.Fatal("no Slack sign-in link")
	}
	status, body, at = b.get(s.URL + start[1])
	if status != http.StatusOK || !strings.HasPrefix(at.String(), s.SlackURL) || !strings.Contains(body, respondent.Name) {
		t.Fatalf("fake Slack picker: %d %s", status, at)
	}
	status, body = b.post(s.SlackURL+"/openid/connect/choose", url.Values{"user": {respondent.SlackUserID}, "continue": {at.String()}})
	if status != http.StatusOK || !strings.Contains(body, "Rate the Drivers") {
		t.Fatalf("survey link after sign-in: %d %s", status, body)
	}
}

// The hourly People sync runs in the same scheduler pass as the Snapshot
// tick, before it, and the advance waits for both. So an identical
// rehearsal always makes the same Slack requests in the same order.
func TestIdenticalRehearsalsMakeTheSameSlackRequests(t *testing.T) {
	s := start(t, t.TempDir())
	rehearse := func() []string {
		console(t, s, "/reset", url.Values{"fixture": {"kickoff"}})
		console(t, s, "/advance", url.Values{"by": {"1h"}})
		send := milestone(t, state(t, s), sim.MilestoneSendDate)
		console(t, s, "/advance", url.Values{"to": {send.At.Format(time.RFC3339)}})
		var log []string
		for _, r := range state(t, s).Requests {
			log = append(log, r.At.Format(time.RFC3339)+" "+r.Method+" "+r.Body)
		}
		return log
	}
	first := rehearse()
	synced := false
	for _, line := range first {
		if strings.Contains(line, "T10:00:00Z users.list") {
			synced = true
		}
	}
	if !synced {
		t.Fatalf("advancing an hour didn't finish the People sync before returning: %v", first)
	}
	for i := 0; i < 3; i++ {
		if again := rehearse(); strings.Join(again, "\n") != strings.Join(first, "\n") {
			t.Fatalf("rehearsal %d differed:\n%s\n---\n%s", i+2, strings.Join(first, "\n"), strings.Join(again, "\n"))
		}
	}
}

func TestNextDeliveryTimeSkipsWeekendsAndDelivers(t *testing.T) {
	s := start(t, t.TempDir())
	console(t, s, "/reset", url.Values{"fixture": {"open"}})
	delivery := milestone(t, state(t, s), sim.MilestoneDelivery)
	if !delivery.At.Equal(time.Date(2027, 1, 12, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("next delivery time %s, want Tuesday 09:00", delivery.At)
	}
	console(t, s, "/advance", url.Values{"to": {delivery.At.Format(time.RFC3339)}})
	reminders := 0
	for _, m := range state(t, s).Messages {
		if m.At.Equal(delivery.At) && m.ButtonLabel == "Take survey" && strings.Contains(m.Text, "Friday, January 15") {
			reminders++
		}
	}
	if reminders != respondents() {
		t.Fatalf("got %d reminders at the delivery time, want %d", reminders, respondents())
	}

	console(t, s, "/advance", url.Values{"to": {"2027-01-15T10:00:00Z"}}) // Friday, after delivery
	if at := milestone(t, state(t, s), sim.MilestoneDelivery).At; !at.Equal(time.Date(2027, 1, 18, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("next delivery time after Friday's is %s, want Monday 09:00", at)
	}
}

func TestStartNeverDeletesADatabaseItCantResume(t *testing.T) {
	start := func(dir string, reset bool) (*sim.Sim, error) {
		return sim.Start(sim.Config{
			Dir: dir, Addr: "localhost:0", ConsoleAddr: "localhost:0", SlackAddr: "localhost:0",
			LogOutput: io.Discard, Reset: reset,
		})
	}
	devDir := t.TempDir() // like ./data after make dev: a database and no simulator state
	devDB := filepath.Join(devDir, "opendx.db")
	if err := os.WriteFile(devDB, []byte("make dev data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if s, err := start(devDir, false); err == nil {
		_ = s.Close()
		t.Fatal("started over a database with no simulator state")
	}
	if b, _ := os.ReadFile(devDB); string(b) != "make dev data" {
		t.Fatal("the database was changed")
	}

	rehearsal := t.TempDir()
	s, err := start(rehearsal, false)
	if err != nil {
		t.Fatal(err)
	}
	console(t, s, "/advance", url.Values{"by": {"1h"}})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rehearsal, "state.json"), []byte("{damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(filepath.Join(rehearsal, "opendx.db"))
	if s, err := start(rehearsal, false); err == nil {
		_ = s.Close()
		t.Fatal("started over a rehearsal with damaged state")
	}
	if after, _ := os.Stat(filepath.Join(rehearsal, "opendx.db")); after == nil || !after.ModTime().Equal(info.ModTime()) || after.Size() != info.Size() {
		t.Fatal("the rehearsal's database was changed")
	}

	s, err = start(rehearsal, true)
	if err != nil {
		t.Fatalf("explicit reset: %v", err)
	}
	defer s.Close()
	if st := state(t, s); st.Fixture != "kickoff" || !st.Now.Equal(sim.StartTime) {
		t.Fatalf("after explicit reset: %+v", st)
	}
}

func TestCloseDeliversResultsBeforeNextConsoleAction(t *testing.T) {
	t.Run("advance", func(t *testing.T) {
		testCloseThen(t, "/advance", url.Values{"by": {"1m"}})
	})
	t.Run("restart", func(t *testing.T) {
		testCloseThen(t, "/restart", nil)
	})
}

func testCloseThen(t *testing.T, path string, form url.Values) {
	t.Helper()
	s := start(t, t.TempDir())
	console(t, s, "/reset", url.Values{"fixture": {"open"}})
	closeAt := milestone(t, state(t, s), sim.MilestoneDeadlinePassed).At
	console(t, s, "/advance", url.Values{"to": {closeAt.Format(time.RFC3339)}})

	admin := newBrowser(t)
	admin.get(s.URL + "/auth/slack")
	slackURL, _ := url.Parse(s.SlackURL)
	admin.http.Jar.SetCookies(slackURL, []*http.Cookie{slacksim.SignInCookie(seed.People[0].SlackUserID)})
	if status, body, _ := admin.get(s.URL + "/auth/slack"); status != http.StatusOK || !strings.Contains(body, seed.People[0].Name) {
		t.Fatalf("Admin sign-in: %d", status)
	}
	_, settings, _ := admin.get(s.URL + "/settings/snapshot")
	action := regexp.MustCompile(`action="(/settings/snapshot/[0-9]+/close)"`).FindStringSubmatch(settings)
	if action == nil {
		t.Fatal("no close form for the Admin")
	}
	if status, body := admin.post(s.URL+action[1], nil); status != http.StatusOK {
		t.Fatalf("close: %d %s", status, body)
	}
	console(t, s, path, form)

	results := 0
	for _, m := range state(t, s).Messages {
		if m.ButtonLabel == "View results" {
			results++
			if !m.At.Equal(closeAt) {
				t.Errorf("results DM for %s stamped %s, want the close at %s", m.Recipient, m.At, closeAt)
			}
		}
	}
	if results != len(seed.People) {
		t.Fatalf("got %d results DMs, want %d", results, len(seed.People))
	}
}
