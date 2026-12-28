package survey

import (
	"context"
	"errors"
	"math/rand/v2"
	"strconv"
	"strings"
	"time"

	"github.com/devuo/opendx/internal/ent"
	"github.com/devuo/opendx/internal/ent/person"
	"github.com/devuo/opendx/internal/ent/respondent"
	"github.com/devuo/opendx/internal/ent/response"
	"github.com/devuo/opendx/internal/ent/schema"
	"github.com/devuo/opendx/internal/ent/snapshot"
)

var (
	ErrSurveyUnavailable        = errors.New("No open Snapshot is available to you.")
	ErrDriverRatingsRequired    = errors.New("Choose one rating for each Driver.")
	ErrVotesRequired            = errors.New("Choose 1 to 3 Drivers, and provide a Comment and visibility for each Vote.")
	ErrAttributeAnswersRequired = errors.New("Choose one option for each Attribute.")
	ErrOutcomesRequired         = errors.New("Choose one answer for each Outcome.")
	ErrCSATRequired             = errors.New("Choose one rating for each CSAT item, and a visibility for each Comment.")
	ErrCSATCommentConfirmation  = errors.New("Confirm that your Comment could reveal your self-reported Attribute answer, or clear the Comment to continue.")
	ErrAllocationTotal          = errors.New("Split each Allocation question into whole percentages that total 100%, or choose Not applicable.")
	ErrWorkflowsRequired        = errors.New("Choose one answer for each question.")
)

type SurveyProgress struct {
	SnapshotID       int
	TeamName         string
	Done             bool
	Drivers          []schema.SnapshotQuestion
	Ratings          map[string]int
	RatingsSaved     bool
	Attributes       []schema.SnapshotQuestion
	AttributeAnswers map[string]int
	Votes            map[string]schema.DriverVote
	Outcomes         []schema.SnapshotQuestion
	OutcomeAnswers   map[string]float64
	Workflows        []schema.SnapshotQuestion
	// CSAT holds the CSAT items whose Audience includes the Respondent.
	CSAT         []schema.SnapshotQuestion
	CSATRatings  map[string]int
	CSATComments map[string]schema.CSATComment
	// CSATSaved says whether every CSAT item in CSAT has a saved rating.
	CSATSaved   bool
	Allocations []schema.SnapshotQuestion
	// AllocationAnswers holds the saved Allocations, or nil until they are saved.
	AllocationAnswers map[string]schema.AllocationAnswer
}

func (s *Service) Progress(ctx context.Context, personID, snapshotID int) (SurveyProgress, error) {
	row, err := surveyRespondent(ctx, s.ent, personID, snapshotID, true)
	if err != nil {
		return SurveyProgress{}, err
	}
	if row.Edges.Response != nil {
		return SurveyProgress{SnapshotID: row.SnapshotID, Done: true}, nil
	}
	csat := csatFor(row)
	return SurveyProgress{
		SnapshotID: row.SnapshotID, TeamName: row.TeamName, Drivers: driversFor(row), Ratings: row.DraftDriverRatings, RatingsSaved: ratingsSaved(row),
		Attributes: attributeQuestions(row.Edges.Snapshot), AttributeAnswers: row.DraftAttributes,
		Votes: row.DraftDriverVotes, Outcomes: outcomesFor(row), OutcomeAnswers: row.DraftOutcomeAnswers,
		Workflows: questionsFor(row, "workflow"),
		CSAT:      csat, CSATRatings: row.DraftCsatRatings, CSATComments: row.DraftCsatComments,
		CSATSaved:   csatSaved(row, csat),
		Allocations: questionsFor(row, "allocation"), AllocationAnswers: savedAllocations(row),
	}, nil
}

// csatFor returns the CSAT items whose frozen Audience includes the
// Respondent, using their Snapshot Team, saved self-reported Attribute
// answers and current HR Attributes.
func csatFor(row *ent.Respondent) []schema.SnapshotQuestion {
	hr := make(map[string]string)
	if row.Edges.Person != nil {
		for _, attribute := range row.Edges.Person.Edges.HrAttributes {
			hr[attribute.Key] = attribute.Value
		}
	}
	var items []schema.SnapshotQuestion
	for _, q := range questionsFor(row, "csat") {
		if inAudience(q.Audience, row.TeamID, row.DraftAttributes, hr) {
			items = append(items, q)
		}
	}
	return items
}

