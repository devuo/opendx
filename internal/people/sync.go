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
		return nil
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
		if old == nil {
			create := tx.Person.Create().SetSlackUserID(p.ID).SetName(p.Name).SetEmail(p.Email).
				SetAvatarURL(p.AvatarURL).SetTimezone(p.Timezone).SetAdmin(admin).SetDeactivated(p.Deactivated)
			if p.Deactivated {
				create.SetDeactivatedAt(now)
			}
			if err := create.Exec(ctx); err != nil {
				return err
			}
			changes = append(changes, fmt.Sprintf("Created Person %s (%s), Admin=%t, deactivated=%t", p.ID, p.Name, admin, p.Deactivated))
			continue
		}
		var fields []string
		if old.Name != p.Name {
			fields = append(fields, fmt.Sprintf("name=%q", p.Name))
		}
		if old.Email != p.Email {
			fields = append(fields, fmt.Sprintf("email=%q", p.Email))
		}
		if old.AvatarURL != p.AvatarURL {
			fields = append(fields, "avatar changed")
		}
		if old.Timezone != p.Timezone {
			fields = append(fields, fmt.Sprintf("timezone=%q", p.Timezone))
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
				update.SetReactivatedAt(now)
			}
		}
		if err := update.Exec(ctx); err != nil {
			return err
		}
		changes = append(changes, fmt.Sprintf("Updated Person %s (%s): %s", p.ID, p.Name, strings.Join(fields, ", ")))
	}
	slices.Sort(changes)
	audit.AddDetails(ctx, changes...)
	return nil
}

// Directory returns the People shown on the Admin sync page.
func (s *Syncer) Directory(ctx context.Context) ([]*ent.Person, error) {
	return s.ent.Person.Query().Order(ent.Asc(person.FieldName)).All(ctx)
}
