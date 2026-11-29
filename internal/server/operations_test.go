package server

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/mash/kioku/internal/blob"
	"github.com/mash/kioku/internal/model"
	"github.com/mash/kioku/internal/store"
)

func TestQuotaRetentionDeletionAuditAndMetrics(t *testing.T) {
	t.Parallel()
	f := setup(t)
	token := f.login("owner@example.com")

	f.s.Config.MetricsToken = "metrics-secret"
	var p fixtureProject
	f.request("POST", "/api/projects", token, map[string]string{"name": "Operations"}, &p)
	base := "/api/projects/" + p.ID
	var job fixtureJob
	input := model.PutRequest{File: &model.FileInput{Name: "one.md", Content: testSourceContent(testSourceURL("one.md", "One source"), "One source")}}
	if c := f.request("POST", base+"/put", token, input, &job); c != 202 {
		t.Fatal(c)
	}
	f.wait(p.ID, token, f.generate(p.ID, token, false).ID)
	var second fixtureJob
	f.request("POST", base+"/put", token, input, &second)
	f.wait(p.ID, token, f.generate(p.ID, token, true).ID)
	var wikiBytes int64
	for _, page := range f.readWiki(base, token) {
		wikiBytes += int64(len(page))
	}
	var usage struct {
		WikiBytes int64 `json:"wiki_bytes"`
	}
	if c := f.request("GET", base+"/usage", token, nil, &usage); c != 200 || wikiBytes == 0 || usage.WikiBytes != wikiBytes {
		t.Fatal("published Wiki usage", c, usage.WikiBytes, wikiBytes)
	}
	f.s.Config.MaxWikiBytes = 1
	input.File.Name = "two.md"
	if c := f.request("POST", base+"/put", token, input, nil); c != 413 {
		t.Fatalf("quota: %d", c)
	}
	if err := f.s.Blobs.Put(context.Background(), blob.Key("projects/"+p.ID+"/orphan"), []byte("orphan")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.storage.collectAllGarbage(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.Blobs.Get(context.Background(), blob.Key("projects/"+p.ID+"/orphan")); err == nil {
		t.Fatal("orphan retained")
	}
	var revisions int
	_ = f.stateStore.Read(context.Background(), func(st *store.Queries) error {
		for _, r := range fixtureRevisionsList(t, st, p.ID) {
			if r.ProjectID == p.ID {
				revisions++
			}
		}
		return nil
	})
	if revisions != 1 {
		t.Fatal("retention", revisions)
	}
	var audits []model.Audit
	if c := f.request("GET", base+"/audit", token, nil, &audits); c != 200 || len(audits) < 3 {
		t.Fatal("missing audit", c, len(audits))
	}
	if c := f.request("GET", "/metrics", token, nil, nil); c != 401 {
		t.Fatal("metrics not protected")
	}
	if c := f.request("GET", "/metrics", "metrics-secret", nil, nil); c != 200 {
		t.Fatal(c)
	}
	var deletion fixtureJob
	if c := f.request("POST", base+"/put", token, model.PutRequest{Remove: true, SourceURL: testSourceURL("one.md", "One source")}, &deletion); c != 202 {
		t.Fatal(c)
	}
	f.s.Config.MaxWikiBytes = 64 << 20
	var regenerate fixtureJob
	f.request("POST", base+"/generate", token, nil, &regenerate)
	f.wait(p.ID, token, regenerate.ID)
	for _, v := range f.readWiki(base, token) {
		if strings.Contains(v, "One source") {
			t.Fatal("deleted source retained in wiki")
		}
	}
	if c := f.request("DELETE", base, token, nil, nil); c != 200 {
		t.Fatal(c)
	}
	if c := f.request("GET", base+"/snapshot?manifest=1", token, nil, nil); c != 404 {
		t.Fatal(c)
	}
	keys, err := f.s.Blobs.List(context.Background(), "projects/"+p.ID+"/")
	if err != nil || len(keys) > 0 {
		t.Fatal("project objects not deleted", keys, err)
	}
}
func TestRateLimit(t *testing.T) {
	t.Parallel()
	f := setup(t)
	f.s.Config.RatePerMinute = 2
	for i := 0; i < 3; i++ {
		req, _ := http.NewRequest("GET", f.url+"/healthz", nil)
		resp, err := f.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if i == 2 && resp.StatusCode != 429 {
			t.Fatal("rate limit missing", resp.StatusCode)
		}
	}
}
func TestRenderedMarkdownIsSafe(t *testing.T) {
	t.Parallel()
	body := markdownView("# Heading\n[Link](topic.md)\n<script>alert(1)</script>\n[bad](javascript:alert(2))", "wiki/index.md", []string{"wiki/topic.md"}, "en")
	if strings.Contains(string(body), "<script>") || strings.Contains(string(body), "javascript:") || !strings.Contains(string(body), "?file=wiki%2Ftopic.md") {
		t.Fatal(body)
	}
}

func TestRenderedMarkdownTables(t *testing.T) {
	t.Parallel()
	body := string(markdownView("| 項目 | 件数 |\n| --- | ---: |\n| Wiki | 12 |\n", "wiki/index.md", nil, "ja"))
	checkPageText(t, body, []string{`<div class="table-scroll" tabindex="0" role="region" aria-label="Wiki の表">`,
		"<table>", "<th>項目</th>", `<th style="text-align: right">件数</th>`, "<td>Wiki</td>",
		`<td style="text-align: right">12</td>`, "</table></div>"}, nil)
}

func TestRenderedMarkdownHidesFrontmatter(t *testing.T) {
	t.Parallel()
	body := string(markdownView("---\ntitle: \"Index\"\nkind: index\n---\n# Index\n", "wiki/index.md", nil, "ja"))
	if strings.Contains(body, "kind: index") || strings.Contains(body, "<hr") || !strings.Contains(body, "<h1>Index</h1>") {
		t.Fatal(body)
	}
}
