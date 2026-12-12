package server

import (
	"net/http/httptest"
	"testing"

	"github.com/mash/kioku/internal/model"
)

func TestInboxOrphanGC(t *testing.T) {
	t.Parallel()
	f := setupWithWorker(t, false)
	token := f.login("owner@example.com")
	p := securityProject(t, f, token)
	item := model.InboxItem{ID: "orphan", ProjectID: p.ID}
	if err := f.s.Blobs.Put(t.Context(), fixtureInboxKey(item), []byte("body")); err != nil {
		t.Fatal(err)
	}
	n, err := f.s.storage.collectGarbage(t.Context(), p.ID)
	if err != nil || n != 1 {
		t.Fatal(n, err)
	}
}

func TestClientVersionGate(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		v, path, auth string
		want          int
	}{
		{"", "/api/projects", "Bearer old", 426}, {"0.0.1", "/api/projects", "Bearer old", 426},
		{"garbage", "/api/projects", "Bearer old", 426}, {"0.1.0", "/api/projects", "Bearer new", 0},
		{"dev", "/api/projects", "Bearer dev", 0}, {"", "/mcp", "Bearer connector", 0}, {"", "/api/projects", "", 0},
	} {
		r := httptest.NewRequest("GET", tc.path, nil)
		r.Header.Set("Authorization", tc.auth)
		r.Header.Set("Kioku-Client-Version", tc.v)
		err := checkClientVersion(r)
		if tc.want == 0 {
			if err != nil {
				t.Fatal(err)
			}
		} else if e, ok := err.(apiError); !ok || e.status != tc.want {
			t.Fatal(err)
		}
	}
}
