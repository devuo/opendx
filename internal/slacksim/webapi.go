package slacksim

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Request is one captured Web API request and the fake's answer.
type Request struct {
	// At is the clock time the request arrived.
	At time.Time
	// Method is the Web API method, such as chat.postMessage.
	Method string
	// Body is the request's JSON body, or its query string for a GET.
	Body string
	// Status is the HTTP status the fake answered with.
	Status int
	// RetryAfter is the Retry-After header of a rate-limited answer.
	RetryAfter string
	// Response is the JSON the fake answered with.
	Response string
}

// Message is a chat.postMessage the fake accepted.
type Message struct {
	At time.Time
	// Channel is the DM channel it was posted to and Recipient the Slack
	// user ID that channel belongs to.
	Channel, Recipient   string
	Title, Text, Context string
	SenderName           string
	SenderAvatarURL      string
	// ButtonLabel and ButtonURL are the message's link button, if it has one.
	ButtonLabel, ButtonURL string
}

// RetryAfterSeconds is the Retry-After the fake sends with a 429.
const RetryAfterSeconds = 60

// RateLimit makes the next n chat.postMessage requests fail with HTTP 429,
// the way Slack answers when an app posts too fast.
func (s *Server) RateLimit(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rateLimit = max(0, n)
}

// RateLimited is how many upcoming chat.postMessage requests will get a 429.
func (s *Server) RateLimited() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rateLimit
}

// Requests returns every captured Web API request, oldest first.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.requests)
}

// Messages returns every accepted message, oldest first.
func (s *Server) Messages() []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.messages)
}

// ClearCaptures forgets captured requests and messages and any pending rate
// limits, as when a scenario is reset.
func (s *Server) ClearCaptures() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests, s.messages, s.rateLimit = nil, nil, 0
}

// apiResult is a Web API answer: an HTTP status, an optional Retry-After and
// a JSON body.
type apiResult struct {
	status     int
	retryAfter string
	body       any
}

func ok(fields map[string]any) apiResult {
	body := map[string]any{"ok": true}
	for k, v := range fields {
		body[k] = v
	}
	return apiResult{status: http.StatusOK, body: body}
}

func failed(code string) apiResult {
	return apiResult{status: http.StatusOK, body: map[string]any{"ok": false, "error": code}}
}

// api wraps a Web API method: it checks the bot token, captures the request
// and the answer, and writes the answer.
func (s *Server) api(method func(*http.Request, []byte) apiResult) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/api/")
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		captured := string(body)
		if r.Method == http.MethodGet {
			captured = r.URL.RawQuery
		}
		var result apiResult
		if r.Header.Get("Authorization") != "Bearer "+s.Token {
			result = failed("invalid_auth")
		} else {
			result = method(r, body)
		}
		response, _ := json.Marshal(result.body)
		s.mu.Lock()
		s.requests = append(s.requests, Request{
			At: s.clock.Now(), Method: name, Body: captured,
			Status: result.status, RetryAfter: result.retryAfter, Response: string(response),
		})
		s.mu.Unlock()
		if result.retryAfter != "" {
			w.Header().Set("Retry-After", result.retryAfter)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(result.status)
		_, _ = w.Write(response)
	}
}

func (s *Server) usersList(r *http.Request, _ []byte) apiResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	start, _ := strconv.Atoi(r.URL.Query().Get("cursor"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > s.pageSize {
		limit = s.pageSize
	}
	if start < 0 || start > len(s.people) {
		return failed("invalid_cursor")
	}
	end := min(len(s.people), start+limit)
	members := make([]map[string]any, 0, end-start)
	for _, p := range s.people[start:end] {
		members = append(members, map[string]any{
			"id": p.ID, "name": strings.ToLower(strings.ReplaceAll(p.Name, " ", ".")), "real_name": p.Name,
			"tz": p.Timezone, "deleted": p.Deactivated, "is_bot": false,
			"profile": map[string]any{"real_name": p.Name, "email": p.Email, "image_192": p.AvatarURL},
		})
	}
	next := ""
	if end < len(s.people) {
		next = strconv.Itoa(end)
	}
	return ok(map[string]any{"members": members, "response_metadata": map[string]any{"next_cursor": next}})
}

// dmPrefix turns a Slack user ID into its fake DM channel ID.
const dmPrefix = "D"

func (s *Server) conversationsOpen(_ *http.Request, body []byte) apiResult {
	var in struct {
		Users string `json:"users"`
	}
	if json.Unmarshal(body, &in) != nil || in.Users == "" || strings.Contains(in.Users, ",") {
		return failed("invalid_arguments")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.people {
		if p.ID == in.Users {
			if p.Deactivated {
				return failed("user_disabled")
			}
			return ok(map[string]any{"channel": map[string]any{"id": dmPrefix + p.ID}})
		}
	}
	return failed("user_not_found")
}

func (s *Server) chatPostMessage(_ *http.Request, body []byte) apiResult {
	var in struct {
		Channel  string `json:"channel"`
		Text     string `json:"text"`
		Username string `json:"username"`
		IconURL  string `json:"icon_url"`
		Blocks   []struct {
			Type string `json:"type"`
			Text struct {
				Text string `json:"text"`
			} `json:"text"`
			Elements []struct {
				Type string          `json:"type"`
				URL  string          `json:"url"`
				Text json.RawMessage `json:"text"`
			} `json:"elements"`
		} `json:"blocks"`
	}
	if json.Unmarshal(body, &in) != nil || in.Channel == "" || in.Text == "" {
		return failed("invalid_arguments")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rateLimit > 0 {
		s.rateLimit--
		return apiResult{
			status: http.StatusTooManyRequests, retryAfter: strconv.Itoa(RetryAfterSeconds),
			body: map[string]any{"ok": false, "error": "ratelimited"},
		}
	}
	if !strings.HasPrefix(in.Channel, dmPrefix) {
		return failed("channel_not_found")
	}
	m := Message{
		At: s.clock.Now(), Channel: in.Channel, Recipient: strings.TrimPrefix(in.Channel, dmPrefix),
		Text: in.Text, SenderName: in.Username, SenderAvatarURL: in.IconURL,
	}
	var sections strings.Builder
	for _, block := range in.Blocks {
		switch block.Type {
		case "header":
			m.Title = block.Text.Text
		case "context":
			for _, e := range block.Elements {
				if e.Type == "plain_text" && json.Unmarshal(e.Text, &m.Context) != nil {
					return failed("invalid_blocks")
				}
			}
		case "section":
			sections.WriteString(block.Text.Text)
		case "actions":
			for _, e := range block.Elements {
				if e.Type == "button" {
					var label struct{ Text string }
					if json.Unmarshal(e.Text, &label) != nil {
						return failed("invalid_blocks")
					}
					m.ButtonLabel, m.ButtonURL = label.Text, e.URL
				}
			}
		}
	}
	if sections.Len() > 0 {
		m.Text = sections.String()
	}
	s.messages = append(s.messages, m)
	return ok(map[string]any{"channel": in.Channel, "ts": strconv.FormatInt(m.At.UnixMicro(), 10)})
}
