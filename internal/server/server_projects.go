package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/mash/kioku/internal/auth"
	"github.com/mash/kioku/internal/l10n"
	"github.com/mash/kioku/internal/model"
	"github.com/mash/kioku/internal/store"
	"github.com/mash/kioku/prompts"
)

func (s *Server) me(w http.ResponseWriter, r *http.Request, uid string) error {
	_, principal, err := s.session(r)
	if err != nil {
		return err
	}
	var out any
	if err = s.Store.Read(r.Context(), func(q *store.Queries) error {
		if principal.AgentID != "" {
			row, e := q.Project(principal.ProjectID)
			if e != nil {
				return e
			}
			p, e := projectProjection(q, row)
			if e != nil {
				return e
			}
			out = map[string]any{"agent_id": principal.AgentID, "namespace": p.Namespace, "role": principal.Role, "expires": principal.Expires}
			return nil
		}
		u, e := q.User(uid)
		if e == nil {
			out = map[string]any{"id": u.ID, "name": u.Data.Name, "email": u.Email}
		}
		return e
	}); err != nil {
		return err
	}
	jsonOut(w, 200, out)
	return nil
}
func (s *Server) projects(w http.ResponseWriter, r *http.Request, uid string) error {
	_, principal, err := s.session(r)
	if err != nil {
		return err
	}
	out := []model.ProjectEntry{}
	err = s.Store.Read(r.Context(), func(q *store.Queries) error {
		user, e := q.User(uid)
		if e != nil {
			return e
		}
		rows, e := q.ProjectsForUser(uid)
		if e != nil {
			return e
		}
		selected := rows[:0]
		ids := []string{}
		for _, row := range rows {
			if row.Deleting || (principal.AgentID != "" && row.ID != principal.ProjectID) {
				continue
			}
			selected = append(selected, row)
			ids = append(ids, row.ID)
		}
		projects, e := projectProjections(q, selected)
		if e != nil {
			return e
		}
		inbox := map[string][]store.InboxRow{}
		if len(ids) > 0 {
			items, e := q.InboxForProjects(ids)
			if e != nil {
				return e
			}
			for _, item := range items {
				inbox[item.ProjectID] = append(inbox[item.ProjectID], item)
			}
		}
		for _, p := range projects {
			entry := model.ProjectEntry{Project: p, General: p.ID == store.ValueString(user.GeneralProjectID), Inbox: []model.InboxEntry{}}
			for _, item := range inbox[p.ID] {
				entry.Inbox = append(entry.Inbox, model.InboxEntry{SourceURL: item.SourceURL, Remove: item.Remove})
			}
			sort.Slice(entry.Inbox, func(i, j int) bool {
				if entry.Inbox[i].SourceURL == entry.Inbox[j].SourceURL {
					return !entry.Inbox[i].Remove && entry.Inbox[j].Remove
				}
				return entry.Inbox[i].SourceURL < entry.Inbox[j].SourceURL
			})
			entry.InboxCount = len(entry.Inbox)
			out = append(out, entry)
		}
		return nil
	})
	if err != nil {
		return err
	}
	jsonOut(w, 200, out)
	return nil
}

const projectLanguageRoute = "PATCH /api/projects/{org}/{slug}"

func parseProjectWikiLanguage(raw json.RawMessage, omission string) (string, error) {
	if len(raw) == 0 && omission != "" {
		return omission, nil
	}
	if len(raw) == 0 || string(raw) == "null" {
		return "", fail(400, l10n.InvalidWikiLanguage)
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", fail(400, l10n.InvalidJSON)
	}
	tag, err := l10n.NormalizeTag(value)
	if err != nil {
		return "", fail(400, l10n.InvalidWikiLanguage)
	}
	return tag, nil
}

