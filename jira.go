package main

// Jira REST-weergave: zet de gegenereerde wereld om in Jira Server/DC-achtige JSON.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const jiraTime = "2006-01-02T15:04:05.000-0700"

func jt(t time.Time) string { return t.Format(jiraTime) }

// ---------- custom fields ----------

// customValue geeft de interne waarde van een custom field voor een issue (nil = leeg).
func (s *Store) customValue(i *Issue, f *FieldCfg) any {
	if !applies(f, i.Project.Key, i.Type.Name) {
		return nil
	}
	if fr := f.fill(); fr < 1 && s.hash01(i.Key, f.ID, "fill") >= fr {
		return nil
	}
	switch f.Role {
	case "commitment":
		if id := i.Options[f.ID]; id != "" {
			for k := range f.Options {
				if f.Options[k].ID == id {
					return &f.Options[k]
				}
			}
		}
		return nil
	case "team":
		if i.Team != nil {
			return i.Team
		}
	case "sprint":
		if len(i.Sprints) > 0 {
			return i.Sprints
		}
	case "sprintLegacy":
		if len(s.pis) > 1 && i.Created.Before(s.pis[1].Start) {
			return fmt.Sprintf("Oude sprint %d", 1+int(s.hash01(i.Key, "legacy")*40))
		}
	case "storyPoints":
		if i.points > 0 {
			return i.points
		}
	case "epicLink":
		if i.Epic != nil {
			return i.Epic
		}
	case "parentLink":
		if i.Feature != nil {
			return i.Feature
		}
	case "devStart", "devEndFirst", "devEndLast":
		a, b, c := s.statusMoments(i)
		m := map[string]*time.Time{"devStart": a, "devEndFirst": b, "devEndLast": c}[f.Role]
		if m != nil {
			return *m
		}
	case "random":
		h := s.hash01(i.Key, f.ID, "v")
		switch f.Type {
		case "option":
			total := 0.0
			for _, o := range f.Options {
				total += o.Weight
			}
			x := h * total
			for k := range f.Options {
				if x -= f.Options[k].Weight; x <= 0 {
					return &f.Options[k]
				}
			}
		case "number":
			mx := f.Max
			if mx == 0 && f.Min == 0 {
				mx = 100
			}
			return float64(int(f.Min + h*(mx-f.Min)))
		case "date", "datetime":
			return i.Created.Add(time.Duration(h*60) * day)
		case "labels":
			return []string{fmt.Sprintf("label%d", int(h*5)+1)}
		default:
			return fmt.Sprintf("%s %d", f.Name, int(h*1000))
		}
	}
	return nil
}

func (s *Store) customStrings(i *Issue, f *FieldCfg) []string {
	switch v := s.customValue(i, f).(type) {
	case *Option:
		return []string{v.Value, v.ID}
	case *Team:
		return []string{v.Name, strconv.Itoa(v.ID)}
	case []*Sprint:
		var o []string
		for _, x := range v {
			o = append(o, x.Name, strconv.Itoa(x.ID))
		}
		return o
	case *Issue:
		return []string{v.Key, strconv.Itoa(v.ID)}
	case float64:
		return []string{strconv.FormatFloat(v, 'f', -1, 64)}
	case string:
		return []string{v}
	case []string:
		return v
	case time.Time:
		return []string{v.Format("2006-01-02")}
	}
	return nil
}

func (s *Store) optionJSON(base, id, value string) map[string]any {
	return map[string]any{"self": base + "/rest/api/2/customFieldOption/" + id, "value": value, "id": id, "disabled": false}
}

func (s *Store) sprintJSON(sp *Sprint) any {
	if s.cfg.Server.SprintFormat == "object" {
		m := map[string]any{"id": sp.ID, "name": sp.Name, "state": sp.State, "boardId": sp.BoardID, "goal": sp.Goal,
			"startDate": sp.Start.UTC().Format("2006-01-02T15:04:05.000Z"), "endDate": sp.End.UTC().Format("2006-01-02T15:04:05.000Z")}
		if sp.State == "closed" {
			m["completeDate"] = sp.End.UTC().Format("2006-01-02T15:04:05.000Z")
		}
		return m
	}
	iso := func(t time.Time, ok bool) string {
		if !ok {
			return "<null>"
		}
		return t.Format("2006-01-02T15:04:05.000-07:00")
	}
	return fmt.Sprintf("com.atlassian.greenhopper.service.sprint.Sprint@%x[id=%d,rapidViewId=%d,state=%s,name=%s,startDate=%s,endDate=%s,completeDate=%s,activatedDate=%s,sequence=%d,goal=,autoStartStop=false,synced=false]",
		0x1a2b3c+sp.ID*7919, sp.ID, sp.BoardID, strings.ToUpper(sp.State), sp.Name, iso(sp.Start, sp.State != "future"), iso(sp.End, sp.State != "future"),
		iso(sp.End, sp.State == "closed"), iso(sp.Start, sp.State != "future"), sp.ID)
}