func csatSaved(row *ent.Respondent, items []schema.SnapshotQuestion) bool {
	if row.DraftCsatRatings == nil {
		return false
	}
	for _, item := range items {
		if _, ok := row.DraftCsatRatings[item.Key]; !ok {
			return false
		}
	}
	return true
}

// NeedsCSAT says whether the Respondent has CSAT items to rate.
func (p SurveyProgress) NeedsCSAT() bool {
	return len(p.CSAT) > 0
}

// SaveCSAT saves a rating for every CSAT item the Respondent is asked, and
// the optional Comments. A blank Comment is no Comment. A named Comment on
// an item with a self-reported Attribute Audience requires confirmation.
func (s *Service) SaveCSAT(ctx context.Context, personID, snapshotID int, answers map[string][]string, comments map[string]schema.CSATComment, confirmed map[string]bool) error {
	return s.withTx(ctx, func(tx *ent.Tx) error {
		row, err := surveyRespondent(ctx, tx.Client(), personID, snapshotID, true)
		if err != nil || row.Edges.Response != nil {
			return err
		}
		if !ratingsSaved(row) {
			return ErrDriverRatingsRequired
		}
		items := csatFor(row)
		if len(answers) != len(items) {
			return ErrCSATRequired
		}
		ratings := make(map[string]int, len(items))
		saved := make(map[string]schema.CSATComment)
		for _, item := range items {
			rating, ok := questionOption(item, answers[item.Key])
			if !ok {
				return ErrCSATRequired
			}
			ratings[item.Key] = rating
			comment, ok := comments[item.Key]
			if !ok {
				continue
			}
			comment.Comment = strings.TrimSpace(comment.Comment)
			if comment.Comment == "" {
				continue
			}
			if comment.Visibility != schema.CommentGlobal && comment.Visibility != schema.CommentLimited {
				return ErrCSATRequired
			}
			if CSATCommentNeedsConfirmation(item) && !confirmed[item.Key] {
				return ErrCSATCommentConfirmation
			}
			saved[item.Key] = comment
		}
		for key := range comments {
			if _, asked := ratings[key]; !asked {
				return ErrCSATRequired
			}
		}
		return row.Update().SetDraftCsatRatings(ratings).SetDraftCsatComments(saved).Exec(ctx)
	})
}

// NeedsWorkflows says whether the survey ends with the Workflows step. Without
// it, the Outcomes step finishes the survey.
func (p SurveyProgress) NeedsWorkflows() bool {
	return len(p.Workflows) > 0
}

// OutcomesSaved says whether the Outcomes step has been saved for the
// Workflows step that follows it.
func (p SurveyProgress) OutcomesSaved() bool {
	return p.OutcomeAnswers != nil && len(p.OutcomeAnswers) == len(p.Outcomes)
}

func attributeQuestions(snapshot *ent.Snapshot) []schema.SnapshotQuestion {
	var attributes []schema.SnapshotQuestion
	for _, question := range snapshot.Questions {
		if question.Kind == "attribute" {
			attributes = append(attributes, question)
		}
	}
	return attributes
}

// HasOpenSurvey is for invitations. A completed Respondent can still
// follow the original Snapshot link to see the confirmation.
func (s *Service) HasOpenSurvey(ctx context.Context, personID int) (bool, error) {
	return openRespondents(s.ent, personID).Where(respondent.Not(respondent.HasResponse())).Exist(ctx)
}

func openRespondents(c *ent.Client, personID int) *ent.RespondentQuery {
	return c.Respondent.Query().Where(respondent.PersonIDEQ(personID),
		respondent.HasSnapshotWith(snapshot.StateEQ(snapshot.StateOpen)))
}

func surveyRespondent(ctx context.Context, c *ent.Client, personID, snapshotID int, includeCompleted bool) (*ent.Respondent, error) {
	q := openRespondents(c, personID)
	if snapshotID != 0 {
		if includeCompleted {
			// A direct link still confirms a Response after the Snapshot closes.
			q = c.Respondent.Query().Where(respondent.PersonIDEQ(personID), respondent.Or(
				respondent.HasSnapshotWith(snapshot.StateEQ(snapshot.StateOpen)),
				respondent.And(respondent.HasSnapshotWith(snapshot.StateEQ(snapshot.StateClosed)), respondent.HasResponse()),
			))
		}
		q.Where(respondent.SnapshotIDEQ(snapshotID))
	}
	row, err := q.WithSnapshot().WithPerson(func(q *ent.PersonQuery) {
		q.Select(person.FieldID).WithHrAttributes()
	}).WithResponse(func(q *ent.ResponseQuery) { q.Select(response.FieldID) }).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, ErrSurveyUnavailable
	}
	return row, err
}

