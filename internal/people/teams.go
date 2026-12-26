// Team tree, Team leads, memberships and HR Attributes. Every change to them
// goes through Service, which keeps the tree valid: Team names are unique, a
// Team is never moved under itself or one of its sub-Teams, and only empty
// Teams are deleted.

package people

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/devuo/opendx/internal/db"
	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/hrattribute"
	"github.com/devuo/opendx/internal/ent/person"
	"github.com/devuo/opendx/internal/ent/team"
)

// Errors from changes to Teams, memberships and HR Attributes.
var (
	// ErrNotFound means the Team or Person doesn't exist.
	ErrNotFound = errors.New("not found")
	// ErrInvalid means the input is malformed or refers to something that
	// doesn't exist.
	ErrInvalid = errors.New("invalid")
	// ErrConflict means the change would break the Team tree's rules.
	ErrConflict = errors.New("conflict")
)

// Team is a Team as shown to Admins.
type Team struct {
	ID   int
	Name string
	// Path is the Team's ancestors' names, top level first, then its own.
	Path []string
	// Lead is the Team lead, or nil.
	Lead     *Person
	ParentID *int
	Members  []Person
	Children []*Team
}

// Person is a Person with their Team and HR Attributes.
type Person struct {
	SlackUserID string
	Name        string
	Email       string
	Admin       bool
	Deactivated bool
	// Team is the Team the Person belongs to, or nil.
	Team *TeamRef
	// Attributes are the HR Attributes, sorted by key.
	Attributes []Attribute
}

// TeamRef names a Team.
type TeamRef struct {
	ID   int
	Name string
	Path []string
}

// Attribute is one HR Attribute.
type Attribute struct {
	Key   string
	Value string
}

// Tree returns every top-level Team with its sub-Teams, sorted by name. Only
// IDs, names, paths and leads are filled in.
func (s *Service) Tree(ctx context.Context) ([]*Team, error) {
	all, err := db.Client(ctx, s.ent).Team.Query().WithLead().Order(ent.Asc(team.FieldName)).All(ctx)
	if err != nil {
		return nil, err
	}
	nodes := make(map[int]*Team, len(all))
	for _, t := range all {
		nodes[t.ID] = &Team{ID: t.ID, Name: t.Name, ParentID: t.ParentID, Lead: teamLead(t)}
	}
	var roots []*Team
	for _, t := range all {
		n := nodes[t.ID]
		if t.ParentID == nil {
			roots = append(roots, n)
		} else {
			nodes[*t.ParentID].Children = append(nodes[*t.ParentID].Children, n)
		}
	}
	var fill func(ns []*Team, path []string)
	fill = func(ns []*Team, path []string) {
		for _, n := range ns {
			n.Path = append(append([]string(nil), path...), n.Name)
			fill(n.Children, n.Path)
		}
	}
	fill(roots, nil)
	return roots, nil
}

// Flatten lists the Teams of a tree depth first.
func Flatten(tree []*Team) []*Team {
	var out []*Team
	var walk func([]*Team)
	walk = func(ns []*Team) {
		for _, n := range ns {
			out = append(out, n)
			walk(n.Children)
		}
	}
	walk(tree)
	return out
}

// Team returns one Team with its lead, members and sub-Teams.
func (s *Service) Team(ctx context.Context, id int) (*Team, error) {
	t, err := db.Client(ctx, s.ent).Team.Query().Where(team.ID(id)).
		WithLead().
		WithMembers(func(q *ent.PersonQuery) { q.Order(ent.Asc(person.FieldName)) }).
		WithChildren(func(q *ent.TeamQuery) { q.Order(ent.Asc(team.FieldName)) }).
		Only(ctx)
	if ent.IsNotFound(err) {
		return nil, fmt.Errorf("%w: Team %d", ErrNotFound, id)
	}
	if err != nil {
		return nil, err
	}
	path, err := s.path(ctx, t)
	if err != nil {
		return nil, err
	}
	out := &Team{ID: t.ID, Name: t.Name, Path: path, ParentID: t.ParentID}
	out.Lead = teamLead(t)
	for _, m := range t.Edges.Members {
		out.Members = append(out.Members, Person{SlackUserID: m.SlackUserID, Name: m.Name, Email: m.Email, Deactivated: m.Deactivated})
	}
	for _, c := range t.Edges.Children {
		out.Children = append(out.Children, &Team{ID: c.ID, Name: c.Name, Path: append(append([]string(nil), path...), c.Name)})
	}
	return out, nil
}

func teamLead(t *ent.Team) *Person {
	l := t.Edges.Lead
	if l == nil {
		return nil
	}
	return &Person{SlackUserID: l.SlackUserID, Name: l.Name, Email: l.Email, Deactivated: l.Deactivated}
}

