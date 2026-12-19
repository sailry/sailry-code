package inbox

import "testing"

func TestTaskOrderWithoutReferences(t *testing.T) {
	v := publicationFrame("completed")
	v["calls"] = []record{{"turn": "live", "progress": record{"steps": []record{{"description": "Review"}}}}}
	v["snapshot"].(record)["page"].(record)["queue"] = record{"items": []record{{"turn": "next", "kind": "task", "preview": "Next"}}}
	items := transcriptMessages(v)
	if len(items) != 5 || items[2].ID != "live/tasks" || items[3].Text != "Reply" || !items[4].Queued {
		t.Fatal(items)
	}
	legacy := []Message{{Turn: "live", ID: "live/row/0/1", Text: "Reply", Steps: items[2].Steps}}
	split := splitLegacyTasks(legacy)
	if len(split) != 2 || len(split[0].Steps) != 1 || split[1].Text != "Reply" || len(split[1].Steps) != 0 || len(splitLegacyTasks(split)) != 2 {
		t.Fatal(split)
	}
}

func TestTaskOrderAcrossUpdates(t *testing.T) {
	v := publicationFrame("running")
	ref := func(i int) record { return record{"entry": "e", "index": i} }
	plan := func(i int, state string) record {
		return record{"turn": "live", "source": ref(i), "progress": record{"steps": []record{{"description": "Verify", "state": state}}}}
	}
	text := func(s string) record { return record{"part": record{"kind": "text", "data": s}} }
	tool := func(i int) record { return record{"source": ref(i), "part": record{"kind": "tool_call"}} }
	segment := v["segments"].(record)["live"].([]record)[0]
	segment["rows"] = []record{text("Intro"), tool(1), tool(2), text("Working"), tool(4), text("Final")}
	v["calls"] = []record{plan(1, "in_progress"), {"turn": "live", "name": "read_file", "source": ref(2)}}
	for _, done := range []bool{false, true} {
		if done {
			v["calls"] = append(v["calls"].([]record), plan(4, "completed"))
			v["snapshot"].(record)["page"].(record)["runs"].([]record)[1]["status"] = "completed"
		}
		items := transcriptMessages(v)
		for _, rows := range [][]Message{items, offlinePage("chat", Timeline{Items: items}).Items} {
			if len(rows) != 7 || !rows[1].User || rows[2].Text != "Intro" || rows[3].ID != "live/tasks" || len(rows[3].Steps) != 1 || (rows[3].Completed == 1) != done || len(rows[4].Activity) != 1 || rows[5].Text != "Working" || rows[6].Text != "Final" || len(rows[6].Steps) != 0 || (len(rows[6].Deliveries) > 0) != done {
				t.Fatalf("done=%v: %+v", done, rows)
			}
		}
		if items[6].Running == done || items[3].Running {
			t.Fatal("only the final row carries the live run")
		}
	}
}
