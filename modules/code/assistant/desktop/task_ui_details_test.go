package desktop

import (
	"testing"

	service "github.com/sailry/sailry-code/modules/code/assistant/service"
)

func TestTaskCanDeliverManually(t *testing.T) {
	cases := []struct {
		name  string
		owner string
		want  bool
	}{
		{name: "unassigned", owner: "", want: true},
		{name: "human", owner: taskOwnerHuman, want: true},
		{name: "role", owner: "role:coder", want: false},
		{name: "team", owner: "team:eng", want: false},
		{name: "model", owner: service.OwnerModel, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := taskCanDeliverManually(service.Item{Owner: tc.owner})
			if got != tc.want {
				t.Fatalf("taskCanDeliverManually(owner=%q) = %v, want %v", tc.owner, got, tc.want)
			}
		})
	}
}
