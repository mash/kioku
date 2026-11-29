package server

import (
	"context"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/mash/kioku/internal/store"
)

func TestServerGenerationBudget(t *testing.T) {
	t.Parallel()
	for _, budget := range []int64{0, 50, 100} {
		t.Run(strconv.FormatInt(budget, 10), func(t *testing.T) {
			f, token, p, _ := managedFixture(t)
			putFile(t, f, token, p.ID, "budget.md", "Evidence")
			var j fixtureJob
			if code := f.request("POST", "/api/projects/"+p.Namespace+"/generate", token, map[string]any{"budget_cents": budget}, &j); code != 202 {
				t.Fatal(code)
			}
			want := budget
			if want == 0 {
				want = f.s.Config.AgentMaxSessionCents
			}
			if j.AgentBudgetCents != want {
				t.Fatalf("accepted job budget = %d, want %d", j.AgentBudgetCents, want)
			}
			if err := f.stateStore.Write(context.Background(), func(st *store.Queries) error {
				j = fixtureJobsGet(t, st, j.ID)
				j.Status = "queued"
				fixtureJobsPut(t, st, j.ID, j)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if err := f.s.startAgentJob(t.Context(), fixtureRow(j)); err != nil {
				t.Fatal(err)
			}
			actual := storedJob(t, f, j.ID)
			if actual.Run == nil || actual.Run.BudgetCents != want {
				t.Fatalf("want budget %d, got %+v", want, actual.Run)
			}
		})
	}
	f, token, p, _ := managedFixture(t)
	for _, budget := range []int64{-1, 49, f.s.Config.AgentMaxSessionCents + 1} {
		if code := f.request("POST", "/api/projects/"+p.Namespace+"/generate", token, map[string]any{"budget_cents": budget}, nil); code != 400 {
			t.Fatal(budget, code)
		}
	}
}

func TestRemovedRetryEndpointLeavesFailedJobUnchanged(t *testing.T) {
	t.Parallel()
	f, token, p, ma := managedFixture(t)
	j := managedJob(t, f, token, p.ID, true)
	if err := f.stateStore.Write(context.Background(), func(st *store.Queries) error {
		j.Status = "failed"
		fixtureJobsPut(t, st, j.ID, j)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if code := f.request("POST", "/api/projects/"+p.Namespace+"/jobs/"+j.ID+"/retry", token, nil, nil); code != http.StatusMethodNotAllowed {
		t.Fatal(code)
	}
	if got := storedJob(t, f, j.ID); got.Status != "failed" {
		t.Fatal(got)
	}
	if len(ma.Requests()) != 0 {
		t.Fatal("retired job contacted provider")
	}
}

func TestGenerationCLIWithoutPersonalConnection(t *testing.T) {
	t.Parallel()
	f, token, p, _ := managedFixture(t)
	req, _ := http.NewRequest("GET", f.url+"/"+p.Namespace+"/jobs", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Kioku-Client-Version", "dev")
	resp, err := f.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 || !strings.Contains(string(body), "Generation jobs") || strings.Contains(string(body), "/settings/anthropic") {
		t.Fatal(resp.StatusCode, string(body))
	}
	req, _ = http.NewRequest("POST", f.url+"/api/projects/"+p.Namespace+"/generate", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Kioku-Client-Version", "dev")
	req.Header.Set("Content-Type", "application/json")
	resp, err = f.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusAccepted || resp.Header.Get("Content-Type") != "application/json; charset=utf-8" {
		t.Fatal(resp.StatusCode, string(body))
	}
	if err := f.stateStore.Read(context.Background(), func(st *store.Queries) error {
		found := false
		for _, j := range fixtureJobsList(t, st, p.ID) {
			if j.ProjectID == p.ID && j.Kind == "generate" {
				found = true
				if j.AgentBudgetCents != f.s.Config.AgentMaxSessionCents {
					t.Fatal(j)
				}
			}
		}
		if !found {
			t.Fatal("no CLI job")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestPersonalKeyRoutesRemoved(t *testing.T) {
	t.Parallel()
	f, token, _, _ := managedFixture(t)
	for _, route := range []struct{ method, path string }{
		{"GET", "/settings/anthropic"},
		{"POST", "/settings/anthropic"},
		{"POST", "/settings/anthropic/disconnect"},
		{"PUT", "/api/account/anthropic"},
		{"DELETE", "/api/account/anthropic"},
	} {
		code := f.request(route.method, route.path, token, nil, nil)
		if code != 404 && code != 405 {
			t.Fatal(route, code)
		}
	}
}
