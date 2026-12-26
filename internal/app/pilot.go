package app

import (
	"context"
	"database/sql"
	"math"
	"time"

	"github.com/devuo/opendx/internal/scoring"
	"github.com/devuo/opendx/internal/survey"
	"github.com/prometheus/client_golang/prometheus"
)

// Only the scheduler updates these gauges. A scrape never reads SQLite.
// There is one Open Snapshot at a time, and closed Snapshots are immutable.
// The cursor avoids rereading closed history on every scheduler pass.
type pilotMetrics struct {
	small, late, participation                    prometheus.Gauge
	invitations                                   *prometheus.GaugeVec
	lastClosed, closedBelowMinimum, confirmedLate int
}

func newPilotMetrics(reg prometheus.Registerer) *pilotMetrics {
	p := &pilotMetrics{
		small: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "opendx_snapshots_below_minimum", Help: "Opened Snapshots with fewer Respondents than the Minimum group size, including closed history.",
		}),
		late: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "opendx_confirmed_late_kickoffs", Help: "Confirmed kickoffs whose recorded attempt is later than the recorded Snapshot close.",
		}),
		participation: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "opendx_last_closed_participation_ratio", Help: "Completed Responses divided by frozen Respondents for the latest closed Snapshot.",
		}),
		invitations: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Name: "opendx_latest_invitations", Help: "Invitations by persisted delivery status for the latest Snapshot that opened.",
		}, []string{"status"}),
	}
	p.participation.Set(math.NaN())
	p.small.Set(math.NaN())
	p.late.Set(math.NaN())
	reg.MustRegister(p.small, p.late, p.participation, p.invitations)
	return p
}

func (p *pilotMetrics) refresh(ctx context.Context, db *sql.DB, surveys *survey.Service) error {
	rows, err := db.QueryContext(ctx, `
		SELECT s.id, s.state, COUNT(r.id), COUNT(a.id)
		FROM snapshots s
		LEFT JOIN respondents r ON r.snapshot_id = s.id
		LEFT JOIN responses a ON a.respondent_id = r.id
		WHERE s.id > ? AND s.state IN ('Open','Closed')
		GROUP BY s.id ORDER BY s.id`, p.lastClosed)
	if err != nil {
		return err
	}
	defer rows.Close()
	lastClosed, small, latest := p.lastClosed, p.closedBelowMinimum, p.lastClosed
	openBelow := 0
	var ratio float64
	for rows.Next() {
		var state string
		var total, finished int
		if err := rows.Scan(&latest, &state, &total, &finished); err != nil {
			return err
		}
		if state == "Open" {
			if total < scoring.MinimumGroupSize {
				openBelow++
			}
			continue
		}
		lastClosed = latest
		if total < scoring.MinimumGroupSize {
			small++
			ratio = math.NaN()
		} else {
			ratio = float64(finished) / float64(total)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if lastClosed > p.lastClosed {
		late, err := confirmedLateKickoffs(ctx, db, p.lastClosed, lastClosed)
		if err != nil {
			return err
		}
		p.confirmedLate += late
		p.lastClosed = lastClosed
		p.closedBelowMinimum = small
		p.participation.Set(ratio)
	}
	p.small.Set(float64(small + openBelow))
	p.late.Set(float64(p.confirmedLate))
	var summary survey.DeliverySummary
	if latest != 0 {
		summary, err = surveys.DeliverySummary(ctx, latest)
		if err != nil {
			return err
		}
	}
	d := summary.Invites
	p.invitations.WithLabelValues("confirmed").Set(float64(d.Confirmed))
	p.invitations.WithLabelValues("pending").Set(float64(d.Pending))
	p.invitations.WithLabelValues("failed").Set(float64(d.Failed))
	p.invitations.WithLabelValues("unconfirmed").Set(float64(d.Uncertain))
	p.invitations.WithLabelValues("expired").Set(float64(d.Expired))
	return nil
}

// SQLite stores times with different offsets and fractional precision. Read
// just the two timestamps and compare instants in Go, never formatted strings.
func confirmedLateKickoffs(ctx context.Context, db *sql.DB, after, through int) (int, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT d.attempted_at, s.closed_at
		FROM notification_deliveries d JOIN snapshots s ON s.id = d.snapshot_id
		WHERE d.snapshot_id > ? AND d.snapshot_id <= ?
		  AND d.kind = 'kickoff' AND d.status = 'sent'
		  AND d.attempted_at IS NOT NULL AND s.closed_at IS NOT NULL`, after, through)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	late := 0
	for rows.Next() {
		var attempted, closed time.Time
		if err := rows.Scan(&attempted, &closed); err != nil {
			return 0, err
		}
		if attempted.After(closed) {
			late++
		}
	}
	return late, rows.Err()
}