// questionsFor returns the frozen questions of one kind.
func questionsFor(row *ent.Respondent, kind string) []schema.SnapshotQuestion {
	var questions []schema.SnapshotQuestion
	for _, q := range row.Edges.Snapshot.Questions {
		if q.Kind == kind {
			questions = append(questions, q)
		}
	}
	return questions
}

func outcomesFor(row *ent.Respondent) []schema.SnapshotQuestion {
	return questionsFor(row, "outcome")
}

// driversFor uses the frozen configuration and a stable shuffle so reloading
// the step or resuming on another device keeps the Respondent's order.
func driversFor(row *ent.Respondent) []schema.SnapshotQuestion {
	drivers := questionsFor(row, "driver")
	rng := rand.New(rand.NewPCG(uint64(row.ID), uint64(row.SnapshotID)))
	rng.Shuffle(len(drivers), func(i, j int) { drivers[i], drivers[j] = drivers[j], drivers[i] })
	return drivers
}

// Drafts saved before all questions were shown may need additional answers.
func ratingsSaved(row *ent.Respondent) bool {
	return row.DraftDriverRatings != nil &&
		len(row.DraftDriverRatings) == len(questionsFor(row, "driver")) &&
		len(row.DraftAttributes) == len(attributeQuestions(row.Edges.Snapshot))
}

type FinishOutcome struct {
	ResponseRecorded bool
	SnapshotClosed   bool
}

func (s *Service) SaveDriverRatings(ctx context.Context, personID, snapshotID int, answers, attributes map[string][]string) error {
	return s.withTx(ctx, func(tx *ent.Tx) error {
		row, err := surveyRespondent(ctx, tx.Client(), personID, snapshotID, true)
		if err != nil {
			return err
		}
		if row.Edges.Response != nil {
			return nil
		}
		drivers := driversFor(row)
		if len(answers) != len(drivers) {
			return ErrDriverRatingsRequired
		}
		ratings := make(map[string]int, len(drivers))
		for _, driver := range drivers {
			rating, ok := questionOption(driver, answers[driver.Key])
			if !ok {
				return ErrDriverRatingsRequired
			}
			ratings[driver.Key] = rating
		}
		questions := attributeQuestions(row.Edges.Snapshot)
		if len(attributes) != len(questions) {
			return ErrAttributeAnswersRequired
		}
		values := make(map[string]int, len(questions))
		for _, question := range questions {
			value, ok := questionOption(question, attributes[question.Key])
			if !ok {
				return ErrAttributeAnswersRequired
			}
			values[question.Key] = value
		}
		return row.Update().SetDraftDriverRatings(ratings).SetDraftAttributes(values).Exec(ctx)
	})
}

// questionOption is optionValue for questions whose options are whole numbers.
func questionOption(question schema.SnapshotQuestion, values []string) (int, bool) {
	value, ok := optionValue(question, values)
	return int(value), ok
}

// optionValue accepts exactly one answer that matches one of the question's options.
func optionValue(question schema.SnapshotQuestion, values []string) (float64, bool) {
	if len(values) != 1 {
		return 0, false
	}
	value, err := strconv.ParseFloat(values[0], 64)
	if err != nil {
		return 0, false
	}
	for _, option := range question.Options {
		if value == option.Value {
			return value, true
		}
	}
	return 0, false
}

// savedAllocations returns the draft Allocations if every Allocation question
// has an answer, and nil otherwise.
func savedAllocations(row *ent.Respondent) map[string]schema.AllocationAnswer {
	questions := questionsFor(row, "allocation")
	if len(questions) == 0 {
		return map[string]schema.AllocationAnswer{}
	}
	for _, question := range questions {
		if _, ok := row.DraftAllocations[question.Key]; !ok {
			return nil
		}
	}
	return row.DraftAllocations
}

// AllocationInput is one Allocation question's form input: a percentage per
// category (blank means 0), or Not applicable.
type AllocationInput struct {
	NotApplicable bool
	Percents      map[int]string
}