func (s *Server) createProject(w http.ResponseWriter, r *http.Request, uid string) error {
	var req *struct {
		Name         string          `json:"name"`
		Organization string          `json:"organization"`
		Slug         string          `json:"slug"`
		WikiLanguage json.RawMessage `json:"wiki_language"`
	}
	if err := decode(w, r, &req); err != nil {
		return err
	}
	if req == nil {
		return fail(400, l10n.InvalidJSON)
	}
	tag, err := parseProjectWikiLanguage(req.WikiLanguage, l10n.English)
	if err != nil {
		return err
	}
	req.Name = strings.TrimSpace(req.Name)
	if strings.Contains(req.Name, "/") {
		org, slug, _ := strings.Cut(req.Name, "/")
		if org == "" || strings.Contains(slug, "/") || req.Organization != "" {
			return fail(400, "use organization/project")
		}
		req.Organization, req.Slug, req.Name = org, slug, slug
	}
	if req.Name == "" || len(req.Name) > 100 {
		return fail(400, "name must contain 1–100 bytes")
	}
	if req.Slug == "" {
		req.Slug = projectSlug(req.Name)
	}
	if !validSlug(req.Slug) {
		return fail(400, "invalid project slug")
	}
	row := store.ProjectRow{ID: auth.Token()[:20], Slug: req.Slug, Created: time.Now().UnixMilli(), Data: store.ProjectData{Name: req.Name, WikiLanguage: tag}}
	// Check access before committing the organization, project and default Views.
	if _, err := s.Blobs.List(r.Context(), "projects/"+row.ID+"/"); err != nil {
		return err
	}
	var result model.Project
	if err := s.mutation(r, uid, func(q *store.Queries) error {
		if e := checkAccountActive(q, uid); e != nil {
			return e
		}
		var org model.Organization
		var e error
		if req.Organization == "" {
			org, e = personalOrg(q, uid)
			if e == nil && !org.Owners[uid] {
				return fail(404, l10n.OrganizationNotFound)
			}

		} else {
			org, e = orgOwner(q, req.Organization, uid)
		}
		if e != nil {
			return e
		}
		personalUser, e := q.PersonalOrgUserID(org.ID)
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		if e == nil && personalUser != uid {
			if e = checkAccountActive(q, personalUser); e != nil {
				return e
			}
		}
		row.OrgID = org.ID
		if _, e = q.ProjectBySlug(org.ID, row.Slug); e == nil {
			return fail(409, l10n.ProjectNameConflict)
		} else if !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		if e = q.PutProject(row); e != nil {
			return e
		}
		if e = q.PutProjectMember(row.ID, uid, "owner"); e != nil {
			return e
		}
		if e = seedSQLViews(q, row); e != nil {
			return e
		}
		result, e = projectProjection(q, row)
		return e
	}); err != nil {
		return err
	}
	jsonOut(w, 201, result)
	return nil
}

func (s *Server) wrapProjectLanguage() http.HandlerFunc {
	handle := s.wrap(s.updateProjectLanguage, true)
	return func(w http.ResponseWriter, r *http.Request) {
		if header := r.Header.Get("Authorization"); header != "" {
			token, ok := strings.CutPrefix(header, "Bearer ")
			if !ok || strings.TrimSpace(token) == "" {
				writeError(w, fail(401, l10n.LoginRequired))
				return
			}
		}
		key, principal, err := s.session(r)
		if err != nil {
			writeError(w, err)
			return
		}
		// Reject agent and job credentials before wrap resolves the namespace.
		if err := s.authorizeAgent(r, principal); err != nil {
			writeError(w, err)
			return
		}
		handle(w, r.WithContext(context.WithValue(r.Context(), authContextKey{}, requestIdentity{key: key, principal: principal})))
	}
}

