package survey_test

import (
	"strings"
	"testing"

	"github.com/devuo/opendx/internal/survey"
)

func TestParseLibraryRejectsBadSeedFiles(t *testing.T) {
	const workflow = `{"key":"w","name":"W","survey_item":"How many?","unit":"hours/week","options":[{"label":"a","value":1},{"label":"b","value":2}],"optimal_max":1}`
	driver := func(extra string) string {
		return `{"key":"d","name":"D","survey_item":"I can.","vote_label":"More"` + extra + `}`
	}
	tests := []struct {
		name, json, wantErr string
	}{
		{"valid", `{"drivers":[` + driver(`,"workflows":["w"]`) + `],"workflows":[` + workflow + `]}`, ""},
		{"unknown related workflow", `{"drivers":[` + driver(`,"workflows":["nope"]`) + `]}`, `unknown workflow "nope"`},
		{"duplicate key", `{"drivers":[` + driver("") + `,` + driver("") + `]}`, `used twice`},
		{"empty text", `{"drivers":[{"key":"d","name":"D","survey_item":"","vote_label":"More"}]}`, `empty field`},
		{"removed audience", `{"drivers":[` + driver(`,"audience":"writes_code"`) + `]}`, `unknown field "audience"`},
		{"unknown field", `{"drivers":[` + driver(`,"wording":"x"`) + `]}`, `unknown field`},
		{"no optimal range", `{"workflows":[` + strings.Replace(workflow, `,"optimal_max":1`, "", 1) + `]}`, `no optimal range`},
		{"time loss not in hours", `{"workflows":[` + strings.Replace(strings.Replace(workflow, `"hours/week"`, `"%"`, 1), `"optimal_max":1`, `"optimal_max":1,"time_loss":true`, 1) + `]}`, `isn't in hours/week`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := survey.ParseLibrary([]byte(tt.json))
			switch {
			case tt.wantErr == "" && err != nil:
				t.Fatalf("unexpected error: %v", err)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Fatalf("err = %v, want it to mention %q", err, tt.wantErr)
			}
		})
	}
}

func TestRenderTextFillsCompany(t *testing.T) {
	tests := []struct{ text, org, want string }{
		{"Work at {company} is fun.", "Acme", "Work at Acme is fun."},
		{"Work at {company} is fun.", "", "Work at your organization is fun."},
		{"No placeholder.", "Acme", "No placeholder."},
	}
	for _, tt := range tests {
		if got := survey.RenderText(tt.text, tt.org); got != tt.want {
			t.Errorf("RenderText(%q, %q) = %q, want %q", tt.text, tt.org, got, tt.want)
		}
	}
}
