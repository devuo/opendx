package results

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/schema"
	"github.com/devuo/opendx/internal/scoring"
)

var ErrDriverNotFound = errors.New("Driver not in this Snapshot")

// DriverDetail covers one Driver in one published Snapshot. Trends and vote
// ranks cover the published Snapshots up to and including it, matched by the
// question's key.
type DriverDetail struct {
	Snapshot              Snapshot
	Key, Name, SurveyItem string
	Score                 *PublishedScore
	Distribution          *Distribution
	Trend                 []DriverTrendPoint
	BreakdownBaseline     *Snapshot // the older Snapshot Team deltas compare against
	Breakdowns            []TeamBreakdown
	VoteRanks             []RankedDriver
	VoteSnapshots         []Snapshot
	RelatedWorkflows      []Workflow
	Comments              []Comment
}

// Distribution holds Bad, So-so and Good percentages and the average rating.
type Distribution struct {
	Bad, SoSo, Good, Average float64
}

// A nil Distribution on an asked point means it was suppressed.
type DriverTrendPoint struct {
	Snapshot     Snapshot
	Asked        bool
	Distribution *Distribution
}

// TeamBreakdown covers a Team and its sub-Teams. Teams with fewer Responses
// covering the Driver than the Minimum group size are left out.
type TeamBreakdown struct {
	Name       string
	Depth      int
	Score      *PublishedScore
	Comparison *DriverComparison // nil when the Team was not listed in the baseline
	Votes      *int              // Votes whose Comments the caller can see; nil when subtracting it from another row could single out Voters
}

// Ranks line up with VoteSnapshots; 0 means unranked or not asked.
type RankedDriver struct {
	Key, Name string
	Ranks     []int
}

type publishedSnapshot struct {
	row       *ent.Snapshot
	responses []*ent.Response
}

func (p publishedSnapshot) driver(key string) (schema.SnapshotQuestion, bool) {
	for _, q := range p.row.Questions {
		if q.Kind == "driver" && q.Key == key {
			return q, true
		}
	}
	return schema.SnapshotQuestion{}, false
}

// Driver returns the detail view of one Driver.
func (s *Service) Driver(ctx context.Context, callerID, snapshotID int, key string) (DriverDetail, error) {
	var detail DriverDetail
	history, callerTeam, err := s.publishedHistory(ctx, callerID, snapshotID)
	if err != nil {
		return detail, err
	}
	current := history[len(history)-1]
	question, ok := current.driver(key)
	if !ok {
		return detail, ErrDriverNotFound
	}
	detail.Snapshot = Snapshot{ID: current.row.ID, SendDate: current.row.SendDate}
	detail.Key, detail.Name, detail.SurveyItem = key, question.Name, question.SurveyItem
	detail.RelatedWorkflows = current.relatedWorkflows(question)

	ratings := driverRatings(current.responses)[key]
	if score := scoring.Driver(ratings); !score.Suppressed {
		detail.Score = &PublishedScore{Value: score.Value, SampleSize: score.SampleSize}
	}
	detail.Distribution = distribution(ratings)

	names := make(map[string]string)
	var order []string
	for i, past := range history {
		point := DriverTrendPoint{Snapshot: Snapshot{ID: past.row.ID, SendDate: past.row.SendDate}}
		if _, ok := past.driver(key); ok {
			point.Asked = true
			point.Distribution = distribution(driverRatings(past.responses)[key])
		}
		detail.Trend = append(detail.Trend, point)
		detail.VoteSnapshots = append(detail.VoteSnapshots, point.Snapshot)
		for _, q := range past.row.Questions {
			if q.Kind != "driver" {
				continue
			}
			if _, seen := names[q.Key]; !seen {
				order = append(order, q.Key)
			}
			names[q.Key] = q.Name
		}
		for driverKey, rank := range voteRanks(past.row.Questions, past.responses) {
			if rank == 0 {
				continue // unranked: no Votes
			}
			index := slices.IndexFunc(detail.VoteRanks, func(r RankedDriver) bool { return r.Key == driverKey })
			if index < 0 {
				detail.VoteRanks = append(detail.VoteRanks, RankedDriver{Key: driverKey, Ranks: make([]int, len(history))})
				index = len(detail.VoteRanks) - 1
			}
			detail.VoteRanks[index].Ranks[i] = rank
		}
	}
	for i := range detail.VoteRanks {
		detail.VoteRanks[i].Name = names[detail.VoteRanks[i].Key]
	}
	slices.SortFunc(detail.VoteRanks, func(a, b RankedDriver) int {
		return cmp.Compare(slices.Index(order, a.Key), slices.Index(order, b.Key))
	})

	var baseline *publishedSnapshot
	for i := len(history) - 2; i >= 0; i-- {
		if _, ok := history[i].driver(key); ok {
			baseline = &history[i]
			detail.BreakdownBaseline = &Snapshot{ID: baseline.row.ID, SendDate: baseline.row.SendDate}
			break
		}
	}
	visibleTeams, err := s.limitedCommentTeams(ctx, callerTeam)
	if err != nil {
		return detail, err
	}
	visible := func(resp *ent.Response) (schema.DriverVote, bool) {
		vote, ok := resp.DriverVotes[key]
		return vote, ok && (vote.Visibility == schema.CommentGlobal ||
			(vote.Visibility == schema.CommentLimited && visibleTeams[resp.Edges.Respondent.TeamID]))
	}
	rating := func(resp *ent.Response) (int, bool) {
		value, ok := resp.DriverRatings[key]
		return value, ok
	}
	counted := func(resp *ent.Response) bool {
		_, ok := visible(resp)
		return ok
	}
	detail.Breakdowns, err = s.breakdowns(ctx, current, baseline, rating, counted)
	if err != nil {
		return detail, err
	}
	for _, resp := range current.responses {
		author := resp.Edges.Respondent
		if vote, ok := visible(resp); ok {
			detail.Comments = append(detail.Comments, Comment{Key: question.Key, Question: question.Name, Author: author.PersonName, Text: vote.Comment})
		}
	}
	return detail, nil
}

