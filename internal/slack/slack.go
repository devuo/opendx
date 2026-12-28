// Package slack provides the workspace directory and direct messaging.
package slack

import (
	"context"
	"errors"
	"sync"
)

// ErrRejected identifies an explicit Slack API refusal. Network failures
// and malformed replies leave delivery uncertain.
var ErrRejected = errors.New("Slack rejected the request")

// ErrRateLimited means Slack returned HTTP 429 or its Retry-After window
// still applies locally. In either case Slack did not accept this request.
var ErrRateLimited = errors.New("Slack returned HTTP 429")

type Client interface {
	ListPeople(context.Context) ([]Person, error)
	OpenDM(context.Context, string) (string, error)
	PostMessage(context.Context, string, Message) error
}

type Person struct {
	ID, Name, Email, AvatarURL, Timezone string
	Deactivated                          bool
}

type LinkButton struct {
	Label, URL string
}

type Message struct {
	Title           string      `json:"-"`
	Context         string      `json:"-"`
	Action          *LinkButton `json:"-"`
	Text            string      `json:"text"`
	SenderName      string      `json:"username,omitempty"`
	SenderAvatarURL string      `json:"icon_url,omitempty"`
}

type Delivery struct {
	Recipient string
	Message
}

// Memory acts as a Slack workspace and captures messages for local development.
type Memory struct {
	metrics            *Metrics
	mu                 sync.Mutex
	people             []Person
	listErr            error
	dmErr              error
	dmFails            map[string]bool
	pauseDM, pausePost func(context.Context) error
	postErr            error
	outbox             []Delivery
}

func NewMemory(metrics *Metrics) *Memory { return &Memory{metrics: metrics} }

func (m *Memory) SetPeople(people []Person) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.people = append([]Person(nil), people...)
}

func (m *Memory) SetListError(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.listErr = err
}

func (m *Memory) ListPeople(context.Context) ([]Person, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.metrics.record(listMethod, m.listErr)
	return append([]Person(nil), m.people...), m.listErr
}

// SetDMError makes OpenDM fail with err until it is set back to nil: for
// the given recipients only, or for everyone if none are given.
func (m *Memory) SetDMError(err error, recipients ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.dmErr, m.dmFails = err, nil
	if len(recipients) > 0 {
		m.dmFails = make(map[string]bool, len(recipients))
		for _, id := range recipients {
			m.dmFails[id] = true
		}
	}
}

// PauseNextOpenDM lets a test close a Snapshot while Slack opens a DM.
// The returned signal fires once the call has started. Resume is idempotent.
func (m *Memory) PauseNextOpenDM() (<-chan struct{}, func()) {
	return m.pauseNext(&m.pauseDM)
}

// PauseNextPost blocks the next chat.postMessage call until resumed.
func (m *Memory) PauseNextPost() (<-chan struct{}, func()) {
	return m.pauseNext(&m.pausePost)
}

func (m *Memory) pauseNext(target *func(context.Context) error) (<-chan struct{}, func()) {
	started, resume := make(chan struct{}), make(chan struct{})
	m.mu.Lock()
	defer m.mu.Unlock()
	*target = func(ctx context.Context) error {
		close(started)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-resume:
			return nil
		}
	}
	return started, sync.OnceFunc(func() { close(resume) })
}

// The in-memory client must keep serving other requests during a pause.
func (m *Memory) waitIfPaused(ctx context.Context, target *func(context.Context) error) error {
	m.mu.Lock()
	pause := *target
	*target = nil
	m.mu.Unlock()
	if pause != nil {
		return pause(ctx)
	}
	return nil
}

func (m *Memory) OpenDM(ctx context.Context, id string) (string, error) {
	if err := m.waitIfPaused(ctx, &m.pauseDM); err != nil {
		return "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	err := m.dmErr
	if m.dmFails != nil && !m.dmFails[id] {
		err = nil
	}
	m.metrics.record(openMethod, err)
	if err != nil {
		return "", err
	}
	return id, nil
}

// FailNextPost simulates one failed chat.postMessage response.
func (m *Memory) FailNextPost(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.postErr = err
}

func (m *Memory) PostMessage(ctx context.Context, channel string, message Message) error {
	if err := m.waitIfPaused(ctx, &m.pausePost); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	err := m.postErr
	m.postErr = nil
	m.metrics.record(postMethod, err)
	if err != nil {
		return err
	}
	m.outbox = append(m.outbox, Delivery{Recipient: channel, Message: message})
	return nil
}

func (m *Memory) Outbox() []Delivery {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Delivery(nil), m.outbox...)
}
