package inbox

import "testing"

func TestToolExecutionProjection(t *testing.T) {
	run := record{"turn": "t", "status": "running"}
	ref := record{"entry": "input", "index": 0}
	waiting := record{"running": false, "awaiting_model": true}
	pending := record{"turn": "t", "name": "search_files", "state": "running", "row": record{"pending": true, "running": false}}
	view := record{
		"snapshot": record{"page": record{"runs": []record{run}}}, "timeline": []any{"t"},
		"segments": record{"t": []record{{"rows": []record{
			{"source": ref, "part": record{"kind": "tool_call"}},
			{"part": record{"kind": "text", "data": "More output"}},
		}}}},
		"calls": []record{
			{"turn": "t", "name": "run_command", "source": ref, "state": "running"},
			{"turn": "t", "name": "read_file", "state": "completed", "row": waiting},
			pending,
			{"turn": "t", "name": "write_file", "state": "failed", "row": record{"running": true}},
			{"turn": "t", "name": "list_directory", "row": record{"running": true}},
		},
	}
	for _, status := range []string{"running", "stopping", "cancelled", "completed", "failed"} {
		run["status"] = status
		items := transcriptMessages(view)
		if len(items) < 3 || len(items[0].Activity) != 1 || len(items[2].Activity) != 4 {
			t.Fatalf("%s: unexpected tool groups: %+v", status, items)
		}
		live := status == "running"
		group := items[2].Activity
		if items[0].Activity[0].Running != live || group[0].Running || group[1].Running || group[2].Running || !group[2].Warning || group[3].Running != live {
			t.Fatalf("%s: wrong tool states: %+v %+v", status, items[0].Activity, group)
		}
		if pending["state"] != "running" || waiting["awaiting_model"] != true {
			t.Fatal("projection modified the observation")
		}
	}
}