func distribution(ratings []int) *Distribution {
	d := scoring.DriverDistribution(ratings)
	if d.Suppressed {
		return nil
	}
	return &Distribution{Bad: d.Bad, SoSo: d.SoSo, Good: d.Good, Average: d.Average}
}

// teamForest is the current Team tree, plus the Teams recorded at open that
// have since been deleted, as top-level Teams. Children are sorted by name.
type teamForest struct {
	nodes map[int]*teamNode
	roots []int
}

func newTeamForest(teams []*ent.Team, responses []*ent.Response) teamForest {
	nodes := make(map[int]*teamNode)
	parents := make(map[int]int)
	for _, t := range teams {
		nodes[t.ID] = &teamNode{id: t.ID, name: t.Name}
		if t.ParentID != nil {
			parents[t.ID] = *t.ParentID
		}
	}
	for _, resp := range responses {
		r := resp.Edges.Respondent
		if _, ok := nodes[r.TeamID]; !ok {
			nodes[r.TeamID] = &teamNode{id: r.TeamID, name: r.TeamName}
		}
	}
	var roots []int
	for id := range nodes {
		if parent, ok := parents[id]; ok && nodes[parent] != nil {
			nodes[parent].children = append(nodes[parent].children, id)
		} else {
			roots = append(roots, id)
		}
	}
	byName := func(a, b int) int { return cmp.Or(cmp.Compare(nodes[a].name, nodes[b].name), cmp.Compare(a, b)) }
	for _, n := range nodes {
		slices.SortFunc(n.children, byName)
	}
	slices.SortFunc(roots, byName)
	return teamForest{nodes: nodes, roots: roots}
}

// subtree returns the IDs of a Team and all its sub-Teams.
func (f teamForest) subtree(id int) map[int]bool {
	ids := map[int]bool{id: true}
	queue := []int{id}
	for len(queue) > 0 {
		next := queue[0]
		queue = queue[1:]
		for _, child := range f.nodes[next].children {
			ids[child] = true
			queue = append(queue, child)
		}
	}
	return ids
}

// teamNode is a Team in the current tree, or a Team recorded at open that
// has since been deleted, which becomes a top-level Team.
type teamNode struct {
	id       int
	name     string
	children []int
}

// ratingOf reads one question's rating from a Response, if it was asked.
type ratingOf func(*ent.Response) (int, bool)

// breakdowns lists Team scores for one question. For Drivers, counted picks
// the Votes the caller can see the Comments of, since a Vote total next to
// named Comments could single out a Limited Vote; a nil counted leaves Votes
// out.
func (s *Service) breakdowns(ctx context.Context, current publishedSnapshot, baseline *publishedSnapshot, rating ratingOf, counted func(*ent.Response) bool) ([]TeamBreakdown, error) {
	teams, err := s.client.Team.Query().All(ctx)
	if err != nil {
		return nil, err
	}
	rows := teamRows(current, teams, rating, counted)
	if baseline == nil {
		return rowsOnly(rows), nil
	}
	// A delta reveals its baseline score, so it is shown only when the baseline
	// Snapshot's own Breakdowns tab already publishes that score.
	before := make(map[int]teamRow)
	for _, row := range teamRows(*baseline, teams, rating, counted) {
		before[row.id] = row
	}
	for i, row := range rows {
		prior, listed := before[row.id]
		if !listed {
			continue
		}
		rows[i].Comparison = &DriverComparison{}
		if row.Score != nil && prior.Score != nil {
			delta := row.Score.Value - prior.Score.Value
			rows[i].Comparison.Delta = &delta
		}
	}
	return rowsOnly(rows), nil
}

