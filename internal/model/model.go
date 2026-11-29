package model

import (
	"encoding/json"
	"strings"
	"time"
)

type Organization struct {
	ID      string          `json:"id"`
	Slug    string          `json:"slug"`
	Name    string          `json:"name"`
	Owners  map[string]bool `json:"owners"`
	Created time.Time       `json:"created"`
}

type User struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Email      string            `json:"email"`
	Identities map[string]string `json:"identities,omitempty"`
}
type Project struct {
	WikiUpdatedAt time.Time         `json:"wiki_updated_at"`
	WikiLanguage  string            `json:"wiki_language"`
	OrgID         string            `json:"-"`
	Slug          string            `json:"slug"`
	Namespace     string            `json:"namespace"`
	ID            string            `json:"-"`
	Name          string            `json:"name"`
	Members       map[string]string `json:"members"`
	Revision      string            `json:"revision"`
	Created       time.Time         `json:"created"`
	Deleting      bool              `json:"-"`
}

// ProjectEntry adds caller-specific General identity and current inbox state.
type ProjectEntry struct {
	Project
	General    bool         `json:"general,omitempty"`
	InboxCount int          `json:"inbox_count"`
	Inbox      []InboxEntry `json:"inbox"`
}

type InboxEntry struct {
	SourceURL string `json:"source_url"`
	Remove    bool   `json:"remove,omitempty"`
}

// MaxJSONRequestBytes bounds API request bodies such as View settings.
const MaxJSONRequestBytes = 16 << 20

type Job struct {
	AgentBudgetCents int64           `json:"agent_budget_cents"`
	Run              *AgentRun       `json:"run,omitempty"`
	Unchanged        bool            `json:"unchanged"`
	Kind             string          `json:"kind"`
	Automatic        bool            `json:"automatic"`
	AgentID          string          `json:"agent_id"`
	ID               string          `json:"id"`
	ProjectID        string          `json:"-"`
	UserID           string          `json:"user_id"`
	Status           string          `json:"status"`
	Error            string          `json:"error"`
	Revision         string          `json:"revision"`
	Created          time.Time       `json:"created"`
	WikiStatus       string          `json:"wiki_status,omitempty"`
	Views            []ViewJobResult `json:"views,omitempty"`
}

type ViewJobResult struct {
	ViewID string `json:"view_id"`
	Slug   string `json:"slug"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

type Audit struct {
	ID        string    `json:"id"`
	ProjectID string    `json:"-"`
	UserID    string    `json:"user_id"`
	Action    string    `json:"action"`
	Detail    string    `json:"detail"`
	Created   time.Time `json:"created"`
}

type FileInput struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}
type PutRequest struct {
	File      *FileInput `json:"file,omitempty"`
	Remove    bool       `json:"remove,omitempty"`
	SourceURL string     `json:"source_url,omitempty"`
}

type PutResponse struct {
	SourceURL string `json:"source_url,omitempty"`
}

type InboxItem struct {
	ID        string    `json:"id"`
	ProjectID string    `json:"project_id"`
	SourceURL string    `json:"source_url"`
	Remove    bool      `json:"remove,omitempty"`
	Submitter string    `json:"submitter"`
	Created   time.Time `json:"created"`
	RunID     string    `json:"run_id,omitempty"`
}

// SyncManifest describes the current published tree, including partial publication.
type SyncManifest struct {
	Revision string              `json:"revision"`
	Files    map[string]SyncFile `json:"files"`
}
type SyncFile struct {
	Hash  string `json:"hash"`
	Bytes int64  `json:"bytes"`
}
type SnapshotFile struct {
	Body string `json:"body"`
	Hash string `json:"hash"`
}

// MarshalJSON keeps internal project IDs out of errors and preserves the public
// distinction between a job without View generation and one with an empty list.
func (j Job) MarshalJSON() ([]byte, error) {
	type public Job
	message := j.Error
	if j.ProjectID != "" {
		message = strings.ReplaceAll(message, j.ProjectID, "[project]")
	}
	var views *[]ViewJobResult
	if j.WikiStatus != "" {
		if j.Views == nil {
			j.Views = []ViewJobResult{}
		}
		views = &j.Views
	}
	return json.Marshal(struct {
		public
		Error string           `json:"error"`
		Views *[]ViewJobResult `json:"views,omitempty"`
	}{public(j), message, views})
}