func (s *Store) customJSON(base string, i *Issue, f *FieldCfg) any {
	v := s.customValue(i, f)
	switch x := v.(type) {
	case nil:
		return nil
	case *Option:
		return s.optionJSON(base, x.ID, x.Value)
	case *Team:
		switch f.Format {
		case "string":
			return x.Name
		case "array":
			return []any{s.optionJSON(base, strconv.Itoa(x.ID), x.Name)}
		}
		return s.optionJSON(base, strconv.Itoa(x.ID), x.Name)
	case []*Sprint:
		var o []any
		for _, sp := range x {
			o = append(o, s.sprintJSON(sp))
		}
		return o
	case *Issue:
		switch f.Format {
		case "object":
			return map[string]any{"id": strconv.Itoa(x.ID), "key": x.Key}
		case "advancedRoadmaps":
			return map[string]any{"hasEpicLinkFieldDependency": false, "showField": true,
				"data": map[string]any{"id": x.ID, "key": x.Key, "keyNum": x.Num, "title": x.Summary, "summary": x.Summary, "projectId": x.Project.ID, "issueTypeId": x.Type.ID}}
		}
		return x.Key
	case time.Time:
		if f.Type == "date" {
			return x.Format("2006-01-02")
		}
		return jt(x)
	}
	return v
}

// ---------- issue-JSON ----------

type fieldFilter func(string) bool

func parseFieldFilter(list []string) fieldFilter {
	inc, exc := map[string]bool{}, map[string]bool{}
	all := len(list) == 0
	for _, raw := range list {
		for _, f := range strings.Split(raw, ",") {
			f = strings.ToLower(strings.TrimSpace(f))
			switch {
			case f == "":
			case f == "*all" || f == "*navigable":
				all = true
			case strings.HasPrefix(f, "-"):
				exc[f[1:]] = true
			default:
				inc[f] = true
			}
		}
	}
	if len(inc) == 0 && len(exc) > 0 {
		all = true
	}
	return func(name string) bool {
		n := strings.ToLower(name)
		return !exc[n] && (all || inc[n])
	}
}

func (s *Store) userJSON(base string, u *User) any {
	if u == nil {
		return nil
	}
	return map[string]any{"self": base + "/rest/api/2/user?username=" + u.Name, "name": u.Name, "key": u.Key, "emailAddress": u.Email,
		"displayName": u.DisplayName, "active": true, "timeZone": s.cfg.Server.TimeZone}
}

func (s *Store) statusJSON(base string, st *Status) map[string]any {
	return map[string]any{"self": base + "/rest/api/2/status/" + st.ID, "description": "", "iconUrl": base + "/images/icons/statuses/generic.png",
		"name": st.Name, "id": st.ID, "statusCategory": map[string]any{"self": base + "/rest/api/2/statuscategory/" + catID(st.Category),
			"id": atoi(catID(st.Category)), "key": st.Category, "colorName": map[string]string{"new": "blue-gray", "indeterminate": "yellow", "done": "green"}[st.Category], "name": catName(st.Category)}}
}

func (s *Store) typeJSON(base string, t *IssueType) map[string]any {
	return map[string]any{"self": base + "/rest/api/2/issuetype/" + t.ID, "id": t.ID, "description": "", "iconUrl": base + "/images/icons/issuetypes/" + strings.ToLower(t.Name) + ".svg",
		"name": t.Name, "subtask": t.Subtask, "avatarId": 10300}
}

func (s *Store) projectJSON(base string, p *Project, full bool) map[string]any {
	m := map[string]any{"self": base + "/rest/api/2/project/" + strconv.Itoa(p.ID), "id": strconv.Itoa(p.ID), "key": p.Key, "name": p.Name, "projectTypeKey": "software",
		"avatarUrls": map[string]string{"48x48": base + "/secure/projectavatar?avatarId=10324"}}
	if p.Category != nil {
		m["projectCategory"] = s.categoryJSON(base, p.Category)
	}
	if full {
		m["lead"] = s.userJSON(base, p.Lead)
		var comps, vers []any
		for _, c := range p.Components {
			comps = append(comps, s.componentJSON(base, c))
		}
		for _, v := range p.Versions {
			vers = append(vers, s.versionJSON(base, v))
		}
		m["components"], m["versions"] = comps, vers
		var types []any
		for _, t := range s.issueTypes {
			types = append(types, s.typeJSON(base, t))
		}
		m["issueTypes"] = types
	}
	return m
}

