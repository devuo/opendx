package slack

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/devuo/opendx/internal/clock"
	"github.com/prometheus/client_golang/prometheus"
)

func retryResponse(delay string) *http.Response {
	return &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{"Retry-After": []string{delay}}, Body: io.NopCloser(strings.NewReader(""))}
}

func TestWebAPIRetryAfter(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, header string
		delay        time.Duration
	}{
		{"seconds", " 125 ", 125 * time.Second},
		{"http date", now.Add(90 * time.Second).Format(http.TimeFormat), 90 * time.Second},
		{"zero", "0", 0},
		{"past date", now.Add(-time.Hour).Format(http.TimeFormat), 0},
		{"missing", "", time.Minute},
		{"invalid", "not a date", time.Minute},
		{"negative", "-1", time.Minute},
		{"overflow", "9223372036854775807", time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clk := clock.NewFake(now)
			reg := prometheus.NewRegistry()
			api := NewWebAPIWithClock(DefaultAPIURL, "token", NewMetrics(reg), clk)
			posts := 0
			api.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				payload := `{"ok":true,"channel":{"id":"D1"}}`
				if r.URL.Path == "/api/chat.postMessage" {
					posts++
					if posts == 1 {
						return retryResponse(tc.header), nil
					}
					payload = `{"ok":true,"channel":"D1","ts":"1.0"}`
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(payload))}, nil
			})
			post := func(client *WebAPI) error { return client.PostMessage(t.Context(), "D1", Message{Text: "test"}) }
			if err := post(api); !errors.Is(err, ErrRateLimited) {
				t.Fatalf("first response: %v", err)
			}
			if tc.delay > 0 {
				if _, err := api.OpenDM(t.Context(), "U1"); err != nil {
					t.Fatalf("unrelated method blocked: %v", err)
				}
				clk.Advance(tc.delay - time.Nanosecond)
				if err := post(api); !errors.Is(err, ErrRateLimited) || posts != 1 {
					t.Fatalf("early retry: %v, %d HTTP posts", err, posts)
				}
				clk.Advance(time.Nanosecond)
			}
			if err := post(api); err != nil || posts != 2 {
				t.Fatalf("retry at expiry: %v, %d HTTP posts", err, posts)
			}
			metrics, err := reg.Gather()
			if err != nil {
				t.Fatal(err)
			}
			for _, family := range metrics {
				for _, sample := range family.Metric {
					if sample.Label[0].GetValue() != postMethod {
						continue
					}
					want := map[string]float64{"opendx_slack_api_calls_total": 2, "opendx_slack_api_errors_total": 1}[family.GetName()]
					if got := sample.Counter.GetValue(); got != want {
						t.Errorf("%s = %v, want %v", family.GetName(), got, want)
					}
				}
			}
		})
	}
}

func TestWebAPIRetryAfterIsPerClient(t *testing.T) {
	clk := clock.NewFake(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	newClient := func() *WebAPI {
		return NewWebAPIWithClock(DefaultAPIURL, "token", NewMetrics(prometheus.NewRegistry()), clk)
	}
	a, b := newClient(), newClient()
	a.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) { return retryResponse("120"), nil })
	b.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"members":[]}`))}, nil
	})
	if _, err := a.ListPeople(t.Context()); !errors.Is(err, ErrRateLimited) {
		t.Fatal(err)
	}
	if _, err := b.ListPeople(t.Context()); err != nil {
		t.Fatalf("separate client blocked: %v", err)
	}
}

func TestWebAPIOverlappingRateLimitsKeepLongestDeadline(t *testing.T) {
	clk := clock.NewFake(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	api := NewWebAPIWithClock(DefaultAPIURL, "token", NewMetrics(prometheus.NewRegistry()), clk)
	requests := 0
	api.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		requests++
		switch requests {
		case 1:
			// A second request completes while the first is still in flight.
			if _, err := api.ListPeople(t.Context()); !errors.Is(err, ErrRateLimited) {
				t.Fatalf("second response: %v", err)
			}
			return retryResponse("30"), nil
		case 2:
			return retryResponse("90"), nil
		default:
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"members":[]}`))}, nil
		}
	})
	if _, err := api.ListPeople(t.Context()); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("first response: %v", err)
	}
	clk.Advance(time.Minute)
	if _, err := api.ListPeople(t.Context()); !errors.Is(err, ErrRateLimited) || requests != 2 {
		t.Fatalf("early retry: %v, %d HTTP requests", err, requests)
	}
	clk.Advance(30 * time.Second)
	if _, err := api.ListPeople(t.Context()); err != nil || requests != 3 {
		t.Fatalf("retry at expiry: %v, %d HTTP requests", err, requests)
	}
}
