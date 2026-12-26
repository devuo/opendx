package slack

import "github.com/prometheus/client_golang/prometheus"

const (
	listMethod = "users.list"
	openMethod = "conversations.open"
	postMethod = "chat.postMessage"
)

type Metrics struct {
	calls, errors *prometheus.CounterVec
}

func NewMetrics(reg prometheus.Registerer) *Metrics {
	m := &Metrics{
		calls: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "opendx_slack_api_calls_total",
			Help: "Slack API calls by method.",
		}, []string{"method"}),
		errors: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "opendx_slack_api_errors_total",
			Help: "Failed Slack API calls by method.",
		}, []string{"method"}),
	}
	reg.MustRegister(m.calls, m.errors)
	for _, method := range []string{listMethod, openMethod, postMethod} {
		m.calls.WithLabelValues(method)
		m.errors.WithLabelValues(method)
	}
	return m
}

func (m *Metrics) record(method string, err error) {
	m.calls.WithLabelValues(method).Inc()
	if err != nil {
		m.errors.WithLabelValues(method).Inc()
	}
}
