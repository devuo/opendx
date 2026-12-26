package survey

import (
	"context"
	"fmt"

	"github.com/devuo/opendx/internal/db"
	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/person"
	"github.com/devuo/opendx/internal/ent/team"
	"github.com/devuo/opendx/internal/scoring"
)

type PopulationEntry struct {
	PersonID   int
	TeamID     int
	PersonName string
	TeamName   string
}

var ErrInsufficientPopulation = fmt.Errorf("A Snapshot needs at least %d active People with a Team.", scoring.MinimumGroupSize)

type TeamSize struct {
	Name     string `json:"name"`
	Eligible int    `json:"eligible"`
}

type Eligibility struct {
	Eligible    int               `json:"eligible"`
	WithoutTeam int               `json:"without_team"`
	CanSchedule bool              `json:"can_schedule"`
	SmallTeams  []TeamSize        `json:"small_teams"`
	Population  []PopulationEntry `json:"-"`
}

// SnapshotEligibility reports who would be included if the Snapshot opened now.
// A small Team cannot reach the Minimum group size, but does not prevent
// publication of results for the organization.
func (s *Service) SnapshotEligibility(ctx context.Context) (Eligibility, error) {
	c := db.Client(ctx, s.ent)
	population, err := snapshotPopulation(ctx, c)
	if err != nil {
		return Eligibility{}, err
	}
	withoutTeam, err := c.Person.Query().Where(person.Deactivated(false), person.Not(person.HasTeam())).Count(ctx)
	if err != nil {
		return Eligibility{}, err
	}
	teams, err := c.Team.Query().Order(ent.Asc(team.FieldName)).All(ctx)
	if err != nil {
		return Eligibility{}, err
	}

	// Results filters include a Team's descendants.
	parents := make(map[int]int)
	for _, t := range teams {
		if t.ParentID != nil {
			parents[t.ID] = *t.ParentID
		}
	}
	sizes := make(map[int]int)
	for _, p := range population {
		for id := p.TeamID; id != 0; id = parents[id] {
			sizes[id]++
		}
	}
	small := []TeamSize{}
	for _, t := range teams {
		if sizes[t.ID] < scoring.MinimumGroupSize {
			small = append(small, TeamSize{Name: t.Name, Eligible: sizes[t.ID]})
		}
	}
	return Eligibility{
		Population: population, Eligible: len(population), WithoutTeam: withoutTeam,
		CanSchedule: len(population) >= scoring.MinimumGroupSize, SmallTeams: small,
	}, nil
}

func eligiblePeople(c *ent.Client) *ent.PersonQuery {
	return c.Person.Query().Where(person.Deactivated(false), person.HasTeam())
}

func snapshotPopulation(ctx context.Context, c *ent.Client) ([]PopulationEntry, error) {
	people, err := eligiblePeople(c).
		WithTeam().
		Order(ent.Asc(person.FieldName, person.FieldID)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	population := make([]PopulationEntry, 0, len(people))
	for _, p := range people {
		population = append(population, PopulationEntry{
			PersonID: p.ID, TeamID: p.Edges.Team.ID, PersonName: p.Name, TeamName: p.Edges.Team.Name,
		})
	}
	return population, nil
}
