package server

import (
	"context"
	"fmt"
	"time"

	"strings"
	"testing"

	"github.com/mash/kioku/internal/auth"
	"github.com/mash/kioku/internal/store"
)

func createTestOrg(t *testing.T, f *fixture, token, slug string) string {
	t.Helper()
	var out struct {
		ID string `json:"id"`
	}
	if c := f.request("POST", "/api/orgs", token, map[string]string{"slug": slug}, &out); c != 201 {
		t.Fatal(c)
	}
	return out.ID
}

// orgProject creates the organization "acme" and the project "acme/platform".
func orgProject(t *testing.T) (*fixture, string, fixtureProject) {
	t.Helper()
	f := setupWithWorker(t, false)
	owner := f.login("owner@example.com")
	createTestOrg(t, f, owner, "acme")
	var p fixtureProject
	if c := f.request("POST", "/api/projects", owner, map[string]string{"name": "acme/platform"}, &p); c != 201 {
		t.Fatal(c)
	}
	return f, owner, p
}

func TestNamespacesAreUniqueAndOrganizationsDoNotGrantProjectReadAccess(t *testing.T) {
	t.Parallel()
	f := setupWithWorker(t, false)
	owner := f.login("owner@example.com")
	other := f.login("other@example.com")
	createTestOrg(t, f, owner, "acme")
	createTestOrg(t, f, other, "other-team")
	var p fixtureProject
	if c := f.request("POST", "/api/projects", owner, map[string]string{"name": "acme/platform"}, &p); c != 201 {
		t.Fatal(c)
	}
	if c := f.request("POST", "/api/projects", owner, map[string]string{"name": "acme/platform"}, nil); c != 409 {
		t.Fatal("duplicate namespace", c)
	}
	if c := f.request("POST", "/api/projects", other, map[string]string{"name": "acme/stolen"}, nil); c != 404 {
		t.Fatal("namespace theft", c)
	}
	if c := f.request("POST", "/api/projects", other, map[string]string{"name": "other-team/platform"}, nil); c != 201 {
		t.Fatal("same slug in different organization", c)
	}
	for _, slug := range []string{"api", "auth", "billing", "UPPER", "../bad"} {
		if c := f.request("POST", "/api/orgs", owner, map[string]string{"slug": slug}, nil); c != 400 {
			t.Fatal("invalid organization", slug, c)
		}
	}
	if p.Namespace != "acme/platform" {
		t.Fatal(p.Namespace)
	}
}
func TestMissingRunnerFailsGeneration(t *testing.T) {
	t.Parallel()
	f, token, p := orgProject(t)
	putFile(t, f, token, p.ID, "x.md", "Evidence")
	j := managedJob(t, f, token, p.ID, false)
	if err := f.s.startAgentJob(t.Context(), fixtureRow(j)); err != nil {
		t.Fatal(err)
	}
	j = storedJob(t, f, j.ID)
	if j.Status != "failed" || !strings.Contains(j.Error, "not configured") {
		t.Fatal(j)
	}
}
func TestManagedBudgetCapsTheSession(t *testing.T) {
	t.Parallel()
	f, token, p, _ := managedFixture(t)
	putFile(t, f, token, p.ID, "x.md", "Evidence")
	j := startManaged(t, f, token, p.ID, false)
	if j.Run.BudgetCents != f.s.Config.AgentMaxSessionCents || j.Run.Attempt.ID == "" {
		t.Fatal("budget or attempt", j.Run.BudgetCents, j.Run.Attempt.ID)
	}
	f, token, p, ma := managedFixture(t)
	putFile(t, f, token, p.ID, "x.md", "Evidence")
	f.s.Config.AgentMaxSessionCents = 49
	before := len(ma.Requests())
	j = managedJob(t, f, token, p.ID, false)
	if err := f.s.startAgentJob(context.Background(), fixtureRow(j)); err != nil {
		t.Fatal(err)
	}
	j = storedJob(t, f, j.ID)
	if j.Status != "failed" || !strings.Contains(j.Error, "below 50 cents") || len(ma.Requests()) != before {
		t.Fatal("small budget started a session", j.Status, j.Error)
	}
}

func TestAssetsSlugReserved(t *testing.T) {
	t.Parallel()
	f := setupWithWorker(t, false)
	owner := f.login("owner@example.com")
	check := func() {
		t.Helper()
		var problem map[string]string
		if status := f.request("POST", "/api/orgs", owner, map[string]string{"slug": "assets"}, &problem); status != 400 || problem["error"] != "organization slug must be lowercase letters/numbers with single hyphens; reserved route names are unavailable" {
			t.Errorf("reserved organization: %d %v", status, problem)
		}
	}
	check()
	if err := f.stateStore.Write(t.Context(), func(q *store.Queries) error {
		uid := fixtureSessionsGet(t, q, auth.Hash(owner)).UserID
		for i := range 19 {
			id := fmt.Sprintf("reserved-fixture-%02d", i)
			slug := id
			if i == 0 {
				slug = "assets"
			}
			if err := q.PutOrganization(store.OrganizationRow{ID: id, Slug: slug, Data: store.OrganizationData{Name: slug, Created: time.Now().UnixMilli()}}); err != nil {
				return err
			}
			if err := q.PutOrganizationOwner(id, uid); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	check()
}