// SaveAllocations checks that each Allocation question is either Not
// applicable or split into whole percentages totalling 100, and saves them.
func (s *Service) SaveAllocations(ctx context.Context, personID, snapshotID int, inputs map[string]AllocationInput) error {
	return s.withTx(ctx, func(tx *ent.Tx) error {
		row, err := surveyRespondent(ctx, tx.Client(), personID, snapshotID, true)
		if err != nil || row.Edges.Response != nil {
			return err
		}
		if err := checkBeforeAllocations(row, csatFor(row)); err != nil {
			return err
		}
		questions := questionsFor(row, "allocation")
		if len(inputs) != len(questions) {
			return ErrAllocationTotal
		}
		answers := make(map[string]schema.AllocationAnswer, len(questions))
		for _, question := range questions {
			input, ok := inputs[question.Key]
			if !ok {
				return ErrAllocationTotal
			}
			answer, ok := allocationAnswer(question, input)
			if !ok {
				return ErrAllocationTotal
			}
			answers[question.Key] = answer
		}
		return row.Update().SetDraftAllocations(answers).Exec(ctx)
	})
}

func allocationAnswer(question schema.SnapshotQuestion, input AllocationInput) (schema.AllocationAnswer, bool) {
	if input.NotApplicable {
		return schema.AllocationAnswer{NotApplicable: true}, true
	}
	percents := make([]int, len(question.Options))
	total := 0
	for i, value := range input.Percents {
		if i < 0 || i >= len(percents) {
			return schema.AllocationAnswer{}, false
		}
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		percent, err := strconv.Atoi(value)
		if err != nil || percent < 0 || percent > 100 {
			return schema.AllocationAnswer{}, false
		}
		percents[i] = percent
		total += percent
	}
	return schema.AllocationAnswer{Percents: percents}, total == 100
}

// NeedsAllocations says whether the Snapshot asks Allocation questions.
func (p SurveyProgress) NeedsAllocations() bool {
	return len(p.Allocations) > 0
}

// NeedsVotes says whether the Respondent has Drivers to vote for.
func (p SurveyProgress) NeedsVotes() bool {
	return len(p.Drivers) > 0
}

func (s *Service) SaveVotes(ctx context.Context, personID, snapshotID int, votes map[string]schema.DriverVote) error {
	return s.withTx(ctx, func(tx *ent.Tx) error {
		row, err := surveyRespondent(ctx, tx.Client(), personID, snapshotID, true)
		if err != nil || row.Edges.Response != nil {
			return err
		}
		if !ratingsSaved(row) {
			return ErrDriverRatingsRequired
		}
		if len(votes) < 1 || len(votes) > 3 {
			return ErrVotesRequired
		}
		for key, vote := range votes {
			_, eligible := row.DraftDriverRatings[key]
			vote.Comment = strings.TrimSpace(vote.Comment)
			if !eligible || vote.Comment == "" || (vote.Visibility != schema.CommentGlobal && vote.Visibility != schema.CommentLimited) {
				return ErrVotesRequired
			}
			votes[key] = vote
		}
		return row.Update().SetDraftDriverVotes(votes).Exec(ctx)
	})
}

// SaveOutcomes saves the Outcome answers as a draft when Workflows follow them.
func (s *Service) SaveOutcomes(ctx context.Context, personID, snapshotID int, answers map[string][]string) error {
	return s.withTx(ctx, func(tx *ent.Tx) error {
		row, err := surveyRespondent(ctx, tx.Client(), personID, snapshotID, true)
		if err != nil || row.Edges.Response != nil {
			return err
		}
		if err := checkBeforeAllocations(row, csatFor(row)); err != nil {
			return err
		}
		if savedAllocations(row) == nil {
			return ErrAllocationTotal
		}
		values, err := answerValues(outcomesFor(row), answers, ErrOutcomesRequired)
		if err != nil {
			return err
		}
		return row.Update().SetDraftOutcomeAnswers(values).Exec(ctx)
	})
}

func checkBeforeAllocations(row *ent.Respondent, csat []schema.SnapshotQuestion) error {
	if !ratingsSaved(row) {
		return ErrDriverRatingsRequired
	}
	if len(row.DraftDriverRatings) > 0 && len(row.DraftDriverVotes) == 0 {
		return ErrVotesRequired
	}
	if len(csat) > 0 && !csatSaved(row, csat) {
		return ErrCSATRequired
	}
	return nil
}