// path returns the names from the top-level Team down to t.
func (s *Service) path(ctx context.Context, t *ent.Team) ([]string, error) {
	path := []string{t.Name}
	for t.ParentID != nil {
		var err error
		t, err = db.Client(ctx, s.ent).Team.Get(ctx, *t.ParentID)
		if err != nil {
			return nil, err
		}
		path = append([]string{t.Name}, path...)
	}
	return path, nil
}

// CreateTeam adds a Team under parentID, or at the top level if parentID is
// nil, and returns its ID.
func (s *Service) CreateTeam(ctx context.Context, name string, parentID *int) (int, error) {
	name, err := teamName(name)
	if err != nil {
		return 0, err
	}
	if parentID != nil {
		if err := s.teamExists(ctx, *parentID); err != nil {
			return 0, err
		}
	}
	t, err := db.Client(ctx, s.ent).Team.Create().SetName(name).SetNillableParentID(parentID).Save(ctx)
	if ent.IsConstraintError(err) {
		return 0, nameTaken(name)
	}
	if err != nil {
		return 0, err
	}
	return t.ID, nil
}

// RenameTeam changes a Team's name.
func (s *Service) RenameTeam(ctx context.Context, id int, name string) error {
	name, err := teamName(name)
	if err != nil {
		return err
	}
	err = db.Client(ctx, s.ent).Team.UpdateOneID(id).SetName(name).Exec(ctx)
	switch {
	case ent.IsNotFound(err):
		return fmt.Errorf("%w: Team %d", ErrNotFound, id)
	case ent.IsConstraintError(err):
		return nameTaken(name)
	}
	return err
}

// MoveTeam puts a Team under parentID, or at the top level if parentID is
// nil. Moving a Team under itself or one of its sub-Teams is refused.
func (s *Service) MoveTeam(ctx context.Context, id int, parentID *int) error {
	return s.tx(ctx, func(tx *ent.Tx) error {
		if _, err := tx.Team.Get(ctx, id); ent.IsNotFound(err) {
			return fmt.Errorf("%w: Team %d", ErrNotFound, id)
		} else if err != nil {
			return err
		}
		// Walk up from the new parent: reaching the Team means the new
		// parent is the Team itself or one of its descendants.
		for at := parentID; at != nil; {
			if *at == id {
				return fmt.Errorf("%w: a Team can't be moved under itself or one of its sub-Teams", ErrConflict)
			}
			p, err := tx.Team.Get(ctx, *at)
			if ent.IsNotFound(err) {
				return fmt.Errorf("%w: no Team %d", ErrInvalid, *at)
			} else if err != nil {
				return err
			}
			at = p.ParentID
		}
		u := tx.Team.UpdateOneID(id)
		if parentID == nil {
			u.ClearParentID()
		} else {
			u.SetParentID(*parentID)
		}
		return u.Exec(ctx)
	})
}

// DeleteTeam removes a Team. A Team that still has members or sub-Teams is
// refused.
func (s *Service) DeleteTeam(ctx context.Context, id int) error {
	return s.tx(ctx, func(tx *ent.Tx) error {
		t, err := tx.Team.Get(ctx, id)
		if ent.IsNotFound(err) {
			return fmt.Errorf("%w: Team %d", ErrNotFound, id)
		} else if err != nil {
			return err
		}
		members, err := t.QueryMembers().Count(ctx)
		if err != nil {
			return err
		}
		children, err := t.QueryChildren().Count(ctx)
		if err != nil {
			return err
		}
		if members > 0 || children > 0 {
			return fmt.Errorf("%w: %s still has %d member(s) and %d sub-Team(s); only empty Teams can be deleted", ErrConflict, t.Name, members, children)
		}
		return tx.Team.DeleteOneID(id).Exec(ctx)
	})
}

// SetTeamLead links the Person with slackUserID to the Team as its Team lead.
// An empty slackUserID clears the Team lead.
func (s *Service) SetTeamLead(ctx context.Context, teamID int, slackUserID string) error {
	if err := s.teamExists(ctx, teamID); err != nil {
		if errors.Is(err, ErrInvalid) {
			return fmt.Errorf("%w: Team %d", ErrNotFound, teamID)
		}
		return err
	}
	u := db.Client(ctx, s.ent).Team.UpdateOneID(teamID)
	if slackUserID == "" {
		u.ClearLeadID()
	} else {
		p, err := db.Client(ctx, s.ent).Person.Query().Where(person.SlackUserID(slackUserID)).Only(ctx)
		if ent.IsNotFound(err) {
			return fmt.Errorf("%w: no Person with Slack user ID %q", ErrInvalid, slackUserID)
		} else if err != nil {
			return err
		}
		u.SetLeadID(p.ID)
	}
	return u.Exec(ctx)
}