func (s *Store) categoryJSON(base string, c *Category) map[string]any {
	return map[string]any{"self": base + "/rest/api/2/projectCategory/" + strconv.Itoa(c.ID), "id": strconv.Itoa(c.ID), "name": c.Name, "description": ""}
}
func (s *Store) componentJSON(base string, c *Component) map[string]any {
	return map[string]any{"self": base + "/rest/api/2/component/" + strconv.Itoa(c.ID), "id": strconv.Itoa(c.ID), "name": c.Name}
}
func (s *Store) versionJSON(base string, v *Version) map[string]any {
	// Zoals Jira: een ontbrekende datum betekent dat het veld helemaal niet in het antwoord staat.
	m := map[string]any{"self": base + "/rest/api/2/version/" + strconv.Itoa(v.ID), "id": strconv.Itoa(v.ID), "name": v.Name, "description": "",
		"archived": false, "released": v.Released, "projectId": v.Project.ID}
	if !v.NoStart {
		m["startDate"], m["userStartDate"] = v.Start.Format("2006-01-02"), v.Start.Format("2/Jan/06")
	}
	if !v.NoRelease {
		m["releaseDate"], m["userReleaseDate"] = v.Release.Format("2006-01-02"), v.Release.Format("2/Jan/06")
	}
	return m
}

func (s *Store) refJSON(base string, i *Issue) map[string]any {
	return map[string]any{"id": strconv.Itoa(i.ID), "key": i.Key, "self": base + "/rest/api/2/issue/" + strconv.Itoa(i.ID),
		"fields": map[string]any{"summary": i.Summary, "status": s.statusJSON(base, i.Status), "priority": map[string]any{"name": i.Priority}, "issuetype": s.typeJSON(base, i.Type)}}
}

func (s *Store) issueJSON(base string, i *Issue, want fieldFilter, expand string) map[string]any {
	f := map[string]any{}
	put := func(k string, v func() any) {
		if want(k) {
			f[k] = v()
		}
	}
	put("summary", func() any { return i.Summary })
	put("issuetype", func() any { return s.typeJSON(base, i.Type) })
	put("project", func() any { return s.projectJSON(base, i.Project, false) })
	put("status", func() any { return s.statusJSON(base, i.Status) })
	put("created", func() any { return jt(i.Created) })
	put("updated", func() any { return jt(i.Updated) })
	put("resolutiondate", func() any {
		if i.ResolutionDate == nil {
			return nil
		}
		return jt(*i.ResolutionDate)
	})
	put("resolution", func() any {
		if i.Resolution == nil {
			return nil
		}
		return map[string]any{"self": base + "/rest/api/2/resolution/" + i.Resolution.ID, "id": i.Resolution.ID, "name": i.Resolution.Name, "description": ""}
	})
	put("fixVersions", func() any {
		o := []any{}
		for _, v := range i.Versions {
			o = append(o, s.versionJSON(base, v))
		}
		return o
	})
	put("components", func() any {
		o := []any{}
		for _, c := range i.Components {
			o = append(o, s.componentJSON(base, c))
		}
		return o
	})
	put("labels", func() any { return append([]string{}, i.Labels...) })
	put("assignee", func() any { return s.userJSON(base, i.Assignee) })
	put("reporter", func() any { return s.userJSON(base, i.Reporter) })
	put("priority", func() any {
		return map[string]any{"self": base + "/rest/api/2/priority/3", "name": i.Priority, "id": "3"}
	})
	put("issuelinks", func() any {
		o := []any{}
		for _, l := range i.Links {
			lt := map[string]any{"id": "10000", "name": "Blocks", "inward": "is blocked by", "outward": "blocks"}
			if l.Type == "Relates" {
				lt = map[string]any{"id": "10003", "name": "Relates", "inward": "relates to", "outward": "relates to"}
			}
			m := map[string]any{"id": strconv.Itoa(l.ID), "self": base + "/rest/api/2/issueLink/" + strconv.Itoa(l.ID), "type": lt}
			if l.Outward == i {
				m["outwardIssue"] = s.refJSON(base, l.Inward)
			} else {
				m["inwardIssue"] = s.refJSON(base, l.Outward)
			}
			o = append(o, m)
		}
		return o
	})
	put("subtasks", func() any {
		o := []any{}
		for _, x := range i.Subtasks {
			o = append(o, s.refJSON(base, x))
		}
		return o
	})
	if i.Parent != nil {
		put("parent", func() any { return s.refJSON(base, i.Parent) })
	}
	for k := range s.cfg.CustomFields {
		cf := &s.cfg.CustomFields[k]
		if want(cf.ID) {
			f[cf.ID] = s.customJSON(base, i, cf)
		}
	}
	out := map[string]any{"expand": "operations,versionedRepresentations,editmeta,changelog,renderedFields", "id": strconv.Itoa(i.ID),
		"self": base + "/rest/api/2/issue/" + strconv.Itoa(i.ID), "key": i.Key, "fields": f}
	exp := strings.ToLower(expand)
	if strings.Contains(exp, "changelog") {
		h := s.historiesJSON(base, i)
		total := len(h)
		if mx := s.cfg.Server.ChangelogEmbedMax; mx > 0 && len(h) > mx {
			h = h[:mx]
		}
		out["changelog"] = map[string]any{"startAt": 0, "maxResults": len(h), "total": total, "histories": h}
	}
	if strings.Contains(exp, "names") {
		names := map[string]string{}
		for _, fd := range s.fields {
			if want(fd.ID) {
				names[fd.ID] = fd.Name
			}
		}
		out["names"] = names
	}
	return out
}