// answerValues accepts exactly one valid answer to each question.
func answerValues(questions []schema.SnapshotQuestion, answers map[string][]string, missing error) (map[string]float64, error) {
	if len(answers) != len(questions) {
		return nil, missing
	}
	values := make(map[string]float64, len(questions))
	for _, question := range questions {
		value, ok := optionValue(question, answers[question.Key])
		if !ok {
			return nil, missing
		}
		values[question.Key] = value
	}
	return values, nil
}

// FinishSurvey saves the last step, records the Response, clears the draft
// and closes a fully answered Snapshot in one transaction. The last step is
// the Workflows when the Snapshot has any, with the Outcomes already saved;
// otherwise it is the Outcomes.
func (s *Service) FinishSurvey(ctx context.Context, personID, snapshotID int, outcomeAnswers, workflowAnswers map[string][]string, now time.Time) (FinishOutcome, error) {
	var outcome FinishOutcome
	err := s.withClosingTx(ctx, func(tx *ent.Tx) error {
		row, err := surveyRespondent(ctx, tx.Client(), personID, snapshotID, true)
		if err != nil || row.Edges.Response != nil {
			return err
		}
		csat := csatFor(row)
		if err := checkBeforeAllocations(row, csat); err != nil {
			return err
		}
		allocations := savedAllocations(row)
		if allocations == nil {
			return ErrAllocationTotal
		}
		outcomes, workflows := outcomesFor(row), questionsFor(row, "workflow")
		var outcomeValues, workflowValues map[string]float64
		if len(workflows) == 0 {
			if outcomeValues, err = answerValues(outcomes, outcomeAnswers, ErrOutcomesRequired); err != nil {
				return err
			}
		} else {
			outcomeValues = row.DraftOutcomeAnswers
			if len(outcomeValues) != len(outcomes) {
				return ErrOutcomesRequired
			}
			if workflowValues, err = answerValues(workflows, workflowAnswers, ErrWorkflowsRequired); err != nil {
				return err
			}
		}
		return recordResponse(ctx, tx, row, csat, outcomeValues, workflowValues, allocations, now, &outcome)
	})
	if err != nil {
		return FinishOutcome{}, err
	}
	return outcome, nil
}

func recordResponse(ctx context.Context, tx *ent.Tx, row *ent.Respondent, csat []schema.SnapshotQuestion, outcomes, workflows map[string]float64, allocations map[string]schema.AllocationAnswer, now time.Time, outcome *FinishOutcome) error {
	create := tx.Response.Create().SetRespondentID(row.ID).
		SetDriverRatings(row.DraftDriverRatings).SetAttributes(row.DraftAttributes).SetOutcomeAnswers(outcomes)
	if len(workflows) > 0 {
		create.SetWorkflowAnswers(workflows)
	}
	if len(allocations) > 0 {
		create.SetAllocationAnswers(allocations)
	}
	if len(row.DraftDriverVotes) > 0 {
		create.SetDriverVotes(row.DraftDriverVotes)
	}
	// Keep only the CSAT items the Respondent is asked now: changed
	// Attribute answers can take items out of their Audience.
	if len(csat) > 0 {
		ratings := make(map[string]int, len(csat))
		comments := make(map[string]schema.CSATComment)
		for _, item := range csat {
			ratings[item.Key] = row.DraftCsatRatings[item.Key]
			if comment, ok := row.DraftCsatComments[item.Key]; ok {
				comments[item.Key] = comment
			}
		}
		create.SetCsatRatings(ratings)
		if len(comments) > 0 {
			create.SetCsatComments(comments)
		}
	}
	if err := create.Exec(ctx); err != nil {
		return err
	}
	if err := row.Update().ClearDraftDriverRatings().
		ClearDraftAttributes().ClearDraftDriverVotes().
		ClearDraftOutcomeAnswers().ClearDraftCsatRatings().ClearDraftCsatComments().ClearDraftAllocations().Exec(ctx); err != nil {
		return err
	}
	outcome.ResponseRecorded = true
	pending, err := tx.Respondent.Query().
		Where(respondent.SnapshotIDEQ(row.SnapshotID), respondent.Not(respondent.HasResponse())).
		Exist(ctx)
	if err != nil || pending {
		return err
	}
	outcome.SnapshotClosed = true
	return closeSnapshot(ctx, tx, row.SnapshotID, now)
}
