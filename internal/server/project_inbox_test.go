package server

import (
	"testing"
)

func TestProjectsIncludeOnlyTheirInboxSummary(t *testing.T) {
	t.Parallel()
	f := setupWithWorker(t, false)
	owner := f.login("owner@example.com")
	p := securityProject(t, f, owner)
	var empty fixtureProject
	if c := f.request("POST", "/api/projects", owner, map[string]string{"name": "Empty"}, &empty); c != 201 {
		t.Fatal(c)
	}
	other := f.login("other@example.com")
	private := securityProject(t, f, other)
	for _, v := range []struct{ token, pid, sid string }{{owner, p.ID, "one"}, {owner, p.ID, "two"}, {other, private.ID, "private"}} {
		if code := postDelta(t, f, v.token, v.pid, v.sid, "", "1", "private text"); code != 202 {
			t.Fatal(code)
		}
	}
	_, agent := testAgent(t, f, owner, p.ID, "read")
	for _, tc := range []struct {
		name, token string
		count       int
	}{{"owner", owner, 3}, {"agent", agent, 1}} {
		t.Run(tc.name, func(t *testing.T) {
			var entries []struct {
				Namespace  string           `json:"namespace"`
				InboxCount int              `json:"inbox_count"`
				Inbox      []map[string]any `json:"inbox"`
			}
			if c := f.request("GET", "/api/projects", tc.token, nil, &entries); c != 200 || len(entries) != tc.count {
				t.Fatal(c, entries)
			}
			for _, entry := range entries {
				switch entry.Namespace {
				case p.Namespace:
					if entry.InboxCount != 2 || len(entry.Inbox) != 0 {
						t.Fatal("unexpected session metadata exposure", entry)
					}
				case empty.Namespace, "owner/general":
					if entry.InboxCount != 0 || len(entry.Inbox) != 0 {
						t.Fatal(entry)
					}
				default:
					t.Fatal("inaccessible project exposed", entry)
				}
			}
			want := 404
			if tc.name == "agent" {
				want = 403 // Unmatched routes reach the web handler, forbidden to agents.
			}
			if c := f.request("GET", "/api/projects/"+p.ID+"/inbox", tc.token, nil, nil); c != want {
				t.Fatal("removed endpoint remains available", c)
			}
		})
	}
}
