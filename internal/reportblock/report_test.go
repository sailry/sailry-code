package reportblock

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParsePreservesEveryProjectAndItem(t *testing.T) {
	want := Report{Projects: []Project{{Name: "API", Done: []string{"ship"}}, {Name: "Web", Risks: []string{"review"}}}}
	body, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := Parse(string(body))
	if !ok || len(got.Projects) != 2 || got.Projects[1].Name != "Web" || got.Projects[1].Risks[0] != "review" {
		t.Fatalf("Parse() = %+v, %v", got, ok)
	}
}

func TestParseRejectsMalformedEmptyAndOversizedPayloads(t *testing.T) {
	for _, raw := range []string{"", "not JSON", `{}`, `{"projects":[]}`, strings.Repeat(" ", MaxBytes+1)} {
		if _, ok := Parse(raw); ok {
			t.Errorf("Parse(%q...) succeeded", raw[:min(len(raw), 20)])
		}
	}
}
