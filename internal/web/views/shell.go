package views

// Section is a destination in the app shell's navigation. A page names the
// Section it belongs to, so the shell can mark it as current.
type Section string

const (
	SectionOverview     Section = "overview"
	SectionSurvey       Section = "survey"
	SectionResults      Section = "results"
	SectionOrganization Section = "organization"
	SectionSnapshot     Section = "snapshot"
	SectionQuestions    Section = "questions"
	SectionTeams        Section = "teams"
	SectionPeople       Section = "people"
	SectionAudit        Section = "audit"
)

// Shell is what the app shell around every signed-in page needs to know.
type Shell struct {
	Viewer       *Viewer
	Organization string
	// OpenSurvey is set when the Viewer has a survey to answer.
	OpenSurvey bool
	// Current is the section the page belongs to.
	Current Section
}

// navItem is one destination in the app shell's navigation.
type navItem struct {
	Section           Section
	Label, Href, Icon string
}

// primaryNav is what every signed-in Person can open.
func primaryNav(sh Shell) []navItem {
	items := []navItem{{SectionOverview, "Overview", "/", "home"}}
	if sh.OpenSurvey {
		items = append(items, navItem{SectionSurvey, "Survey", "/survey", "pencil"})
	}
	return append(items,
		navItem{SectionResults, "Results", "/results/summary", "chart"},
		navItem{SectionOrganization, "Organization", "/organization/attrition", "building"},
	)
}

// manageNav is the Manage group, for Admins only.
func manageNav() []navItem {
	return []navItem{
		{SectionSnapshot, "Snapshot", "/settings/snapshot", "calendar"},
		{SectionQuestions, "Questions", "/settings/questions", "list"},
		{SectionTeams, "Teams", "/admin/teams", "teams"},
		{SectionPeople, "People", "/admin/people", "user"},
		{SectionAudit, "Audit log", "/admin/audit", "clock"},
	}
}
