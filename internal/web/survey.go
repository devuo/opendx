package web

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/devuo/opendx/internal/ent/schema"
	"github.com/devuo/opendx/internal/survey"
	"github.com/devuo/opendx/internal/web/views"
)

func (s *server) takeSurvey(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p := s.currentPerson(r)
	if p == nil {
		http.Redirect(w, r, signInURL("/login", r.URL.Path), http.StatusSeeOther)
		return
	}
	var id int
	if pathID := r.PathValue("id"); pathID != "" {
		id, _ = strconv.Atoi(pathID)
		if id <= 0 {
			http.NotFound(w, r)
			return
		}
	}
	ctx := r.Context()
	status := http.StatusOK
	var message string
	var ratings, attributes map[string][]string
	step := r.URL.Query().Get("step")
	var votes map[string]schema.DriverVote
	var outcomes, workflows, csat map[string][]string
	var csatComments map[string]schema.CSATComment
	csatConfirmed := make(map[string]bool)
	var allocations map[string]survey.AllocationInput
	if r.Method == http.MethodPost {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Invalid form", http.StatusBadRequest)
			return
		}
		var err error
		var outcome survey.FinishOutcome
		switch r.Pattern {
		case "POST /survey/{id}/votes":
			step = "votes"
			votes = make(map[string]schema.DriverVote)
			for _, key := range r.PostForm["vote"] {
				comment := r.PostForm["comment:"+key]
				visibility := r.PostForm["visibility:"+key]
				if _, exists := votes[key]; exists || len(comment) != 1 || len(visibility) != 1 {
					err = survey.ErrVotesRequired
					break
				}
				votes[key] = schema.DriverVote{Comment: comment[0], Visibility: visibility[0]}
			}
			if err == nil {
				err = s.Survey.SaveVotes(ctx, p.ID, id, votes)
			}
		case "POST /survey/{id}/csat":
			step = "csat"
			csat = surveyFields(r, "csat:")
			for key, values := range surveyFields(r, "confirm-comment:") {
				csatConfirmed[key] = len(values) == 1 && values[0] == "yes"
			}
			csatComments = make(map[string]schema.CSATComment)
			for key, comment := range surveyFields(r, "comment:") {
				visibility := r.PostForm["visibility:"+key]
				if len(comment) != 1 || len(visibility) > 1 {
					err = survey.ErrCSATRequired
					break
				}
				c := schema.CSATComment{Comment: comment[0], Visibility: schema.CommentGlobal}
				if len(visibility) == 1 {
					c.Visibility = visibility[0]
				}
				csatComments[key] = c
			}
			if err == nil {
				err = s.Survey.SaveCSAT(ctx, p.ID, id, csat, csatComments, csatConfirmed)
			}
		case "POST /survey/{id}/outcomes":
			step = "outcomes"
			outcomes = surveyFields(r, "outcome:")
			err = s.Survey.SaveOutcomes(ctx, p.ID, id, outcomes)
		case "POST /survey/{id}/finish":
			step = "outcomes"
			outcomes = surveyFields(r, "outcome:")
			workflows = surveyFields(r, "workflow:")
			outcome, err = s.Survey.FinishSurvey(ctx, p.ID, id, outcomes, workflows, s.Clock.Now())
			if errors.Is(err, survey.ErrWorkflowsRequired) {
				step = "workflows"
			}
		case "POST /survey/{id}/allocations":
			step = "allocations"
			allocations, err = allocationFields(r)
			if err == nil {
				err = s.Survey.SaveAllocations(ctx, p.ID, id, allocations)
			}
		case "POST /survey/{id}/ratings":
			step = "ratings"
			ratings = surveyFields(r, "driver:")
			attributes = surveyFields(r, "attribute:")
			err = s.Survey.SaveDriverRatings(ctx, p.ID, id, ratings, attributes)
		}
		switch {
		case err == nil:
			if outcome.ResponseRecorded {
				s.responsesReceived.Inc()
			}
			if outcome.SnapshotClosed && s.NotifySnapshotClosed != nil {
				s.NotifySnapshotClosed()
			}
			http.Redirect(w, r, views.SurveyURL(id), http.StatusSeeOther)
			return
		case errors.Is(err, survey.ErrDriverRatingsRequired), errors.Is(err, survey.ErrVotesRequired),
			errors.Is(err, survey.ErrAttributeAnswersRequired), errors.Is(err, survey.ErrOutcomesRequired),
			errors.Is(err, survey.ErrCSATRequired), errors.Is(err, survey.ErrCSATCommentConfirmation),
			errors.Is(err, survey.ErrAllocationTotal),
			errors.Is(err, survey.ErrWorkflowsRequired):
			status, message = http.StatusBadRequest, err.Error()
		default:
			s.surveyError(w, r, err)
			return
		}
	}
	progress, err := s.Survey.Progress(ctx, p.ID, id)
	if err != nil {
		s.surveyError(w, r, err)
		return
	}
	step = surveyStep(progress, step)
	if votes == nil {
		votes = progress.Votes
	}
	if ratings == nil {
		ratings = make(map[string][]string, len(progress.Ratings))
		for key, rating := range progress.Ratings {
			ratings[key] = []string{strconv.Itoa(rating)}
		}
	}
	if outcomes == nil {
		outcomes = make(map[string][]string, len(progress.OutcomeAnswers))
		for key, value := range progress.OutcomeAnswers {
			outcomes[key] = []string{strconv.FormatFloat(value, 'f', -1, 64)}
		}
	}
	if attributes == nil {
		attributes = make(map[string][]string, len(progress.AttributeAnswers))
		for key, value := range progress.AttributeAnswers {
			attributes[key] = []string{strconv.Itoa(value)}
		}
	}
	if csat == nil {
		csat = make(map[string][]string, len(progress.CSATRatings))
		for key, rating := range progress.CSATRatings {
			csat[key] = []string{strconv.Itoa(rating)}
		}
		csatComments = progress.CSATComments
		for key := range csatComments {
			csatConfirmed[key] = true
		}
	}
	if allocations == nil {
		allocations = make(map[string]survey.AllocationInput, len(progress.AllocationAnswers))
		for key, answer := range progress.AllocationAnswers {
			input := survey.AllocationInput{NotApplicable: answer.NotApplicable, Percents: map[int]string{}}
			for i, percent := range answer.Percents {
				input.Percents[i] = strconv.Itoa(percent)
			}
			allocations[key] = input
		}
	}
	s.renderStatus(w, r, status, views.TakeSurvey(views.Shell{}, views.SurveyURL(progress.SnapshotID), progress, step, message, ratings, attributes, votes, allocations, outcomes, workflows,
		views.CSATAnswers{Ratings: csat, Comments: csatComments, Confirmed: csatConfirmed}))
}

