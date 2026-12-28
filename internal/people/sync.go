// Package people maintains the directory of People in opendx.
package people

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/devuo/opendx/internal/audit"
	"github.com/devuo/opendx/internal/clock"
	"github.com/devuo/opendx/internal/db"
	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/person"
	"github.com/devuo/opendx/internal/slack"
)

type Syncer struct {
	mu         sync.Mutex
	ent        *ent.Client
	slack      slack.Client
	clock      clock.Clock
	adminEmail string
}

func NewSyncer(client *ent.Client, workspace slack.Client, clk clock.Clock, adminEmail string) *Syncer {
	return &Syncer{ent: client, slack: workspace, clock: clk, adminEmail: strings.TrimSpace(adminEmail)}
}

type syncDirectoryKey struct{}

// WithDirectory fetches Slack's directory before the caller starts a database
// transaction. Serialize the fetch and apply so overlapping syncs stay ordered.
func (s *Syncer) WithDirectory(ctx context.Context, apply func(context.Context) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()

	directory, err := s.slack.ListPeople(ctx)
	if err != nil {
		return fmt.Errorf("list People from Slack: %w", err)
	}
	return apply(context.WithValue(ctx, syncDirectoryKey{}, directory))
}

// Sync refreshes Slack-owned fields and applies the complete directory in one transaction.
func (s *Syncer) Sync(ctx context.Context) error {
	directory, ok := ctx.Value(syncDirectoryKey{}).([]slack.Person)
	if !ok {
		return s.WithDirectory(ctx, s.Sync)
	}
	if len(directory) == 0 {
		// Dev login has a local seeded roster. An empty Slack response cannot
		// establish freshness for a deployment with a cached directory.
		if _, offline := s.slack.(*slack.Memory); offline {
			return nil
		}
		return fmt.Errorf("Slack returned an empty People directory")
	}
	return db.InTx(ctx, s.ent, func(ctx context.Context, tx *ent.Tx) error {
		return s.applyDirectory(ctx, tx, directory)
	})
}

func (s *Syncer) applyDirectory(ctx context.Context, tx *ent.Tx, directory []slack.Person) error {
	var changes []string
	existing, err := tx.Person.Query().All(ctx)
	if err != nil {
		return err
	}
	bySlackID := make(map[string]*ent.Person, len(existing))
	canBootstrap := s.adminEmail != ""
	for _, p := range existing {
		bySlackID[p.SlackUserID] = p
		canBootstrap = canBootstrap && !p.Admin
	}
	now := s.clock.Now().UTC()
	for _, p := range directory {
		admin := canBootstrap && !p.Deactivated && strings.EqualFold(p.Email, s.adminEmail)
		canBootstrap = canBootstrap && !admin
		old := bySlackID[p.ID]
		delete(bySlackID, p.ID)
		if old == nil {
			create := tx.Person.Create().SetSlackUserID(p.ID).SetName(p.Name).SetEmail(p.Email).
				SetAvatarURL(p.AvatarURL).SetTimezone(p.Timezone).SetAdmin(admin).SetDeactivated(p.Deactivated)
			if p.Deactivated {
				create.SetDeactivatedAt(now)
			}
			if err := create.Exec(ctx); err != nil {
				return err
			}
			changes = append(changes, fmt.Sprintf("Created Person %s, Admin=%t, deactivated=%t", p.ID, admin, p.Deactivated))
			continue
		}
		var fields []string
		if old.Name != p.Name {
			fields = append(fields, "name changed")
		}
		if old.Email != p.Email {
			fields = append(fields, "email changed")
		}
		if old.AvatarURL != p.AvatarURL {
			fields = append(fields, "avatar changed")
		}
		if old.Timezone != p.Timezone {
			fields = append(fields, "timezone changed")
		}
		if admin {
			fields = append(fields, "Admin=true")
		}
		if old.Deactivated != p.Deactivated {
			fields = append(fields, fmt.Sprintf("deactivated=%t", p.Deactivated))
		}
		if len(fields) == 0 {
			continue
		}

		update := tx.Person.UpdateOneID(old.ID).SetName(p.Name).SetEmail(p.Email).
			SetAvatarURL(p.AvatarURL).SetTimezone(p.Timezone).SetDeactivated(p.Deactivated)
		if admin {
			update.SetAdmin(true)
		}
		if p.Deactivated != old.Deactivated {
			if p.Deactivated {
				update.SetDeactivatedAt(now)
				if old.TeamID != nil {
					team, err := tx.Team.Get(ctx, *old.TeamID)
					if err != nil {
						return err
					}
					if err := tx.Deactivation.Create().
						SetRecordedAt(now).SetTeamID(team.ID).SetTeamName(team.Name).Exec(ctx); err != nil {
						return err
					}
				}
			} else {
				// Reactivation versions signed sessions, including multiple
				// transitions during the same clock tick.
				reactivated := now
				if old.ReactivatedAt != nil && !reactivated.After(*old.ReactivatedAt) {
					reactivated = old.ReactivatedAt.Add(time.Nanosecond)
				}
				update.SetReactivatedAt(reactivated)
			}
		}
		if err := update.Exec(ctx); err != nil {
			return err
		}
		changes = append(changes, fmt.Sprintf("Updated Person %s: %s", p.ID, strings.Join(fields, ", ")))
	}
	// Only a completed Slack listing is authoritative. Memory supplies
	// incremental fixtures and must leave the rest of the dev roster alone.
	// Suspend missing accounts without erasing profiles, assignments or
	// Responses. An omission alone is not evidence of a departure for Attrition.
	switch s.slack.(type) {
	case *slack.WebAPI, *slack.SandboxClient:
		for _, old := range bySlackID {
			if old.Deactivated {
				continue
			}
			if err := tx.Person.UpdateOneID(old.ID).SetDeactivated(true).SetDeactivatedAt(now).Exec(ctx); err != nil {
				return err
			}
			changes = append(changes, fmt.Sprintf("Updated Person %s: missing from Slack directory, deactivated=true", old.SlackUserID))
		}
	}
	slices.Sort(changes)
	audit.AddDetails(ctx, changes...)
	return nil
}

// Directory returns the People shown on the Admin sync page.
func (s *Syncer) Directory(ctx context.Context) ([]*ent.Person, error) {
	return s.ent.Person.Query().Order(ent.Asc(person.FieldName)).All(ctx)
}
