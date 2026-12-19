package inbox

import "testing"

func publicationFrame(status string) record {
	artifact := func(turn string) record {
		return record{"id": turn + "-doc", "turn": turn, "session": "chat", "revision": 1, "title": turn + " report"}
	}
	return record{
		"connected": true, "timeline": []any{"history", "live"},
		"snapshot": record{
			"page": record{"session": "chat", "runs": []record{
				{"turn": "history", "status": "completed"}, {"turn": "live", "status": status},
			}},
			"artifacts": record{"items": []record{artifact("history"), artifact("live"), artifact("live")}},
		},
		"segments": record{"live": []record{{
			"inputs": []record{{"message": record{"text": "Request"}}},
			"rows":   []record{{"part": record{"kind": "text", "data": "Reply"}}},
		}}},
	}
}

func TestCachedCardsRequireTerminalProjection(t *testing.T) {
	r := openRepo(t, t.TempDir())
	ctx := t.Context()
	// Older clients cleared Running on disk even for unfinished replies.
	items := transcriptMessages(publicationFrame("completed"))
	legacy := savedTimeline{Session: "legacy", Items: items}
	current := offlinePage("current", Timeline{Items: items})
	if err := r.db.Commit(ctx, map[string]any{"chat/legacy": legacy, "chat/current": current}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"legacy", "current"} {
		page, ok := r.cached(ctx, id)
		if !ok || len(page.Items) == 0 {
			t.Fatalf("missing %s reply", id)
		}
		last := page.Items[len(page.Items)-1]
		want := 0
		if id == "current" {
			want = 1
		}
		if last.Text != "Reply" || len(last.Deliveries) != want {
			t.Fatalf("%s: unexpected cached reply: %+v", id, last)
		}
	}
}

func TestDeliveriesRequireConfirmedTurnEnd(t *testing.T) {
	for _, status := range []string{"continued", "", "waiting", "running", "stopping", "completed"} {
		v := publicationFrame(status)
		segment := v["segments"].(record)["live"].([]record)[0]
		segment["rows"] = []record{
			{"part": record{"kind": "text", "data": "First"}},
			{"part": record{"kind": "text", "data": "Still writing"}},
		}
		items := transcriptMessages(v)
		for _, rows := range [][]Message{items, offlinePage("chat", Timeline{Items: items}).Items} {
			if len(rows) < 3 || len(rows[0].Deliveries) != 1 || rows[len(rows)-1].Text != "Still writing" {
				t.Fatalf("status %q lost history or streaming text: %+v", status, rows)
			}
			for i, m := range rows {
				if m.Turn == "live" && (len(m.Deliveries) > 0) != (status == "completed" && i == len(rows)-1) {
					t.Fatalf("status %q unexpected deliveries at %s: %+v", status, m.ID, rows)
				}
			}
		}
	}
}

func TestPublishedCardsAcrossReconnectedSnapshots(t *testing.T) {
	var saved savedTimeline
	for _, status := range []string{"running", "", "running", "stopping", "completed", "completed"} {
		v := publicationFrame(status)
		snapshot := v["snapshot"].(record)
		page := snapshot["page"].(record)
		page["runs"].([]record)[1]["worktree"] = "tree"
		artifact := snapshot["artifacts"].(record)
		artifact["items"] = append(artifact["items"].([]record), record{
			"id": "preview", "turn": "live", "session": "chat", "revision": 1, "kind": "preview",
		})
		summary := record{"published": true, "publications": []record{
			{"block": record{"kind": "file", "path": "report.pdf", "revision": "v1"}},
		}}
		page["entries"] = []record{{"turn": "live", "parts": []record{
			{"kind": "tool_result", "data": record{"summary": summary}},
		}}}
		live := withEarlier(Timeline{Items: transcriptMessages(v), Older: true}, saved)
		saved = offlinePage("chat", live)
		for _, rows := range [][]Message{live.Items, saved.Items} {
			if len(rows) != 3 || len(rows[0].Deliveries) != 1 || rows[2].Text != "Reply" {
				t.Fatalf("status %q changed history or reply: %+v", status, rows)
			}
			cards := rows[2].Deliveries
			if status != "completed" {
				if len(cards) != 0 {
					t.Fatalf("status %q showed early cards: %+v", status, cards)
				}
			} else if len(cards) != 3 || cards[0].Path != "report.pdf" || cards[1].ArtifactID != "live-doc" || cards[2].ArtifactID != "preview" {
				t.Fatalf("expected one file, document and preview after reply: %+v", cards)
			}
		}
	}
}

func TestDeliveriesWaitForTurnEndAndFollowTerminalResult(t *testing.T) {
	for _, status := range []string{"running", "stopping", "completed", "cancelled", "interrupted", "failed"} {
		t.Run(status, func(t *testing.T) {
			v := publicationFrame(status)
			items := transcriptMessages(v)
			for _, rows := range [][]Message{items, offlinePage("chat", Timeline{Items: items}).Items} {
				if len(rows) < 3 || len(rows[0].Deliveries) != 1 || !rows[1].User || rows[2].Text != "Reply" {
					t.Fatalf("lost history or reply: %+v", rows)
				}
				for i, m := range rows[1:] {
					expect := 0
					if status != "running" && status != "stopping" && i == len(rows)-2 {
						expect = 1
					}
					if len(m.Deliveries) != expect || expect > 0 && (m.Deliveries[0].ArtifactID != "live-doc" || status != "completed" && m.Result == nil) {
						t.Fatalf("wrong delivery position at %s: %+v", m.ID, rows)
					}
				}
			}
		})
	}
}