// surveyStep shows the requested step if every earlier step is saved, and
// otherwise the first unsaved step.
func surveyStep(progress survey.SurveyProgress, requested string) string {
	switch {
	case !progress.RatingsSaved || requested == "ratings":
		return "ratings"
	case progress.NeedsVotes() && (progress.Votes == nil || requested == "votes"):
		return "votes"
	case progress.NeedsCSAT() && (!progress.CSATSaved || requested == "csat"):
		return "csat"
	case progress.NeedsAllocations() && (progress.AllocationAnswers == nil || requested == "allocations"):
		return "allocations"
	case !progress.NeedsWorkflows() || !progress.OutcomesSaved() || requested == "outcomes":
		return "outcomes"
	default:
		return "workflows"
	}
}

func (s *server) surveyError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, survey.ErrSurveyUnavailable) {
		s.renderStatus(w, r, http.StatusNotFound, views.StatusPage("calendar", "Survey unavailable", "There is no survey available for you right now. Check Overview for your next invitation.", "/", "Back to Overview"))
		return
	}
	// Database errors on this path may contain answer values.
	s.serverError(w, r, errors.New("survey operation failed"))
}

func surveyFields(r *http.Request, prefix string) map[string][]string {
	fields := make(map[string][]string)
	for field, values := range r.PostForm {
		if key, ok := strings.CutPrefix(field, prefix); ok {
			fields[key] = values
		}
	}
	return fields
}

// allocationFields reads "allocation:<key>:<category>" percentages and
// "not_applicable:<key>" choices.
func allocationFields(r *http.Request) (map[string]survey.AllocationInput, error) {
	inputs := make(map[string]survey.AllocationInput)
	for field, values := range r.PostForm {
		if len(values) != 1 {
			return nil, survey.ErrAllocationTotal
		}
		if key, ok := strings.CutPrefix(field, "not_applicable:"); ok {
			input := inputs[key]
			input.NotApplicable = true
			inputs[key] = input
			continue
		}
		rest, ok := strings.CutPrefix(field, "allocation:")
		if !ok {
			continue
		}
		key, category, ok := strings.Cut(rest, ":")
		index, err := strconv.Atoi(category)
		if !ok || err != nil {
			return nil, survey.ErrAllocationTotal
		}
		input := inputs[key]
		if input.Percents == nil {
			input.Percents = make(map[int]string)
		}
		input.Percents[index] = values[0]
		inputs[key] = input
	}
	return inputs, nil
}
