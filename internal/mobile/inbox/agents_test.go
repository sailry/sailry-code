package inbox

import "testing"

func TestLiveAgentsOnlyBelongToCurrentParent(t *testing.T) {
	child := func(id, parent, status string) record {
		return record{"name": "Review", "origin": record{"session": parent}, "run": record{"session": id, "status": status}}
	}
	client := &script{views: []record{
		{"connected": true, "snapshot": record{"page": record{"session": "parent", "children": []record{
			child("first", "parent", "running"), child("first", "parent", "queued"), child("second", "parent", "queued"),
			child("third", "other", "running"), child("fourth", "parent", "completed"), child("parent", "parent", "running"),
		}}}}, {"connected": false},
	}}
	var frames []Timeline
	if err := Follow(t.Context(), client, Chat{ID: "parent"}, func(v Timeline) { frames = append(frames, v) }); err != nil {
		t.Fatal(err)
	}
	if len(frames) != 2 || len(frames[0].Agents) != 2 || frames[0].Agents[0].Name != "Review" || frames[0].Agents[1].ID != "second" || len(frames[1].Agents) != 0 {
		t.Fatal(frames)
	}
}
