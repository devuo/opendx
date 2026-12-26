package people

import (
	"context"
	"errors"
	"strings"

	"github.com/devuo/opendx/internal/clock"
	"github.com/devuo/opendx/internal/db"
	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/person"
)

var (
	// ErrNotAPerson means the Slack account isn't a Person in this
	// organization.
	ErrNotAPerson = errors.New("not a Person in this organization")
	// ErrDeactivated means the Person was deactivated in Slack.
	ErrDeactivated = errors.New("Person is deactivated")
	// ErrLastAdmin means the change would leave the organization with no
	// active Admin.
	ErrLastAdmin = errors.New("can't remove the last Admin")
)

// Identity is a Slack account as Sign in with Slack reports it.
type Identity struct {
	SlackUserID   string
	Name          string
	Email         string
	EmailVerified bool
}

// Service holds the rules about People: who can sign in and who is an Admin.
type Service struct {
	ent   *ent.Client
	clock clock.Clock
	// bootstrapAdminEmail is the email of the first Admin, or "".
	bootstrapAdminEmail string
}

// New returns a Service. bootstrapAdminEmail may be empty.
func New(client *ent.Client, c clock.Clock, bootstrapAdminEmail string) *Service {
	return &Service{ent: client, clock: c, bootstrapAdminEmail: strings.TrimSpace(bootstrapAdminEmail)}
}

// SignIn records a sign-in with Slack and returns the Person who signed in.
// People are matched by Slack user ID. A Slack account that isn't a Person is
// refused, except the bootstrap Admin, who is added. The bootstrap Admin
// becomes Admin on their first sign-in, if Slack has verified their email.
func (s *Service) SignIn(ctx context.Context, id Identity) (*ent.Person, error) {
	if id.SlackUserID == "" {
		return nil, ErrNotAPerson
	}
	isBootstrap := s.bootstrapAdminEmail != "" && id.EmailVerified &&
		strings.EqualFold(strings.TrimSpace(id.Email), s.bootstrapAdminEmail)
	now := s.clock.Now()

	var signedIn *ent.Person
	err := s.tx(ctx, func(tx *ent.Tx) error {
		p, err := tx.Person.Query().Where(person.SlackUserID(id.SlackUserID)).Only(ctx)
		switch {
		case ent.IsNotFound(err):
			if !isBootstrap {
				return ErrNotAPerson
			}
			signedIn, err = tx.Person.Create().
				SetSlackUserID(id.SlackUserID).
				SetName(id.Name).
				SetEmail(id.Email).
				SetAdmin(true).
				SetSignedInAt(now).
				Save(ctx)
			return err
		case err != nil:
			return err
		}
		if p.Deactivated {
			return ErrDeactivated
		}
		upd := p.Update().SetSignedInAt(now)
		if isBootstrap && p.SignedInAt == nil {
			upd.SetAdmin(true)
		}
		signedIn, err = upd.Save(ctx)
		return err
	})
	if err != nil {
		return nil, err
	}
	return signedIn, nil
}

// Active returns the active Person with the given Slack user ID. It returns
// ErrNotAPerson if there is none and ErrDeactivated if they were deactivated.
func (s *Service) Active(ctx context.Context, slackUserID string) (*ent.Person, error) {
	p, err := db.Client(ctx, s.ent).Person.Query().Where(person.SlackUserID(slackUserID)).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, ErrNotAPerson
	}
	if err != nil {
		return nil, err
	}
	if p.Deactivated {
		return nil, ErrDeactivated
	}
	return p, nil
}

// List returns every Person, by name.
func (s *Service) List(ctx context.Context) ([]*ent.Person, error) {
	return db.Client(ctx, s.ent).Person.Query().Order(ent.Asc(person.FieldName), ent.Asc(person.FieldSlackUserID)).All(ctx)
}

// SetAdmin gives or removes the Admin flag. It refuses to remove the last
// active Admin.
func (s *Service) SetAdmin(ctx context.Context, slackUserID string, admin bool) error {
	return s.tx(ctx, func(tx *ent.Tx) error {
		p, err := tx.Person.Query().Where(person.SlackUserID(slackUserID)).Only(ctx)
		if ent.IsNotFound(err) {
			return ErrNotAPerson
		}
		if err != nil {
			return err
		}
		if !admin && p.Admin {
			others, err := tx.Person.Query().Where(
				person.Admin(true),
				person.Deactivated(false),
				person.IDNEQ(p.ID),
			).Count(ctx)
			if err != nil {
				return err
			}
			if others == 0 {
				return ErrLastAdmin
			}
		}
		return p.Update().SetAdmin(admin).Exec(ctx)
	})
}

func (s *Service) tx(ctx context.Context, f func(*ent.Tx) error) error {
	return db.InTx(ctx, s.ent, func(_ context.Context, tx *ent.Tx) error {
		return f(tx)
	})
}
