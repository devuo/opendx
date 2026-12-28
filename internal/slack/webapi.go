package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/devuo/opendx/internal/clock"
)

// DefaultAPIURL is the base URL of Slack's Web API.
const DefaultAPIURL = "https://slack.com/api"

// WebAPI is the Slack client backed by Slack's Web API.
type WebAPI struct {
	baseURL string
	token   string
	http    *http.Client
	metrics *Metrics
	clock   clock.Clock

	retryMu sync.Mutex
	retryAt map[string]time.Time
}

// NewWebAPI returns a client for the Web API at baseURL (DefaultAPIURL in
// production; a loopback fake in the local simulator).
func NewWebAPI(baseURL, token string, metrics *Metrics) *WebAPI {
	return NewWebAPIWithClock(baseURL, token, metrics, clock.Real{})
}

// NewWebAPIWithClock uses the scheduler clock for Slack rate limit deadlines.
func NewWebAPIWithClock(baseURL, token string, metrics *Metrics, clk clock.Clock) *WebAPI {
	return &WebAPI{
		clock:   clk,
		retryAt: make(map[string]time.Time),
		baseURL: strings.TrimRight(baseURL, "/"),
		token:   token,
		metrics: metrics,
		http: &http.Client{
			Timeout: 15 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

type apiResponse struct {
	OK    bool   `json:"ok"`
	Error string `json:"error"`
}

func (r *apiResponse) status() *apiResponse { return r }

type directoryPage struct {
	apiResponse
	HasMore bool `json:"has_more"`
	Members []struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		RealName string `json:"real_name"`
		Timezone string `json:"tz"`
		Bot      bool   `json:"is_bot"`
		Stranger bool   `json:"is_stranger"`
		Invited  bool   `json:"is_invited_user"`
		Deleted  bool   `json:"deleted"`
		Profile  struct {
			RealName  string `json:"real_name"`
			Email     string `json:"email"`
			AvatarURL string `json:"image_192"`
		} `json:"profile"`
	} `json:"members"`
	Metadata struct {
		NextCursor string `json:"next_cursor"`
	} `json:"response_metadata"`
}

func (a *WebAPI) ListPeople(ctx context.Context) ([]Person, error) {
	var people []Person
	query := url.Values{"limit": {"200"}}
	seen := make(map[string]bool)
	members := make(map[string]bool)
	for {
		var page directoryPage
		err := a.call(ctx, listMethod, query, nil, &page, func() error {
			if page.Members == nil {
				return errors.New("missing Slack directory")
			}
			cursor := strings.TrimSpace(page.Metadata.NextCursor)
			if page.HasMore && cursor == "" {
				return errors.New("Slack returned an incomplete directory")
			}
			if seen[cursor] {
				return errors.New("Slack returned a repeated directory cursor")
			}
			for _, p := range page.Members {
				if p.ID == "" {
					return errors.New("missing Slack user ID")
				}
				if members[p.ID] {
					return errors.New("Slack returned a repeated directory member")
				}
				members[p.ID] = true
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		for _, p := range page.Members {
			if p.Bot || p.Stranger || p.Invited || p.ID == "USLACKBOT" {
				continue
			}
			name := p.Profile.RealName
			if name == "" {
				name = p.RealName
			}
			if name == "" {
				name = p.Name
			}
			if name == "" {
				name = p.ID
			}
			people = append(people, Person{
				ID: p.ID, Name: name, Email: p.Profile.Email, AvatarURL: p.Profile.AvatarURL,
				Timezone: p.Timezone, Deactivated: p.Deleted,
			})
		}
		cursor := strings.TrimSpace(page.Metadata.NextCursor)
		if cursor == "" {
			return people, nil
		}
		seen[cursor] = true
		query.Set("cursor", cursor)
	}
}

func (a *WebAPI) OpenDM(ctx context.Context, id string) (string, error) {
	var reply struct {
		apiResponse
		Channel struct {
			ID string `json:"id"`
		} `json:"channel"`
	}
	err := a.call(ctx, openMethod, nil, map[string]string{"users": id}, &reply, func() error {
		if reply.Channel.ID == "" {
			return errors.New("missing Slack DM channel")
		}
		return nil
	})
	return reply.Channel.ID, err
}

var escapeSlackText = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

func (a *WebAPI) PostMessage(ctx context.Context, channel string, message Message) error {
	body := struct {
		Channel string           `json:"channel"`
		Blocks  []map[string]any `json:"blocks,omitempty"`
		Message
	}{Channel: channel, Message: message}
	if action := message.Action; action != nil {
		// Include the complete message in the fallback used for notifications
		// and screen readers. Only the editable body is Slack markdown.
		if message.Title != "" {
			body.Text = escapeSlackText.Replace(message.Title) + "\n" + body.Text
			body.Blocks = append(body.Blocks, map[string]any{"type": "header", "text": map[string]string{"type": "plain_text", "text": message.Title}})
		}
		// Role updates and a Nudge can share one DM. Slack limits each
		// section to 3,000 characters, including the QA prefix.
		const sectionLimit = 3000
		for text := []rune(message.Text); len(text) > 0; {
			n := min(sectionLimit, len(text))
			body.Blocks = append(body.Blocks, map[string]any{"type": "section", "text": map[string]string{"type": "mrkdwn", "text": string(text[:n])}})
			text = text[n:]
		}
		if message.Context != "" {
			body.Text += "\n" + escapeSlackText.Replace(message.Context)
			body.Blocks = append(body.Blocks, map[string]any{"type": "context", "elements": []map[string]string{{"type": "plain_text", "text": message.Context}}})
		}
		body.Text += "\n<" + action.URL + "|" + action.Label + ">"
		body.Blocks = append(body.Blocks, map[string]any{"type": "actions", "elements": []map[string]any{{
			"type": "button", "style": "primary", "url": action.URL, "action_id": "snapshot_link",
			"text": map[string]string{"type": "plain_text", "text": action.Label},
		}}})
	}
	var reply struct {
		apiResponse
		Channel   string `json:"channel"`
		Timestamp string `json:"ts"`
	}
	return a.call(ctx, postMethod, nil, body, &reply, func() error {
		// An incomplete or mismatched receipt is ambiguous. Never retry
		// automatically or count it as a confirmed delivery.
		if reply.Channel != channel || strings.TrimSpace(reply.Timestamp) == "" {
			return errors.New("missing or mismatched Slack message receipt")
		}
		return nil
	})
}

func (a *WebAPI) call(ctx context.Context, method string, query url.Values, body any, result interface{ status() *apiResponse }, validate func() error) (err error) {
	var input io.Reader
	verb := http.MethodGet
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return err
		}
		input = bytes.NewReader(payload)
		verb = http.MethodPost
	}
	u := a.baseURL + "/" + method
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, verb, u, input)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	a.retryMu.Lock()
	until := a.retryAt[method]
	a.retryMu.Unlock()
	if a.clock.Now().Before(until) {
		return ErrRateLimited
	}
	defer func() { a.metrics.record(method, err) }()
	res, err := a.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusTooManyRequests {
		deadline := retryDeadline(a.clock.Now(), res.Header.Get("Retry-After"))
		// Concurrent requests may finish in any order. Keep the longest delay.
		a.retryMu.Lock()
		if deadline.After(a.retryAt[method]) {
			a.retryAt[method] = deadline
		}
		a.retryMu.Unlock()
		return ErrRateLimited
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("Slack returned HTTP %d", res.StatusCode)
	}
	decoder := json.NewDecoder(io.LimitReader(res.Body, 16<<20))
	if err := decoder.Decode(result); err != nil {
		return fmt.Errorf("decode Slack %s response: %w", method, err)
	}
	if status := result.status(); !status.OK {
		if status.Error == "" {
			return fmt.Errorf("missing Slack %s response status", method)
		}
		return fmt.Errorf("%w: %s: %s", ErrRejected, method, status.Error)
	}
	if validate != nil {
		return validate()
	}
	return nil
}

func retryDeadline(now time.Time, header string) time.Time {
	header = strings.TrimSpace(header)
	if seconds, err := strconv.ParseUint(header, 10, 64); err == nil && seconds <= math.MaxInt64/uint64(time.Second) {
		return now.Add(time.Duration(seconds) * time.Second)
	}
	if date, err := http.ParseTime(header); err == nil {
		return date
	}
	return now.Add(time.Minute)
}

// BotWorkspace identifies the installation before any directory or delivery work.
func (a *WebAPI) BotWorkspace(ctx context.Context) (string, error) {
	var auth struct {
		apiResponse
		TeamID string `json:"team_id"`
		BotID  string `json:"bot_id"`
	}
	if err := a.call(ctx, "auth.test", nil, struct{}{}, &auth, nil); err != nil {
		return "", fmt.Errorf("verify Slack workspace: %w", err)
	}
	if !workspaceID.MatchString(auth.TeamID) || !botID.MatchString(auth.BotID) {
		return "", errors.New("Slack credentials must identify a bot in one workspace")
	}
	return auth.TeamID, nil
}
