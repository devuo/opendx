package slack

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sync"
)

var (
	workspaceID = regexp.MustCompile("^T[A-Z0-9]+$")
	memberID    = regexp.MustCompile("^[UW][A-Z0-9]+$")
	botID       = regexp.MustCompile("^B[A-Z0-9]+$")
	dmID        = regexp.MustCompile("^D[A-Z0-9]+$")
)

// SandboxClient is restricted to DMs opened for an explicit list of test
// users. The caller must supply the ID of an isolated Slack workspace.
type SandboxClient struct {
	api      *WebAPI
	users    map[string]bool
	mu       sync.Mutex
	active   map[string]bool
	channels map[string]string // DM channel to verified test user ID
}

// Sandbox verifies the bot token's workspace before fetching the directory.
// It does not open any DMs. Slack's auth.test identifies a workspace but
// cannot establish whether the operator picked a test or production workspace.
func (a *WebAPI) Sandbox(ctx context.Context, workspace string, users []string) (*SandboxClient, error) {
	if !workspaceID.MatchString(workspace) || len(users) == 0 {
		return nil, errors.New("set a Slack test workspace ID and at least one test user ID")
	}
	client := &SandboxClient{api: a, users: make(map[string]bool), channels: make(map[string]string)}
	for _, id := range users {
		if !memberID.MatchString(id) || client.users[id] {
			return nil, errors.New("expected unique Slack test user IDs")
		}
		client.users[id] = true
	}
	var auth struct {
		apiResponse
		TeamID string `json:"team_id"`
		BotID  string `json:"bot_id"`
	}
	if err := a.call(ctx, "auth.test", nil, struct{}{}, &auth, nil); err != nil {
		return nil, fmt.Errorf("verify Slack test workspace: %w", err)
	}
	if auth.TeamID != workspace {
		return nil, errors.New("bot token does not match the test workspace")
	}
	if !botID.MatchString(auth.BotID) {
		return nil, errors.New("Slack test credentials must identify a bot")
	}
	if _, err := client.ListPeople(ctx); err != nil {
		return nil, err
	}
	if len(client.active) != len(client.users) {
		return nil, errors.New("some test users are inactive or missing from the workspace")
	}
	return client, nil
}

func (s *SandboxClient) ListPeople(ctx context.Context) ([]Person, error) {
	people, err := s.api.ListPeople(ctx)
	if err != nil {
		return nil, err
	}
	var selected []Person
	active := make(map[string]bool)
	for _, p := range people {
		if s.users[p.ID] {
			selected = append(selected, p)
			if !p.Deactivated {
				active[p.ID] = true
			}
		}
	}
	// Retire channels for People missing or deactivated on this refresh.
	s.mu.Lock()
	s.active = active
	for channel, id := range s.channels {
		if !active[id] {
			delete(s.channels, channel)
		}
	}
	s.mu.Unlock()
	return selected, nil
}

func (s *SandboxClient) OpenDM(ctx context.Context, id string) (string, error) {
	s.mu.Lock()
	active := s.active[id]
	s.mu.Unlock()
	if !active {
		return "", errors.New("recipient outside Slack test roster")
	}
	channel, err := s.api.OpenDM(ctx, id)
	if err != nil {
		return "", err
	}
	if !dmID.MatchString(channel) {
		return "", errors.New("Slack returned an invalid DM channel")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// The directory may have changed while conversations.open was in flight.
	if !s.active[id] {
		return "", errors.New("recipient no longer active in Slack test roster")
	}
	s.channels[channel] = id
	return channel, nil
}

func (s *SandboxClient) PostMessage(ctx context.Context, channel string, message Message) error {
	s.mu.Lock()
	_, allowed := s.channels[channel]
	s.mu.Unlock()
	if !allowed {
		return errors.New("channel outside Slack test roster")
	}
	message.Text = "[opendx QA] " + message.Text
	return s.api.PostMessage(ctx, channel, message)
}
