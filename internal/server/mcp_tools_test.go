package server

import (
	"context"
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/mash/kioku/internal/auth"
	"github.com/mash/kioku/internal/store"
)

func connectorTool(t *testing.T, f *fixture, token, name string, args, value any) string {
	t.Helper()
	params := map[string]any{"name": name, "_meta": map[string]any{"progressToken": "test"}}
	if args != nil {
		params["arguments"] = args
	}
	raw := connectorRPC(t, f, token, "tools/call", params)
	var result struct {
		IsError bool `json:"isError"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &result); err != nil || len(result.Content) != 1 || result.Content[0].Type != "text" {
		t.Fatal("invalid tool result", err, string(raw))
	}
	if result.IsError {
		return result.Content[0].Text
	}
	if value != nil {
		if err := json.Unmarshal([]byte(result.Content[0].Text), value); err != nil {
			t.Fatal("invalid tool JSON", err)
		}
	}
	return ""
}

type connectorReadResult struct {
	Project    string `json:"project"`
	Path       string `json:"path"`
	FileBytes  int    `json:"file_bytes"`
	Offset     int    `json:"offset"`
	NextOffset *int   `json:"next_offset"`
	Content    string `json:"content"`
}

type connectorSearchResult struct {
	Project string `json:"project"`
	Query   string `json:"query"`
	Results []struct {
		Path string `json:"path"`
		Line int    `json:"line"`
		Text string `json:"text"`
	} `json:"results"`
	Truncated bool `json:"truncated"`
}

func TestConnectorWikiReadAndSearch(t *testing.T) {
	t.Parallel()
	f := setupWithWorker(t, true)
	human := f.login("owner@example.com")
	project := securityProject(t, f, human)
	access := connectorAccessToken(t, f, human, project.ID)
	args := map[string]any{"project": project.Namespace}
	if msg := connectorTool(t, f, access, "wiki_read", args, nil); msg != "project has no wiki yet" {
		t.Fatal("empty project", msg)
	}
	var search connectorSearchResult
	if msg := connectorTool(t, f, access, "wiki_search", map[string]any{"project": project.Namespace, "query": "absent"}, &search); msg != "" || search.Results == nil || len(search.Results) != 0 || search.Truncated {
		t.Fatal("empty search", msg, search)
	}
	content := "MixedCaseNeedle\n" + strings.Repeat("界", 12000) + "\n" + strings.Repeat("FloodNeedle\n", 55) + "ẞ" + strings.Repeat("x", 300) + "DeepNeedle" + "Ⱥ" + strings.Repeat("y", 300)
	base := "/api/projects/" + project.ID
	put := putFile(t, f, human, project.ID, "evidence.md", content)
	f.wait(project.ID, human, f.generate(project.ID, human, false).ID)
	snapshot := f.readWiki(base, human)
	var projects struct {
		Projects []struct{ Namespace, Name, Role string } `json:"projects"`
	}
	if msg := connectorTool(t, f, access, "projects_list", nil, &projects); msg != "" || len(projects.Projects) != 1 {
		t.Fatal("project list", msg, projects)
	}
	if p := projects.Projects[0]; p.Namespace != project.Namespace || p.Name != project.Name || p.Role != "owner" {
		t.Fatal("project metadata", p)
	}
	var index connectorReadResult
	if msg := connectorTool(t, f, access, "wiki_read", args, &index); msg != "" || index.Project != project.Namespace || index.Path != "wiki/index.md" || index.Content != snapshot[index.Path] || index.FileBytes != len(index.Content) || index.Offset != 0 || index.NextOffset != nil {
		t.Fatal("index read", msg, index)
	}
	name := sourcePage(put.ID)
	args["path"] = name
	var first, second connectorReadResult
	if msg := connectorTool(t, f, access, "wiki_read", args, &first); msg != "" || first.NextOffset == nil || len(first.Content) > 32768 || !utf8.ValidString(first.Content) || first.Offset != 0 {
		t.Fatal("first chunk", msg)
	}
	if *first.NextOffset != len(first.Content) || first.FileBytes != len(snapshot[name]) {
		t.Fatal("chunk metadata", first.NextOffset, first.FileBytes)
	}
	args["offset"] = *first.NextOffset
	if msg := connectorTool(t, f, access, "wiki_read", args, &second); msg != "" || second.NextOffset != nil || second.Offset != *first.NextOffset || second.FileBytes != first.FileBytes || len(second.Content) > 32768 || !utf8.ValidString(second.Content) || first.Content+second.Content != snapshot[name] {
		t.Fatal("second chunk", msg)
	}
	args["offset"] = first.FileBytes
	var end connectorReadResult
	if msg := connectorTool(t, f, access, "wiki_read", args, &end); msg != "" || end.Content != "" || end.NextOffset != nil {
		t.Fatal("end offset", msg, end)
	}
	for _, offset := range []int{-1, first.FileBytes + 1, *first.NextOffset + 1} {
		args["offset"] = offset
		if msg := connectorTool(t, f, access, "wiki_read", args, nil); msg != "invalid offset" {
			t.Fatal("invalid offset accepted", offset, msg)
		}
	}
	for _, tc := range []struct{ path, message string }{
		{"../x.md", "invalid wiki path"},
		{"sources/x", "invalid wiki path"},
		{"wiki/missing.md", "wiki file not found; start at wiki/index.md"},
	} {
		if msg := connectorTool(t, f, access, "wiki_read", map[string]any{"project": project.Namespace, "path": tc.path}, nil); msg != tc.message {
			t.Fatal("path error", tc.path, msg)
		}
	}
	searchArgs := map[string]any{"project": project.Namespace, "query": "  mixedcaseneedle  "}
	if msg := connectorTool(t, f, access, "wiki_search", searchArgs, &search); msg != "" || search.Project != project.Namespace || search.Query != "mixedcaseneedle" || len(search.Results) != 1 || search.Truncated {
		t.Fatal("mixed case search", msg, search)
	}
	match := search.Results[0]
	if match.Path != name || match.Text != "MixedCaseNeedle" || strings.Split(snapshot[name], "\n")[match.Line-1] != match.Text {
		t.Fatal("search location", match)
	}
	searchArgs["query"] = "floodneedle"
	if msg := connectorTool(t, f, access, "wiki_search", searchArgs, &search); msg != "" || len(search.Results) != 50 || !search.Truncated {
		t.Fatal("search cap", msg, search)
	}
	for i, match := range search.Results {
		if match.Path != name || match.Text != "FloodNeedle" || (i > 0 && match.Line != search.Results[i-1].Line+1) {
			t.Fatal("search order", match)
		}
	}
	searchArgs["query"] = "界"
	if msg := connectorTool(t, f, access, "wiki_search", searchArgs, &search); msg != "" || len(search.Results) != 1 || len(search.Results[0].Text) > 240 || !utf8.ValidString(search.Results[0].Text) {
		t.Fatal("search text cap", msg, search)
	}
	searchArgs["query"] = "deepneedle"
	if msg := connectorTool(t, f, access, "wiki_search", searchArgs, &search); msg != "" || len(search.Results) != 1 || len(search.Results[0].Text) > 240 || strings.Index(search.Results[0].Text, "DeepNeedle") != 120 {
		t.Fatal("search window", msg, search)
	}
}

func TestConnectorWikiArgumentsAndMembership(t *testing.T) {
	t.Parallel()
	f := setupWithWorker(t, false)
	human := f.login("owner@example.com")
	project := securityProject(t, f, human)
	access := connectorAccessToken(t, f, human, project.ID)
	outsider := f.login("outsider@example.com")
	outsiderProject := securityProject(t, f, outsider)
	otherAccess := connectorAccessToken(t, f, outsider, outsiderProject.ID)
	for _, name := range []string{"wiki_read", "wiki_search"} {
		for _, namespace := range []string{project.Namespace, "unknown/project"} {
			args := map[string]any{"project": namespace}
			if name == "wiki_search" {
				args["query"] = "test"
			}
			if name == "source_put" {
				args["name"] = "record.md"
				args["content"] = "text"
			}
			if msg := connectorTool(t, f, otherAccess, name, args, nil); msg != "project not found" {
				t.Fatal("project disclosure", name, namespace, msg)
			}
		}
	}
	var projects struct {
		Projects []struct{ Namespace string } `json:"projects"`
	}
	if msg := connectorTool(t, f, otherAccess, "projects_list", nil, &projects); msg != "" || len(projects.Projects) != 1 || projects.Projects[0].Namespace != outsiderProject.Namespace {
		t.Fatal("project list disclosure", msg, projects)
	}
	if msg := connectorTool(t, f, otherAccess, "projects_list", json.RawMessage(`null`), &projects); msg != "" {
		t.Fatal("null arguments rejected", msg)
	}
	for _, tc := range []struct {
		name    string
		args    any
		message string
	}{
		{"wiki_read", nil, "unknown tool or invalid arguments"},
		{"wiki_read", map[string]any{"project": 1}, "unknown tool or invalid arguments"},
		{"wiki_read", map[string]any{"Project": project.Namespace}, "unknown tool or invalid arguments"},
		{"wiki_read", map[string]any{"project": project.Namespace, "PATH": "wiki/index.md"}, "unknown tool or invalid arguments"},
		{"wiki_read", map[string]any{"project": project.Namespace, "offset": 1.5}, "unknown tool or invalid arguments"},
		{"wiki_read", map[string]any{"project": project.Namespace, "path": ""}, "invalid wiki path"},
		{"wiki_read", map[string]any{"project": ""}, "project not found"},
		{"wiki_search", map[string]any{"project": project.Namespace}, "unknown tool or invalid arguments"},
		{"wiki_search", map[string]any{"project": project.Namespace, "query": "  "}, "query must be 1-200 bytes"},
		{"wiki_search", map[string]any{"project": project.Namespace, "query": strings.Repeat("界", 67)}, "query must be 1-200 bytes"},
		{"projects_list", map[string]any{"project": project.Namespace}, "unknown tool or invalid arguments"},
		{"cli_login_code", nil, "project not found"},
		{"unknown", nil, "unknown tool or invalid arguments"},
	} {
		if msg := connectorTool(t, f, access, tc.name, tc.args, nil); msg != tc.message {
			t.Fatal("argument error", tc.name, tc.args, msg)
		}
	}
	_ = f.stateStore.Write(context.Background(), func(st *store.Queries) error {
		p := fixtureProjectsGet(t, st, project.ID)
		p.Deleting = true
		fixtureProjectsPut(t, st, p.ID, p)
		return nil
	})
	if msg := connectorTool(t, f, access, "projects_list", nil, &projects); msg != "" || len(projects.Projects) != 0 {
		t.Fatal("deleting project listed", msg, projects)
	}
}

func TestConnectorWikiView(t *testing.T) {
	t.Parallel()
	f, owner, p := orgProject(t)
	access := connectorAccessToken(t, f, owner, p.ID)
	if code := f.request("PATCH", "/api/projects/"+p.Namespace+"/views/wiki", owner, map[string]string{"prompt": "決定事項は decisions ページに日付の新しい順で並べる。"}, nil); code != 200 {
		t.Fatal(code)
	}
	updated := time.Date(2026, 11, 15, 7, 30, 0, 0, time.UTC)
	for _, state := range []string{"unpublished", "published"} {
		t.Run(state, func(t *testing.T) {
			if err := f.stateStore.Write(context.Background(), func(st *store.Queries) error {
				project := fixtureProjectsGet(t, st, p.ID)
				project.WikiUpdatedAt = updated
				if state == "unpublished" {
					project.WikiUpdatedAt = time.Time{}
				}
				fixtureProjectsPut(t, st, p.ID, project)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			var list struct {
				Views []map[string]any `json:"views"`
			}
			if msg := connectorTool(t, f, access, "view_list", map[string]string{"project": p.Namespace}, &list); msg != "" {
				t.Fatal(msg)
			}
			want := []map[string]any{
				{"view_id": newWikiViewRow(p.ID).ID, "slug": "wiki", "title": "Wiki", "generated_at": nil, "status": "pending"},
				{"view_id": "vw_" + auth.Hash(p.ID + "/project-map")[:20], "slug": "project-map", "title": "Project map", "generated_at": nil, "status": "pending"},
			}
			if state == "published" {
				want[0]["status"] = "completed"
				want[0]["generated_at"] = updated.Format(time.RFC3339)
			}
			sort.Slice(want, func(i, j int) bool { return want[i]["view_id"].(string) < want[j]["view_id"].(string) })
			if !reflect.DeepEqual(list.Views, want) {
				t.Fatalf("views = %#v, want %#v", list.Views, want)
			}
		})
	}
	for _, path := range []string{"summary.md", "invalid.md"} {
		args := map[string]string{"project": p.Namespace, "view": "wiki", "path": path}
		if msg := connectorTool(t, f, access, "view_read", args, nil); msg != "the wiki view has no bundle; read it with wiki_read or wiki_search" {
			t.Fatalf("wiki read %s: %q", path, msg)
		}
	}
}
