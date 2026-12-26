// Package seed fills a database with fake data for local development and tests.
package seed

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/person"
)

// FakePerson is a made-up Person in the seeded Slack workspace.
type FakePerson struct {
	SlackUserID string
	Name        string
	Email       string
	// Team is the name of the Person's Team, or "" for none.
	Team string
	// Attributes are the Person's HR Attributes.
	Attributes map[string]string
}

// FakeTeam is a made-up Team in the seeded Team tree.
type FakeTeam struct {
	Name string
	// Parent is the parent Team's name, or "" for a top-level Team.
	Parent string
	// Lead is the index in People of the Team lead.
	Lead int
}

// Teams are the seeded Teams, parents before their sub-Teams.
var Teams = []FakeTeam{
	{Name: "Engineering", Lead: 0},
	{Name: "Platform", Parent: "Engineering", Lead: 1},
	{Name: "Product Engineering", Parent: "Engineering", Lead: 7},
	{Name: "Design", Lead: 14},
}

// People are the fake People the seed creates. The last two have no Team
// yet, like new hires.
var People = func() []FakePerson {
	names := []string{
		"Ada Moreno", "Ben Okafor", "Chloe Lindqvist", "Dev Raman", "Elif Kaya",
		"Felix Brandt", "Grace Achterberg", "Hiro Tanaka", "Ines Duarte", "Jonas Weber",
		"Kemi Adeyemi", "Liam Gallagher", "Maya Cohen", "Nils Eriksen", "Olga Petrova",
		"Pablo Ruiz", "Quinn Harper", "Rosa Bianchi", "Sam Whitfield", "Tara Singh",
	}
	levels := []string{"Junior", "Mid", "Senior", "Staff"}
	locations := []string{"Lisbon", "Berlin", "Remote"}
	people := make([]FakePerson, len(names))
	for i, n := range names {
		first, _, _ := strings.Cut(n, " ")
		p := FakePerson{
			SlackUserID: fmt.Sprintf("U%07d", i+1),
			Name:        n,
			Email:       strings.ToLower(first) + "@example.com",
		}
		switch {
		case i == 0:
			p.Team = "Engineering"
		case i <= 6:
			p.Team = "Platform"
		case i <= 13:
			p.Team = "Product Engineering"
		case i <= 17:
			p.Team = "Design"
		}
		if p.Team != "" {
			p.Attributes = map[string]string{"Level": levels[i%len(levels)], "Location": locations[i%len(locations)]}
		}
		people[i] = p
	}
	return people
}()

// Run adds fake data to an empty database and enables the seeded Admin in dev mode.
func Run(ctx context.Context, client *ent.Client, devAdmin bool, now time.Time) error {
	n, err := client.Person.Query().Count(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		if !devAdmin {
			return nil
		}
		hasAdmin, err := client.Person.Query().Where(person.Admin(true)).Exist(ctx)
		if err != nil || hasAdmin {
			return err
		}
		// Existing seed data predates the Admin flag. Match the seeded identity
		// before enabling it on an upgraded local database.
		first := People[0]
		return client.Person.Update().Where(
			person.SlackUserID(first.SlackUserID), person.Name(first.Name),
			person.Email(first.Email), person.Deactivated(false),
		).SetAdmin(true).Exec(ctx)
	}
	tx, err := client.Tx(ctx)
	if err != nil {
		return err
	}
	if err := create(ctx, tx.Client(), devAdmin, now); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

// create adds the seeded Teams, People, memberships, Team leads and HR
// Attributes to an empty database.
func create(ctx context.Context, client *ent.Client, devAdmin bool, now time.Time) error {
	teams := map[string]*ent.Team{}
	for _, t := range Teams {
		c := client.Team.Create().SetName(t.Name)
		if t.Parent != "" {
			c.SetParent(teams[t.Parent])
		}
		created, err := c.Save(ctx)
		if err != nil {
			return err
		}
		teams[t.Name] = created
	}
	people := make([]*ent.Person, len(People))
	for i, p := range People {
		c := client.Person.Create().SetSlackUserID(p.SlackUserID).SetName(p.Name).SetEmail(p.Email).SetAdmin(devAdmin && i == 0)
		if p.Team != "" {
			c.SetTeam(teams[p.Team])
		}
		created, err := c.Save(ctx)
		if err != nil {
			return err
		}
		people[i] = created
		for k, v := range p.Attributes {
			if err := client.HRAttribute.Create().SetPerson(created).SetKey(k).SetValue(v).Exec(ctx); err != nil {
				return err
			}
		}
	}
	for _, t := range Teams {
		if err := teams[t.Name].Update().SetLead(people[t.Lead]).Exec(ctx); err != nil {
			return err
		}
	}
	return createHistory(ctx, client, people, teams, now)
}