func (s *Store) historiesJSON(base string, i *Issue) []any {
	o := []any{}
	for _, h := range i.Histories {
		var items []any
		for _, it := range h.Items {
			items = append(items, map[string]any{"field": it.Field, "fieldtype": it.FieldType, "fieldId": it.FieldID,
				"from": it.From, "fromString": it.FromString, "to": it.To, "toString": it.ToString})
		}
		o = append(o, map[string]any{"id": strconv.Itoa(h.ID), "author": s.userJSON(base, h.Author), "created": jt(h.Created), "items": items})
	}
	return o
}

func (s *Store) fieldJSON(f *FieldDef) map[string]any {
	m := map[string]any{"id": f.ID, "name": f.Name, "custom": f.Custom, "orderable": true, "navigable": true, "searchable": true,
		"clauseNames": []string{strings.ToLower(f.ID)}}
	sch := map[string]any{"type": f.SchemaType}
	if f.Custom {
		num := strings.TrimPrefix(f.ID, "customfield_")
		m["clauseNames"] = []string{"cf[" + num + "]", f.Name}
		sch["custom"] = f.CustomKey
		sch["customId"] = atoi(num)
		if f.Items != "" {
			sch["items"] = f.Items
		}
	} else {
		sch["system"] = f.ID
	}
	m["schema"] = sch
	return m
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

// ---------- handlers ----------

func (a *App) jiraAPI(w http.ResponseWriter, r *http.Request, s *Store, path string) {
	base := a.base(r)
	q := r.URL.Query()
	path = strings.Replace(path, "/rest/api/latest/", "/rest/api/2/", 1)
	path = strings.TrimRight(path, "/")
	seg := strings.Split(strings.TrimPrefix(path, "/rest/api/2/"), "/")
	if strings.HasPrefix(path, "/rest/agile/1.0/") {
		a.agileAPI(w, r, s, strings.Split(strings.TrimPrefix(path, "/rest/agile/1.0/"), "/"), base)
		return
	}
	if !strings.HasPrefix(path, "/rest/api/2/") {
		notFound(w)
		return
	}
	if r.Method != http.MethodGet && !(r.Method == http.MethodPost && seg[0] == "search") {
		writeJSON(w, 405, jiraErr("Jiraf is alleen-lezen: alleen GET (en POST /search) worden ondersteund."))
		return
	}
	switch seg[0] {
	case "myself":
		u := s.cfg.Server.User
		writeJSON(w, 200, map[string]any{"self": base + "/rest/api/2/user?username=" + u.Name, "key": u.Key, "name": u.Name, "emailAddress": u.Email,
			"displayName": u.DisplayName, "active": true, "timeZone": s.cfg.Server.TimeZone, "locale": "nl_NL", "groups": map[string]any{"size": 1, "items": []any{}}})
	case "serverInfo":
		writeJSON(w, 200, map[string]any{"baseUrl": base, "version": "9.12.0", "versionNumbers": []int{9, 12, 0}, "deploymentType": "Server",
			"buildNumber": 912000, "serverTime": jt(s.now), "serverTitle": "Jiraf (Jira-mock)"})
	case "field":
		o := []any{}
		for _, f := range s.fields {
			o = append(o, s.fieldJSON(f))
		}
		writeJSON(w, 200, o)
	case "status":
		if len(seg) > 1 {
			for _, st := range s.statuses {
				if st.ID == seg[1] || strings.EqualFold(st.Name, seg[1]) {
					writeJSON(w, 200, s.statusJSON(base, st))
					return
				}
			}
			notFound(w)
			return
		}
		o := []any{}
		for _, st := range s.statuses {
			o = append(o, s.statusJSON(base, st))
		}
		writeJSON(w, 200, o)
	case "statuscategory":
		o := []any{}
		for _, c := range []string{"new", "indeterminate", "done"} {
			o = append(o, map[string]any{"id": atoi(catID(c)), "key": c, "name": catName(c)})
		}
		writeJSON(w, 200, o)
	case "resolution":
		o := []any{}
		for _, x := range s.resolutions {
			o = append(o, map[string]any{"self": base + "/rest/api/2/resolution/" + x.ID, "id": x.ID, "name": x.Name, "description": ""})
		}
		writeJSON(w, 200, o)
	case "priority":
		o := []any{}
		for k, n := range []string{"Highest", "High", "Medium", "Low", "Lowest"} {
			o = append(o, map[string]any{"id": strconv.Itoa(k + 1), "name": n})
		}
		writeJSON(w, 200, o)
	case "issuetype":
		o := []any{}
		for _, t := range s.issueTypes {
			o = append(o, s.typeJSON(base, t))
		}
		writeJSON(w, 200, o)
	case "projectCategory":
		o := []any{}
		for _, c := range s.categories {
			o = append(o, s.categoryJSON(base, c))
		}
		writeJSON(w, 200, o)
	case "project":
		if len(seg) == 1 {
			o := []any{}
			for _, p := range s.projects {
				o = append(o, s.projectJSON(base, p, false))
			}
			writeJSON(w, 200, o)
			return
		}
		p := s.projByKey[strings.ToUpper(seg[1])]
		if p == nil {
			for _, x := range s.projects {
				if strconv.Itoa(x.ID) == seg[1] {
					p = x
				}
			}
		}
		if p == nil {
			writeJSON(w, 404, jiraErr("No project could be found with key '"+seg[1]+"'."))
			return
		}
		switch {
		case len(seg) == 2:
			writeJSON(w, 200, s.projectJSON(base, p, true))
		case seg[2] == "versions":
			o := []any{}
			for _, v := range p.Versions {
				o = append(o, s.versionJSON(base, v))
			}
			writeJSON(w, 200, o)
		case seg[2] == "components":
			o := []any{}
			for _, c := range p.Components {
				o = append(o, s.componentJSON(base, c))
			}
			writeJSON(w, 200, o)
		case seg[2] == "statuses":
			o := []any{}
			for _, t := range s.issueTypes {
				var sts []any
				for _, st := range s.statuses {
					sts = append(sts, s.statusJSON(base, st))
				}
				o = append(o, map[string]any{"id": t.ID, "name": t.Name, "subtask": t.Subtask, "statuses": sts})
			}
			writeJSON(w, 200, o)
		default:
			notFound(w)
		}
	case "version":
		for _, p := range s.projects {
			for _, v := range p.Versions {
				if len(seg) > 1 && strconv.Itoa(v.ID) == seg[1] {
					writeJSON(w, 200, s.versionJSON(base, v))
					return
				}
			}
		}
		notFound(w)
	case "search":
		a.searchHandler(w, r, s, base)
	case "issue":
		if len(seg) < 2 {
			notFound(w)
			return
		}
		key, _ := url.PathUnescape(seg[1])
		i := s.byKey[strings.ToUpper(key)]
		if i == nil {
			i = s.byID[key]
		}
		if i == nil {
			writeJSON(w, 404, jiraErr("Issue Does Not Exist"))
			return
		}
		if len(seg) == 3 && seg[2] == "changelog" {
			h := s.historiesJSON(base, i)
			start, max := intParam(q.Get("startAt"), 0), intParam(q.Get("maxResults"), 100)
			if max > 100 || max <= 0 {
				max = 100
			}
			page := h[min(start, len(h)):min(start+max, len(h))]
			writeJSON(w, 200, map[string]any{"self": base + "/rest/api/2/issue/" + i.Key + "/changelog", "startAt": start, "maxResults": max,
				"total": len(h), "isLast": start+len(page) >= len(h), "values": page})
			return
		}
		if len(seg) > 2 {
			notFound(w)
			return
		}
		writeJSON(w, 200, s.issueJSON(base, i, parseFieldFilter(q["fields"]), q.Get("expand")))
	default:
		notFound(w)
	}
}

func (a *App) searchHandler(w http.ResponseWriter, r *http.Request, s *Store, base string) {
	q := r.URL.Query()
	jql, start, max, fields, expand := q.Get("jql"), intParam(q.Get("startAt"), 0), intParam(q.Get("maxResults"), 50), q["fields"], q.Get("expand")
	if r.Method == http.MethodPost {
		var body struct {
			JQL        string   `json:"jql"`
			StartAt    int      `json:"startAt"`
			MaxResults *int     `json:"maxResults"`
			Fields     []string `json:"fields"`
			Expand     []string `json:"expand"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, 400, jiraErr("Ongeldige JSON in request body"))
			return
		}
		jql, start, fields, expand = body.JQL, body.StartAt, body.Fields, strings.Join(body.Expand, ",")
		if body.MaxResults != nil {
			max = *body.MaxResults
		}
	}
	if max < 0 {
		max = 50
	}
	if max > s.cfg.Server.SearchMaxResults {
		max = s.cfg.Server.SearchMaxResults
	}
	list, err := s.search(jql)
	if err != nil {
		writeJSON(w, 400, jiraErr(err.Error()))
		return
	}
	want := parseFieldFilter(fields)
	start = max0(start)
	end := min(start+max, len(list))
	issues := []any{}
	for _, i := range list[min(start, len(list)):end] {
		issues = append(issues, s.issueJSON(base, i, want, expand))
	}
	writeJSON(w, 200, map[string]any{"expand": "names,schema", "startAt": start, "maxResults": max, "total": len(list), "issues": issues})
}

func (a *App) agileAPI(w http.ResponseWriter, r *http.Request, s *Store, seg []string, base string) {
	q := r.URL.Query()
	start, max := intParam(q.Get("startAt"), 0), intParam(q.Get("maxResults"), 50)
	if max <= 0 || max > 50 {
		max = 50
	}
	page := func(values []any) {
		end := min(start+max, len(values))
		writeJSON(w, 200, map[string]any{"maxResults": max, "startAt": start, "total": len(values), "isLast": end >= len(values), "values": values[min(start, len(values)):end]})
	}
	boardJSON := func(t *Team) map[string]any {
		return map[string]any{"id": t.BoardID, "self": base + "/rest/agile/1.0/board/" + strconv.Itoa(t.BoardID), "name": t.Name + " board", "type": "scrum",
			"location": map[string]any{"projectId": t.Project.ID, "projectKey": t.Project.Key, "projectName": t.Project.Name, "displayName": t.Project.Name + " (" + t.Project.Key + ")"}}
	}
	sprintObj := func(sp *Sprint) map[string]any {
		m := map[string]any{"id": sp.ID, "self": base + "/rest/agile/1.0/sprint/" + strconv.Itoa(sp.ID), "state": sp.State, "name": sp.Name, "originBoardId": sp.BoardID, "goal": sp.Goal}
		if sp.State != "future" {
			m["startDate"], m["endDate"] = sp.Start.Format("2006-01-02T15:04:05.000-07:00"), sp.End.Format("2006-01-02T15:04:05.000-07:00")
		}
		if sp.State == "closed" {
			m["completeDate"] = sp.End.Format("2006-01-02T15:04:05.000-07:00")
		}
		return m
	}
	team := func(id string) *Team {
		for _, t := range s.teams {
			if strconv.Itoa(t.BoardID) == id {
				return t
			}
		}
		return nil
	}
	issuesFor := func(filter func(*Issue) bool) {
		list, err := s.search(q.Get("jql"))
		if err != nil {
			writeJSON(w, 400, jiraErr(err.Error()))
			return
		}
		var sel []*Issue
		for _, i := range list {
			if filter(i) {
				sel = append(sel, i)
			}
		}
		want := parseFieldFilter(q["fields"])
		end := min(start+max, len(sel))
		issues := []any{}
		for _, i := range sel[min(start, len(sel)):end] {
			issues = append(issues, s.issueJSON(base, i, want, q.Get("expand")))
		}
		writeJSON(w, 200, map[string]any{"expand": "names,schema", "startAt": start, "maxResults": max, "total": len(sel), "issues": issues})
	}
	switch {
	case seg[0] == "board" && len(seg) == 1:
		var o []any
		pk := strings.ToUpper(q.Get("projectKeyOrId"))
		for _, t := range s.teams {
			if pk == "" || t.Project.Key == pk || strconv.Itoa(t.Project.ID) == pk {
				o = append(o, boardJSON(t))
			}
		}
		page(o)
	case seg[0] == "board" && len(seg) >= 2:
		t := team(seg[1])
		if t == nil {
			writeJSON(w, 404, jiraErr("Board does not exist or you do not have permission to see it."))
			return
		}
		switch {
		case len(seg) == 2:
			writeJSON(w, 200, boardJSON(t))
		case seg[2] == "sprint":
			states := map[string]bool{}
			for _, x := range strings.Split(q.Get("state"), ",") {
				if x != "" {
					states[strings.ToLower(x)] = true
				}
			}
			var o []any
			for _, sp := range t.Sprints {
				if len(states) == 0 || states[sp.State] {
					o = append(o, sprintObj(sp))
				}
			}
			page(o)
		case seg[2] == "issue":
			issuesFor(func(i *Issue) bool { return i.Team == t && !i.Type.Subtask })
		case seg[2] == "configuration":
			cfg := map[string]any{"id": t.BoardID, "name": t.Name + " board", "type": "scrum"}
			for _, f := range s.cfg.CustomFields {
				if f.Role == "storyPoints" {
					cfg["estimation"] = map[string]any{"type": "field", "field": map[string]any{"fieldId": f.ID, "displayName": f.Name}}
					break
				}
			}
			writeJSON(w, 200, cfg)
		default:
			notFound(w)
		}
	case seg[0] == "sprint" && len(seg) >= 2:
		sp := s.sprintByID[atoi(seg[1])]
		if sp == nil {
			writeJSON(w, 404, jiraErr("Sprint does not exist."))
			return
		}
		if len(seg) == 2 {
			writeJSON(w, 200, sprintObj(sp))
			return
		}
		if seg[2] == "issue" {
			issuesFor(func(i *Issue) bool {
				for _, x := range i.Sprints {
					if x == sp {
						return true
					}
				}
				return false
			})
			return
		}
		notFound(w)
	default:
		notFound(w)
	}
}

// ---------- Radix-configuratie die bij de gegenereerde data past ----------

func (s *Store) radixConfig(base string) string {
	c := s.cfg
	var commit *FieldCfg
	team, parent, epicLink := "", "", ""
	overrides := map[string]any{}
	for i := range c.CustomFields {
		f := &c.CustomFields[i]
		switch f.Role {
		case "commitment":
			if commit == nil && applies(f, "", "Epic") || commit == nil && len(f.Projects) == 0 {
				commit = f
			}
		case "team":
			if len(f.Projects) > 0 && applies(f, f.Projects[0], "Epic") {
				for _, p := range f.Projects {
					overrides[strings.ToUpper(p)] = map[string]any{"fields": map[string]any{"team": f.ID}}
				}
			}
		case "parentLink":
			if parent == "" {
				parent = f.ID
			}
		case "epicLink":
			if epicLink == "" {
				epicLink = f.ID
			}
		}
	}
	_ = team
	var committed, uncommitted, oos []string
	optionIDs := map[string]string{}
	fields := map[string]any{"team": nil, "parent": nil}
	commitment := map[string]any{"graceDays": 7}
	if commit != nil {
		fields["commitment"], fields["commitmentName"] = commit.ID, commit.Name
		for _, o := range commit.Options {
			switch o.Class {
			case "committed":
				committed = append(committed, o.Value)
				optionIDs[o.ID] = o.Class
			case "uncommitted":
				uncommitted = append(uncommitted, o.Value)
				optionIDs[o.ID] = o.Class
			case "outOfScope":
				oos = append(oos, o.Value)
				optionIDs[o.ID] = o.Class
			}
		}
		commitment["committed"], commitment["uncommitted"], commitment["outOfScope"], commitment["optionIds"] = committed, uncommitted, oos, optionIDs
	}
	if parent != "" {
		fields["parent"] = parent
	}
	childFields := []string{"parent"}
	if epicLink != "" {
		childFields = append(childFields, "cf["+strings.TrimPrefix(epicLink, "customfield_")+"]")
	}
	var closed, closedNot []string
	for _, st := range s.statuses {
		if st.Category == "done" {
			closed = append(closed, st.Name)
		}
	}
	if c.Workflows.RejectStatus != "" {
		closedNot = append(closedNot, c.Workflows.RejectStatus)
	}
	ep := c.Workflows.Epic
	var resLess, startSt []string
	for _, x := range ep {
		if strings.EqualFold(x, "Implementatie") {
			resLess = append(resLess, x)
		}
	}
	if len(ep) > 2 {
		startSt = append(startSt, ep[1:min(3, len(ep)-1)]...)
	}
	pfx := c.Generator.PINamePattern
	if i := strings.Index(pfx, "{"); i >= 0 {
		pfx = pfx[:i]
	}
	var arts []any
	for _, cat := range s.categories {
		var keys []string
		for _, p := range s.projects {
			if p.Category == cat {
				keys = append(keys, p.Key)
			}
		}
		arts = append(arts, map[string]any{"id": slug(cat.Name), "label": cat.Name, "projects": keys})
	}
	groups := []any{}
	seen := map[string]bool{}
	for _, p := range c.Projects {
		for _, comp := range p.Components {
			if !seen["c"+comp] {
				seen["c"+comp] = true
				groups = append(groups, map[string]any{"id": slug(comp), "label": comp, "match": map[string]any{"componentsAny": []string{comp}}})
			}
		}
		for _, l := range p.Labels {
			if !seen["l"+l] {
				seen["l"+l] = true
				groups = append(groups, map[string]any{"id": slug(l), "label": l, "match": map[string]any{"labelsAny": []string{l}}})
			}
		}
	}
	cfg := map[string]any{
		"jiraUrl":    base,
		"issueTypes": map[string]any{"primary": []string{"Epic"}},
		"fields":     fields,
		"commitment": commitment,
		"pi": map[string]any{"windowMode": "union", "versionNamePattern": "^" + regexp.QuoteMeta(pfx), "bufferBeforeDays": 7, "bufferAfterDays": 7,
			"bufferChoices": []int{0, 7, 14}, "bufferExcludedResolutions": []string{}, "allocationPolicy": "membership-first"},
		"sleMetric": "cycle", "agingPIpct": 75,
		"history": map[string]any{"cacheHours": 24},
		"workflow": map[string]any{"resolutionlessDeliveryStatuses": nonNil(resLess), "startStatuses": nonNil(startSt), "activeStatuses": nonNil(c.Workflows.ActiveStatuses),
			"closedStatuses": nonNil(closed), "closedNotDeliveredStatuses": nonNil(closedNot), "deliveredStatuses": nil, "countResolutionlessDone": false},
		"links":            map[string]any{"dependencyTypes": nil, "workTypes": nil, "workFallback": true, "childFields": childFields},
		"arts":             arts,
		"sharedGroups":     groups,
		"projectOverrides": overrides,
		"optional":         map[string]any{"teamFlow": true, "teamIssueTypes": []string{"Story", "Bug"}, "teamFlowLimit": 3000},
	}
	for _, p := range c.Projects {
		if p.TeamComponentPrefix != "" {
			cfg["teamComponentPattern"] = "^" + regexp.QuoteMeta(p.TeamComponentPrefix)
			break
		}
	}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	return "// Gegenereerd door Jiraf: Radix ART-configuratie die past bij de huidige mockdata.\n// Synthetische testdata; niet voor productie.\nwindow.RADIX_ART_CONFIG = " + string(b) + ";\n"
}

func nonNil(a []string) []string {
	if a == nil {
		return []string{}
	}
	return a
}

func slug(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if b.Len() > 0 && !strings.HasSuffix(b.String(), "-") {
			b.WriteRune('-')
		}
	}
	return strings.Trim(b.String(), "-")
}

// ---------- kleine helpers ----------

func jiraErr(msg string) map[string]any {
	return map[string]any{"errorMessages": []string{msg}, "errors": map[string]any{}}
}
func notFound(w http.ResponseWriter) {
	writeJSON(w, 404, jiraErr("Niet gevonden (Jiraf kent dit endpoint niet)."))
}
func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json;charset=UTF-8")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}
func intParam(v string, def int) int {
	if n, err := strconv.Atoi(v); err == nil {
		return n
	}
	return def
}
func max0(n int) int {
	if n < 0 {
		return 0
	}
	return n
}

// stats voor de GUI
func (s *Store) stats() map[string]any {
	type row struct {
		Project  string         `json:"project"`
		Category string         `json:"category"`
		Teams    int            `json:"teams"`
		Types    map[string]int `json:"types"`
		Done     int            `json:"done"`
		Total    int            `json:"total"`
	}
	rows := map[string]*row{}
	var order []string
	for _, p := range s.projects {
		cat := ""
		if p.Category != nil {
			cat = p.Category.Name
		}
		rows[p.Key] = &row{Project: p.Key, Category: cat, Teams: len(p.Teams), Types: map[string]int{}}
		order = append(order, p.Key)
	}
	hist := 0
	for _, i := range s.issues {
		r := rows[i.Project.Key]
		r.Types[i.Type.Name]++
		r.Total++
		if i.Status.Category == "done" {
			r.Done++
		}
		hist += len(i.Histories)
	}
	out := []any{}
	sort.Strings(order)
	for _, k := range order {
		out = append(out, rows[k])
	}
	var pis []string
	for _, p := range s.pis {
		pis = append(pis, p.Name)
	}
	return map[string]any{"now": jt(s.now), "generatedAt": jt(s.generatedAt), "issues": len(s.issues), "histories": hist, "sprints": len(s.sprints),
		"teams": len(s.teams), "projects": out, "pis": pis}
}

// scrumConfig levert window.RADIX_CONFIG voor Radix Scrum (teamdashboard per bord).
func (s *Store) scrumConfig(base string) string {
	sp, team := "", ""
	for i := range s.cfg.CustomFields {
		f := &s.cfg.CustomFields[i]
		switch {
		case f.Role == "storyPoints" && sp == "" && applies(f, f.firstProject(), "Story"):
			sp = f.ID
		case f.Role == "team" && team == "" && len(f.Projects) == 0 && applies(f, "", "Story"):
			team = f.ID
		}
	}
	fields := map[string]any{"storyPoints": nil, "team": nil}
	if sp != "" {
		fields["storyPoints"] = sp
	}
	if team != "" {
		fields["team"] = team
	}
	cfg := map[string]any{"jiraUrl": base, "fields": fields, "defaultMonths": 3, "historyCache": true, "cacheHours": 24}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	return "// Gegenereerd door Jiraf: Radix Scrum-configuratie (synthetische testdata).\nwindow.RADIX_CONFIG = " + string(b) + ";\n"
}

func (f *FieldCfg) firstProject() string {
	if len(f.Projects) > 0 {
		return f.Projects[0]
	}
	return ""
}