type teamRow struct {
	TeamBreakdown
	id int
}

func rowsOnly(rows []teamRow) []TeamBreakdown {
	out := make([]TeamBreakdown, len(rows))
	for i, row := range rows {
		out[i] = row.TeamBreakdown
	}
	return out
}

// teamRows lists the Teams in one Snapshot's Breakdowns, in tree order, with
// the scores and Vote counts that are safe to publish.
func teamRows(snap publishedSnapshot, teams []*ent.Team, rating ratingOf, counted func(*ent.Response) bool) []teamRow {
	forest := newTeamForest(teams, snap.responses)
	nodes, roots, subtree := forest.nodes, forest.roots, forest.subtree

	type node struct {
		row       teamRow
		children  []int // indices of listed sub-Teams
		votes     int
		responses int // Responses covering the Driver, the Vote cohort
		score     scoring.Score
	}
	var listed []node
	var walk func(id, depth int) int
	walk = func(id, depth int) int {
		ids := subtree(id)
		var ratings []int
		votes := 0
		for _, resp := range snap.responses {
			value, ok := rating(resp)
			if !ok || !ids[resp.Edges.Respondent.TeamID] {
				continue
			}
			ratings = append(ratings, value)
			if counted != nil && counted(resp) {
				votes++
			}
		}
		if len(ratings) < scoring.MinimumGroupSize {
			return -1 // its sub-Teams are smaller still
		}
		index := len(listed)
		listed = append(listed, node{
			row:   teamRow{id: id, TeamBreakdown: TeamBreakdown{Name: nodes[id].name, Depth: depth}},
			votes: votes, responses: len(ratings), score: scoring.Driver(ratings),
		})
		for _, child := range nodes[id].children {
			if c := walk(child, depth+1); c >= 0 {
				listed[index].children = append(listed[index].children, c)
			}
		}
		return index
	}
	var top []int
	for _, root := range roots {
		if i := walk(root, 0); i >= 0 {
			top = append(top, i)
		}
	}

	children := make([][]int, len(listed))
	sizes := make([]int, len(listed))
	shown := make([]bool, len(listed))
	for i, n := range listed {
		children[i] = n.children
		sizes[i] = n.score.SampleSize
		shown[i] = !n.score.Suppressed
	}
	applicable := 0
	for _, resp := range snap.responses {
		if value, ok := rating(resp); ok && !notApplicable(value) {
			applicable++
		}
	}
	suppressDifferences(top, children, sizes, shown, applicable)
	// Vote counts get the same protection over their cohort. There is no
	// whole-Snapshot check: only Votes the caller can see are counted, and the
	// Snapshot-wide total of those is the visible Comment count, each Comment
	// already shown with its author.
	votesShown := make([]bool, len(listed))
	for i, n := range listed {
		sizes[i] = n.responses
		votesShown[i] = true
	}
	suppressDifferences(top, children, sizes, votesShown, 0)
	rows := make([]teamRow, len(listed))
	for i, n := range listed {
		if votesShown[i] && counted != nil {
			n.row.Votes = &n.votes
		}
		if shown[i] {
			n.row.Score = &PublishedScore{Value: n.score.Value, SampleSize: n.score.SampleSize}
		}
		rows[i] = n.row
	}
	return rows
}

func notApplicable(rating int) bool { return rating < 1 || rating > 5 }

// suppressDifferences stops published scores from being subtracted to reveal
// fewer than the Minimum group size of ratings. A Team's published score minus
// its nearest published sub-Teams must cover none or at least three ratings,
// otherwise the Team's score is hidden. The same holds for the whole Snapshot,
// whose score is always shown, against the top-level Teams: there the smallest
// Team is hidden; a total of 0 skips that check. shown is updated in place.
func suppressDifferences(top []int, children [][]int, sizes []int, shown []bool, total int) {
	var nearest func(of []int) []int
	nearest = func(of []int) []int {
		var found []int
		for _, i := range of {
			if shown[i] {
				found = append(found, i)
			} else {
				found = append(found, nearest(children[i])...)
			}
		}
		return found
	}
	remainder := func(size int, parts []int) int {
		for _, i := range parts {
			size -= sizes[i]
		}
		return size
	}
	small := func(n int) bool { return n > 0 && n < scoring.MinimumGroupSize }
	for changed := true; changed; {
		changed = false
		for i := range shown {
			if shown[i] && small(remainder(sizes[i], nearest(children[i]))) {
				shown[i], changed = false, true
			}
		}
		if parts := nearest(top); len(parts) > 0 && small(remainder(total, parts)) {
			smallest := slices.MinFunc(parts, func(a, b int) int { return cmp.Compare(sizes[a], sizes[b]) })
			shown[smallest], changed = false, true
		}
	}
}