// People returns every Person, sorted by name, with their Team and HR
// Attributes.
func (s *Service) People(ctx context.Context) ([]Person, error) {
	ps, err := db.Client(ctx, s.ent).Person.Query().Order(ent.Asc(person.FieldName)).WithHrAttributes().All(ctx)
	if err != nil {
		return nil, err
	}
	refs, err := s.teamRefs(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Person, len(ps))
	for i, p := range ps {
		out[i] = toPerson(p, refs)
	}
	return out, nil
}

// Person returns one Person with their Team and HR Attributes.
func (s *Service) Person(ctx context.Context, slackUserID string) (*Person, error) {
	p, err := db.Client(ctx, s.ent).Person.Query().Where(person.SlackUserID(slackUserID)).WithHrAttributes().Only(ctx)
	if ent.IsNotFound(err) {
		return nil, fmt.Errorf("%w: Person %q", ErrNotFound, slackUserID)
	} else if err != nil {
		return nil, err
	}
	refs, err := s.teamRefs(ctx)
	if err != nil {
		return nil, err
	}
	out := toPerson(p, refs)
	return &out, nil
}

// AssignTeam puts the Person in the Team, replacing any Team they were in. A
// nil teamID takes them out of their Team.
func (s *Service) AssignTeam(ctx context.Context, slackUserID string, teamID *int) error {
	p, err := s.personID(ctx, slackUserID)
	if err != nil {
		return err
	}
	if teamID != nil {
		if err := s.teamExists(ctx, *teamID); err != nil {
			return err
		}
	}
	u := db.Client(ctx, s.ent).Person.UpdateOneID(p)
	if teamID == nil {
		u.ClearTeamID()
	} else {
		u.SetTeamID(*teamID)
	}
	return u.Exec(ctx)
}

// SetAttribute sets the Person's HR Attribute key to value, replacing any
// value it had. An empty value removes the Attribute.
func (s *Service) SetAttribute(ctx context.Context, slackUserID, key, value string) error {
	key, value = strings.TrimSpace(key), strings.TrimSpace(value)
	if key == "" {
		return fmt.Errorf("%w: an HR Attribute needs a name", ErrInvalid)
	}
	p, err := s.personID(ctx, slackUserID)
	if err != nil {
		return err
	}
	return s.tx(ctx, func(tx *ent.Tx) error {
		if _, err := tx.HRAttribute.Delete().Where(hrattribute.PersonID(p), hrattribute.Key(key)).Exec(ctx); err != nil {
			return err
		}
		if value == "" {
			return nil
		}
		return tx.HRAttribute.Create().SetPersonID(p).SetKey(key).SetValue(value).Exec(ctx)
	})
}

func (s *Service) personID(ctx context.Context, slackUserID string) (int, error) {
	id, err := db.Client(ctx, s.ent).Person.Query().Where(person.SlackUserID(slackUserID)).OnlyID(ctx)
	if ent.IsNotFound(err) {
		return 0, fmt.Errorf("%w: Person %q", ErrNotFound, slackUserID)
	}
	return id, err
}

func (s *Service) teamExists(ctx context.Context, id int) error {
	ok, err := db.Client(ctx, s.ent).Team.Query().Where(team.ID(id)).Exist(ctx)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w: no Team %d", ErrInvalid, id)
	}
	return nil
}

func (s *Service) teamRefs(ctx context.Context) (map[int]TeamRef, error) {
	tree, err := s.Tree(ctx)
	if err != nil {
		return nil, err
	}
	refs := map[int]TeamRef{}
	for _, t := range Flatten(tree) {
		refs[t.ID] = TeamRef{ID: t.ID, Name: t.Name, Path: t.Path}
	}
	return refs, nil
}

func toPerson(p *ent.Person, refs map[int]TeamRef) Person {
	out := Person{SlackUserID: p.SlackUserID, Name: p.Name, Email: p.Email, Admin: p.Admin, Deactivated: p.Deactivated}
	if p.TeamID != nil {
		if r, ok := refs[*p.TeamID]; ok {
			out.Team = &r
		}
	}
	for _, a := range p.Edges.HrAttributes {
		out.Attributes = append(out.Attributes, Attribute{Key: a.Key, Value: a.Value})
	}
	sort.Slice(out.Attributes, func(i, j int) bool { return out.Attributes[i].Key < out.Attributes[j].Key })
	return out
}

func teamName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("%w: a Team needs a name", ErrInvalid)
	}
	return name, nil
}

func nameTaken(name string) error {
	return fmt.Errorf("%w: there is already a Team called %q", ErrConflict, name)
}