func (s *Server) updateProjectLanguage(w http.ResponseWriter, r *http.Request, uid string) error {
	pid := r.PathValue("project")
	body := readBody(w, r)
	hook := s.httpMutation(r, uid, pid)
	var result model.Project
	var changed bool
	if err := s.Store.Write(r.Context(), func(q *store.Queries) error {
		if err := hook.check(q); err != nil {
			return err
		}
		role, err := q.ProjectRole(pid, uid)
		if err != nil {
			return err
		}
		if role != "owner" {
			return fail(403, l10n.ProjectOwnerRequired)
		}
		var req *struct {
			WikiLanguage json.RawMessage `json:"wiki_language"`
		}
		if err := body.decode(&req); err != nil {
			return err
		}
		if req == nil {
			return fail(400, l10n.InvalidJSON)
		}
		tag, err := parseProjectWikiLanguage(req.WikiLanguage, "")
		if err != nil {
			return err
		}
		row, err := q.Project(pid)
		if err != nil || row.Data.WikiLanguage == tag {
			return err
		}
		if err = q.SetProjectWikiLanguage(pid, tag); err != nil {
			return err
		}
		row.Data.WikiLanguage = tag
		result, err = projectProjection(q, row)
		if err != nil {
			return err
		}
		changed = true
		return hook.audit(q)
	}); err != nil {
		return err
	}
	if !changed {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	jsonOut(w, http.StatusOK, result)
	return nil
}

func seedSQLViews(q *store.Queries, p store.ProjectRow) error {
	title, prompt, status := projectMapTitle, prompts.ProjectMapRequest, "pending"
	return q.PutView(store.ViewRow{ProjectID: p.ID, ID: "vw_" + auth.Hash(p.ID + "/project-map")[:20], Slug: "project-map", CreatedAt: &p.Created, Data: store.ViewData{Title: &title, Prompt: &prompt, Status: &status}})
}
func (s *Server) members(w http.ResponseWriter, r *http.Request, uid string) error {
	out := []map[string]any{}
	if err := s.Store.Read(r.Context(), func(q *store.Queries) error {
		p, e := member(q, r.PathValue("project"), uid)
		if e != nil {
			return e
		}
		for id, role := range p.Members {
			u, e := q.User(id)
			if e != nil {
				return e
			}
			out = append(out, map[string]any{"id": id, "name": u.Data.Name, "email": u.Email, "role": role, "status": "active"})
		}
		if p.Members[uid] == "owner" {
			invites, e := q.ProjectInvites(p.ID)
			if e != nil {
				return e
			}
			for _, inv := range invites {
				if inv.UsedBy == nil && inv.Expires > time.Now().UnixMilli() {
					out = append(out, map[string]any{"id": inv.ID, "email": store.ValueString(inv.Data.Email), "role": "member", "status": "invited", "expires": storageDate(inv.Expires)})
				}
			}
		}
		return nil
	}); err != nil {
		return err
	}
	sort.Slice(out, func(i, j int) bool { return fmt.Sprint(out[i]["id"]) < fmt.Sprint(out[j]["id"]) })
	jsonOut(w, 200, out)
	return nil
}
func (s *Server) invite(w http.ResponseWriter, r *http.Request, uid string) error {
	var req struct {
		Email string `json:"email"`
	}
	if err := decode(w, r, &req); err != nil {
		return err
	}
	req.Email = strings.ToLower(strings.TrimSpace(req.Email))
	if req.Email != "" && (!strings.Contains(req.Email, "@") || len(req.Email) > 254) {
		return fail(400, "invalid email")
	}
	token := auth.Token()
	inv := store.InviteRow{ID: auth.Token()[:20], ProjectID: r.PathValue("project"), CreatedBy: uid, Expires: time.Now().Add(7 * 24 * time.Hour).UnixMilli(), TokenHash: auth.Hash(token), Data: store.InviteData{Email: store.NullableString(req.Email)}}
	if err := s.mutation(r, uid, func(q *store.Queries) error {
		_, e := owner(q, inv.ProjectID, uid)
		if e != nil {
			return e
		}
		if general, e := q.IsGeneralProject(inv.ProjectID); e != nil {
			return e
		} else if general {
			return fail(409, "your General wiki is private")
		}
		return q.PutInvite(inv)
	}); err != nil {
		return err
	}
	jsonOut(w, 201, map[string]any{"url": s.Config.BaseURL + "/invite/" + token, "expires": storageDate(inv.Expires), "email": req.Email})
	return nil
}
func activeInvite(q *store.Queries, hash string) (store.InviteRow, error) {
	inv, e := q.InviteByToken(hash)
	if errors.Is(e, sql.ErrNoRows) {
		return inv, fail(404, "invite not found")
	}
	if e != nil {
		return inv, e
	}
	if inv.UsedBy != nil || inv.Expires <= time.Now().UnixMilli() {
		return inv, fail(410, "invite expired or already used")
	}
	return inv, nil
}
func (s *Server) join(w http.ResponseWriter, r *http.Request, uid string) error {
	var req struct {
		Token string `json:"token"`
	}
	if err := decode(w, r, &req); err != nil {
		return err
	}
	if u, e := url.Parse(req.Token); e == nil && u.Host != "" {
		req.Token = strings.TrimPrefix(u.Path, "/invite/")
	}
	hash := auth.Hash(req.Token)
	var boundEmail string
	if err := s.Store.Read(r.Context(), func(q *store.Queries) error {
		inv, e := activeInvite(q, hash)
		boundEmail = store.ValueString(inv.Data.Email)
		return e
	}); err != nil {
		return err
	}
	verified := ""
	if boundEmail != "" {
		var err error
		verified, err = s.currentEmail(r, uid)
		if err != nil {
			return err
		}
	}
	var result model.Project
	if err := s.mutation(r, uid, func(q *store.Queries) error {
		inv, e := activeInvite(q, hash)
		if e != nil {
			return e
		}
		if inv.Data.Email != nil && !strings.EqualFold(*inv.Data.Email, verified) {
			return fail(403, "invite is restricted to a different verified email")
		}
		p, e := q.Project(inv.ProjectID)
		if errors.Is(e, sql.ErrNoRows) {
			return fail(404, l10n.ProjectNotFound)
		}
		if e != nil {
			return e
		}
		if p.Deleting {
			return fail(409, l10n.ProjectDeleting)
		}
		if _, e = q.ProjectRole(p.ID, uid); errors.Is(e, sql.ErrNoRows) {
			if e = q.PutProjectMember(p.ID, uid, "member"); e != nil {
				return e
			}
		} else if e != nil {
			return e
		}
		inv.UsedBy = &uid
		if e = q.PutInvite(inv); e != nil {
			return e
		}
		result, e = projectProjection(q, p)
		return e
	}); err != nil {
		return err
	}
	jsonOut(w, 200, result)
	return nil
}
func (s *Server) removeMember(w http.ResponseWriter, r *http.Request, uid string) error {
	err := s.mutation(r, uid, func(q *store.Queries) error {
		p, e := owner(q, r.PathValue("project"), uid)
		if e != nil {
			return e
		}
		target := r.PathValue("member")
		matches, e := q.UsersByEmail(target)
		if e != nil {
			return e
		}
		for _, user := range matches {
			if p.Members[user.ID] != "" {
				target = user.ID
				break
			}
		}
		if p.Members[target] == "owner" {
			return fail(400, "cannot remove the project owner")
		}
		if p.Members[target] == "" {
			return fail(404, "member not found")
		}
		if e = q.DeleteProjectMember(p.ID, target); e != nil {
			return e
		}
		return revokeAgents(q, target, p.ID)
	})
	if err == nil {
		jsonOut(w, 200, map[string]bool{"removed": true})
	}
	return err
}
func (s *Server) logout(w http.ResponseWriter, r *http.Request, uid string) error {
	key, principal, err := s.session(r)
	if err != nil {
		return err
	}
	if err = s.Store.Write(r.Context(), func(q *store.Queries) error {
		return q.DeleteSession(key)
	}); err != nil {
		return err
	}
	if principal.AgentID == "" {
		http.SetCookie(w, &http.Cookie{Name: "kioku_session", Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: strings.HasPrefix(s.Config.BaseURL, "https://"), SameSite: http.SameSiteLaxMode})
	}
	jsonOut(w, 200, map[string]bool{"logged_out": true})
	return nil
}
