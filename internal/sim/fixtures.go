package sim

import (
	"context"
	"time"

	"github.com/devuo/opendx/internal/app"
	"github.com/devuo/opendx/internal/notification"
	"github.com/devuo/opendx/internal/seed"
	"github.com/devuo/opendx/internal/slack"
	"github.com/devuo/opendx/internal/survey"
)

// StartTime is when every fixture's clock starts: a Monday morning, one week
// before the kickoff fixture's send date.
var StartTime = time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC)

// Fixture is a disposable starting point for a scenario. Every fixture
// starts from a fresh database with the seeded Teams, People and past
// Snapshots, and a fake Slack workspace holding the same People.
type Fixture struct {
	Name        string
	Description string
	// setup runs after the app is seeded, with the clock at StartTime.
	setup func(ctx context.Context, s *Sim, a *app.App) error
}

// Fixtures are the scenarios the simulator can reset to. The first is the
// default.
var Fixtures = []Fixture{
	{
		Name:        "kickoff",
		Description: "A Draft Snapshot is scheduled to open next Monday (2027-01-11) for one week, with daily Respondent reminders at 09:00.",
		setup:       scheduleDraft,
	},
	{
		Name:        "open",
		Description: "The kickoff fixture advanced to its send date: the Snapshot is Open and every Respondent has their kickoff DM.",
		setup: func(ctx context.Context, s *Sim, a *app.App) error {
			if err := scheduleDraft(ctx, s, a); err != nil {
				return err
			}
			return s.advanceLocked(SendDate)
		},
	},
	{
		Name:        "seeded",
		Description: "Only the seeded organization and its published past Snapshots; no Snapshot is scheduled.",
		setup:       func(context.Context, *Sim, *app.App) error { return nil },
	},
}

// SendDate is the kickoff fixture's send date.
var SendDate = time.Date(2027, 1, 11, 0, 0, 0, 0, time.UTC)

// scheduleDraft schedules the Draft Snapshot and turns on daily Respondent
// reminders at 09:00, so the Next delivery time milestone has something to
// deliver.
func scheduleDraft(ctx context.Context, s *Sim, a *app.App) error {
	surveys := survey.NewService(a.Ent())
	if err := surveys.SetReminderSettings(ctx, notification.Settings{Frequency: notification.Daily, DeliveryTime: "09:00"}); err != nil {
		return err
	}
	return surveys.ScheduleSnapshot(ctx, SendDate.Format(survey.SnapshotDateLayout), 1, s.clock.Now())
}

func fixture(name string) (Fixture, bool) {
	for _, f := range Fixtures {
		if f.Name == name {
			return f, true
		}
	}
	return Fixture{}, false
}

// AdminEmail is the bootstrap Admin's email: the first seeded Person becomes
// Admin when they first Sign in with Slack.
var AdminEmail = seed.People[0].Email

// workspace is the fake Slack directory: the seeded People, all active.
func workspace() []slack.Person {
	people := make([]slack.Person, len(seed.People))
	for i, p := range seed.People {
		people[i] = slack.Person{ID: p.SlackUserID, Name: p.Name, Email: p.Email, Timezone: "UTC"}
	}
	return people
}
