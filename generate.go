package main

// Datagenerator: bouwt een reproduceerbare (seed) Jira-wereld met projecten, teams, PI-versies,
// sprints, Features, Epics, Stories, Bugs, Sub-tasks, links en een volledige changelog.
// Werkwijze: per issue wordt eerst een fictieve tijdlijn gepland; daarna wordt alles tot 'nu'
// afgespeeld. De eindtoestand en de changelog zijn daardoor altijd met elkaar in overeenstemming.

import (
	"fmt"
	"hash/fnv"
	"math"
	"math/rand"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Store struct {
	cfg          *Config
	now          time.Time
	loc          *time.Location
	generatedAt  time.Time
	statuses     []*Status
	statusByName map[string]*Status
	resolutions  []*Resolution
	resByName    map[string]*Resolution
	issueTypes   []*IssueType
	typeByName   map[string]*IssueType
	categories   []*Category
	projects     []*Project
	projByKey    map[string]*Project
	pis          []PI
	teams        []*Team
	sprints      []*Sprint
	sprintByID   map[int]*Sprint
	issues       []*Issue
	byKey        map[string]*Issue
	byID         map[string]*Issue
	users        []*User
	fields       []*FieldDef
	fieldByID    map[string]*FieldDef
	fieldByName  map[string]*FieldDef
}

type Status struct {
	ID, Name, Category string
}
type Resolution struct{ ID, Name string }
type IssueType struct {
	ID, Name string
	Subtask  bool
}
type Category struct {
	ID   int
	Name string
}
type User struct{ Name, Key, DisplayName, Email string }
type PI struct {
	Index, Year, Q int
	Start, End     time.Time
	Name           string
}
type Project struct {
	ID         int
	Key, Name  string
	Category   *Category
	Versions   []*Version
	Teams      []*Team
	Components []*Component
	Cfg        ProjectCfg
	Lead       *User
}
type Version struct {
	ID             int
	Name           string
	Start, Release time.Time
	NoStart        bool // versie heeft geen startdatum in Jira
	NoRelease      bool // versie heeft geen releasedatum in Jira
	Released       bool
	Project        *Project
	PI             int
}
type Component struct {
	ID   int
	Name string
}
type Team struct {
	ID        int
	Name      string
	Project   *Project
	Index     int
	BoardID   int
	Sprints   []*Sprint
	Component *Component
}
type Sprint struct {
	ID, BoardID, Seq int
	Name             string
	Start, End       time.Time
	State            string
	Goal             string
	Team             *Team
}
type Link struct {
	ID      int
	Type    string // Blocks | Relates
	Outward *Issue
	Inward  *Issue
}

type change struct {
	kind  string // status | resolution | addVersion | removeVersion | option | sprints
	field string // custom field-ID voor option/sprints
	val   any
}
type plannedEvent struct {
	t   time.Time
	chg []change
}

type Issue struct {
	ID         int
	Key        string
	Num        int
	Project    *Project
	Type       *IssueType
	Summary    string
	Created    time.Time
	Updated    time.Time
	Reporter   *User
	Assignee   *User
	Priority   string
	Team       *Team
	Epic       *Issue
	Feature    *Issue
	Parent     *Issue
	Subtasks   []*Issue
	Labels     []string
	Components []*Component
	Links      []*Link
	plan       []plannedEvent
	initVers   []*Version
	initOpts   map[string]string
	points     float64
	noDevStart bool
	// eindtoestand
	Status         *Status
	Resolution     *Resolution
	ResolutionDate *time.Time
	Versions       []*Version
	Options        map[string]string // custom field-ID → optie-ID
	Sprints        []*Sprint
	Histories      []History
	statusTimes    []statusAt
}

type statusAt struct {
	t time.Time
	s *Status
}

type History struct {
	ID      int
	Created time.Time
	Author  *User
	Items   []HistItem
}
type HistItem struct {
	Field, FieldType, FieldID string
	From, FromString          *string
	To, ToString              *string
}

type FieldDef struct {
	ID, Name   string
	Custom     bool
	SchemaType string
	Items      string
	CustomKey  string
	Cfg        *FieldCfg
}

const day = 24 * time.Hour

type gen struct {
	s      *Store
	r      *rand.Rand
	nextID int
	compID int
	linkID int
	histID int
	verID  int
}

func generate(cfg *Config) (*Store, error) {
	loc, err := time.LoadLocation(cfg.Server.TimeZone)
	if err != nil {
		return nil, fmt.Errorf("onbekende tijdzone %q", cfg.Server.TimeZone)
	}
	now := time.Now().In(loc)
	if cfg.Generator.Now != "" {
		t, err := parseUserDate(cfg.Generator.Now, loc)
		if err != nil {
			return nil, fmt.Errorf("generator.now: %v", err)
		}
		now = t
	}
	now = now.Truncate(time.Second)
	s := &Store{cfg: cfg, now: now, loc: loc, generatedAt: time.Now(), statusByName: map[string]*Status{}, resByName: map[string]*Resolution{},
		typeByName: map[string]*IssueType{}, projByKey: map[string]*Project{}, sprintByID: map[int]*Sprint{}, byKey: map[string]*Issue{}, byID: map[string]*Issue{},
		fieldByID: map[string]*FieldDef{}, fieldByName: map[string]*FieldDef{}}
	g := &gen{s: s, r: rand.New(rand.NewSource(cfg.Generator.Seed)), nextID: 10000, compID: 10000, linkID: 10000, histID: 100000, verID: 20000}
	g.base()
	g.pis()
	g.projects()
	g.work()
	g.finish()
	return s, nil
}

func (g *gen) base() {
	s := g.s
	for _, x := range s.cfg.Statuses {
		st := &Status{ID: x.ID, Name: x.Name, Category: x.Category}
		s.statuses = append(s.statuses, st)
		s.statusByName[strings.ToLower(x.Name)] = st
	}
	for _, x := range s.cfg.Resolutions {
		r := &Resolution{ID: x.ID, Name: x.Name}
		s.resolutions = append(s.resolutions, r)
		s.resByName[strings.ToLower(x.Name)] = r
	}
	for i, n := range []string{"Epic", "Story", "Bug", "Task", "Sub-task", "Feature"} {
		t := &IssueType{ID: strconv.Itoa(10000 + i), Name: n, Subtask: n == "Sub-task"}
		s.issueTypes = append(s.issueTypes, t)
		s.typeByName[strings.ToLower(n)] = t
	}
	first := []string{"Anouk", "Bram", "Daan", "Emma", "Fleur", "Ger", "Hanna", "Ivo", "Joost", "Kim", "Lotte", "Mehmet", "Noor", "Olaf", "Priya", "Ruben", "Sanne", "Tom", "Yara", "Zeynep"}
	last := []string{"de Vries", "Jansen", "Bakker", "Visser", "Smit", "Meijer", "de Boer", "Mulder", "Bos", "Vos"}
	for i := 0; i < s.cfg.Generator.Users; i++ {
		dn := first[i%len(first)] + " " + last[(i/len(first)+i)%len(last)]
		name := fmt.Sprintf("user%02d", i+1)
		s.users = append(s.users, &User{Name: name, Key: fmt.Sprintf("JIRAUSER%d", 10100+i), DisplayName: dn, Email: name + "@example.invalid"})
	}
	// Velddefinities (systeem + custom) voor /rest/api/2/field en JQL op naam.
	sys := [][3]string{{"summary", "Summary", "string"}, {"issuetype", "Issue Type", "issuetype"}, {"project", "Project", "project"}, {"status", "Status", "status"},
		{"created", "Created", "datetime"}, {"updated", "Updated", "datetime"}, {"resolutiondate", "Resolved", "datetime"}, {"resolution", "Resolution", "resolution"},
		{"fixVersions", "Fix Version/s", "array"}, {"components", "Component/s", "array"}, {"labels", "Labels", "array"}, {"issuelinks", "Linked Issues", "array"},
		{"assignee", "Assignee", "user"}, {"reporter", "Reporter", "user"}, {"priority", "Priority", "priority"}, {"parent", "Parent", "issuelink"}, {"subtasks", "Sub-Tasks", "array"}}
	for _, x := range sys {
		s.addField(&FieldDef{ID: x[0], Name: x[1], SchemaType: x[2]})
	}
	for i := range s.cfg.CustomFields {
		f := &s.cfg.CustomFields[i]
		fd := &FieldDef{ID: f.ID, Name: f.Name, Custom: true, Cfg: f}
		switch {
		case f.Role == "sprint":
			fd.SchemaType, fd.Items, fd.CustomKey = "array", "string", "com.pyxis.greenhopper.jira:gh-sprint"
		case f.Role == "epicLink":
			fd.SchemaType, fd.CustomKey = "any", "com.pyxis.greenhopper.jira:gh-epic-link"
		case f.Role == "parentLink":
			fd.SchemaType, fd.CustomKey = "any", "com.atlassian.jpo:jpo-custom-field-parent"
		case f.Type == "option" || f.Role == "commitment" || (f.Role == "team" && f.Format != "string"):
			fd.SchemaType, fd.CustomKey = "option", "com.atlassian.jira.plugin.system.customfieldtypes:select"
		case f.Type == "number" || f.Role == "storyPoints":
			fd.SchemaType, fd.CustomKey = "number", "com.atlassian.jira.plugin.system.customfieldtypes:float"
		case f.Type == "date":
			fd.SchemaType, fd.CustomKey = "date", "com.atlassian.jira.plugin.system.customfieldtypes:datepicker"
		case f.Type == "datetime" || strings.HasPrefix(f.Role, "devS") || strings.HasPrefix(f.Role, "devE"):
			fd.SchemaType, fd.CustomKey = "datetime", "com.atlassian.jira.plugin.system.customfieldtypes:datetime"
		default:
			fd.SchemaType, fd.CustomKey = "string", "com.atlassian.jira.plugin.system.customfieldtypes:textfield"
		}
		s.addField(fd)
	}
	s.addField(&FieldDef{ID: "statusCategory", Name: "Status Category", SchemaType: "statusCategory"})
}

func (s *Store) addField(f *FieldDef) {
	s.fields = append(s.fields, f)
	s.fieldByID[strings.ToLower(f.ID)] = f
	if _, dup := s.fieldByName[strings.ToLower(f.Name)]; !dup {
		s.fieldByName[strings.ToLower(f.Name)] = f
	}
}

func (g *gen) pis() {
	s, c := g.s, g.s.cfg.Generator
	y, q := s.now.Year(), (int(s.now.Month())-1)/3+1
	for i := -c.PIsBack; i <= c.PIsForward; i++ {
		qq := (q - 1) + i
		yy := y + floorDiv(qq, 4)
		qn := mod(qq, 4) + 1
		start := time.Date(yy, time.Month((qn-1)*3+1), 1, 0, 0, 0, 0, s.loc)
		end := start.AddDate(0, 3, 0).Add(-time.Second)
		name := fill(c.PINamePattern, map[string]string{"yyyy": strconv.Itoa(yy), "yy": fmt.Sprintf("%02d", yy%100), "q": strconv.Itoa(qn)})
		s.pis = append(s.pis, PI{Index: len(s.pis), Year: yy, Q: qn, Start: start, End: end, Name: name})
	}
}

func (g *gen) projects() {
	s := g.s
	cats := map[string]*Category{}
	pool := s.cfg.Generator.TeamNamePool
	teamIdx := 0
	sprintID, boardID := 1, 1
	for pi, pc := range s.cfg.Projects {
		p := &Project{ID: 10100 + pi, Key: pc.Key, Name: pc.Name, Cfg: pc, Lead: s.users[pi%len(s.users)]}
		if pc.Category != "" {
			if cats[pc.Category] == nil {
				cats[pc.Category] = &Category{ID: 10000 + len(cats), Name: pc.Category}
				s.categories = append(s.categories, cats[pc.Category])
			}
			p.Category = cats[pc.Category]
		}
		shift := s.cfg.Quality.PIDateShiftDays[pc.Key]
		for _, x := range s.pis {
			g.verID++
			v := &Version{ID: g.verID, Name: x.Name, Start: x.Start.AddDate(0, 0, shift), Release: x.End.AddDate(0, 0, shift), Project: p, PI: x.Index}
			v.Released = v.Release.Before(s.now)
			rel := x.Index - s.cfg.Generator.PIsBack
			v.NoStart, v.NoRelease = containsInt(pc.PIWithoutStart, rel), containsInt(pc.PIWithoutRelease, rel)
			p.Versions = append(p.Versions, v)
		}
		for _, n := range pc.Components {
			g.compID++
			p.Components = append(p.Components, &Component{ID: g.compID, Name: n})
		}
		for i := 0; i < pc.Teams; i++ {
			name := ""
			switch {
			case i < len(pc.TeamNames):
				name = pc.TeamNames[i]
			case teamIdx < len(pool):
				name = pool[teamIdx]
			default:
				name = fmt.Sprintf("Team %d", teamIdx+1)
			}
			t := &Team{ID: 30000 + teamIdx, Name: name, Project: p, Index: teamIdx, BoardID: boardID}
			boardID++
			teamIdx++
			if pc.TeamComponentPrefix != "" {
				g.compID++
				t.Component = &Component{ID: g.compID, Name: pc.TeamComponentPrefix + name}
				p.Components = append(p.Components, t.Component)
			}
			pats := s.cfg.Generator.SprintNamePatterns
			pat := pats[t.Index%len(pats)]
			seq := 1
			for _, x := range s.pis {
				n := s.cfg.Generator.SprintsPerPI
				length := x.End.Sub(x.Start) / time.Duration(n)
				for k := 0; k < n; k++ {
					st := x.Start.Add(time.Duration(k) * length).Add(9 * time.Hour)
					en := x.Start.Add(time.Duration(k+1) * length).Add(-7 * time.Hour)
					sp := &Sprint{ID: sprintID, BoardID: t.BoardID, Seq: seq, Start: st, End: en, Team: t,
						Name: fill(pat, map[string]string{"yyyy": strconv.Itoa(x.Year), "yy": fmt.Sprintf("%02d", x.Year%100), "q": strconv.Itoa(x.Q), "s": strconv.Itoa(k + 1), "seq": strconv.Itoa(seq), "team": name})}
					switch {
					case en.Before(s.now):
						sp.State = "closed"
					case !st.After(s.now):
						sp.State = "active"
					default:
						sp.State = "future"
					}
					sprintID++
					seq++
					t.Sprints = append(t.Sprints, sp)
					s.sprints = append(s.sprints, sp)
					s.sprintByID[sp.ID] = sp
				}
			}
			p.Teams = append(p.Teams, t)
			s.teams = append(s.teams, t)
		}
		s.projects = append(s.projects, p)
		s.projByKey[p.Key] = p
	}
}

// ---------- hulpfuncties voor kansen en tijd ----------

func (g *gen) chance(p float64) bool { return g.r.Float64() < p }
func (g *gen) days(a, b float64) time.Duration {
	if b < a {
		a, b = b, a
	}
	return time.Duration((a + g.r.Float64()*(b-a)) * float64(day))
}
func (g *gen) user() *User { return g.s.users[g.r.Intn(len(g.s.users))] }
func (g *gen) workHours(t time.Time) time.Time {
	t = t.In(g.s.loc)
	base := time.Date(t.Year(), t.Month(), t.Day(), 8, 0, 0, 0, g.s.loc)
	if wd := base.Weekday(); wd == time.Saturday {
		base = base.AddDate(0, 0, 2)
	} else if wd == time.Sunday {
		base = base.AddDate(0, 0, 1)
	}
	return base.Add(time.Duration(g.r.Intn(9*3600)) * time.Second)
}

func (g *gen) newIssue(p *Project, typ string, created time.Time, summary string) *Issue {
	is := &Issue{Project: p, Type: g.s.typeByName[strings.ToLower(typ)], Created: g.workHours(created), Summary: summary,
		Reporter: g.user(), Priority: []string{"Medium", "Medium", "High", "Low"}[g.r.Intn(4)], initOpts: map[string]string{}}
	if g.chance(0.8) {
		is.Assignee = g.user()
	}
	g.s.issues = append(g.s.issues, is)
	return is
}

func (is *Issue) at(t time.Time, ch ...change) {
	is.plan = append(is.plan, plannedEvent{t: t, chg: ch})
}

// lifecycle plant de statusovergangen van een workflow tussen start en finish.
type outcome struct {
	stuckBeforeDone bool
	noResolution    bool
	reopenAt        time.Time
	refinish        time.Time
}

func (g *gen) lifecycle(is *Issue, wf []string, start, finish time.Time, o outcome) {
	st := func(n string) *Status { return g.s.statusByName[strings.ToLower(n)] }
	if len(wf) < 2 {
		return
	}
	if start.Before(is.Created.Add(time.Hour)) {
		start = is.Created.Add(time.Hour + time.Duration(g.r.Intn(7200))*time.Second)
	}
	if !finish.After(start) {
		finish = start.Add(g.days(1, 4))
	}
	mid := wf[1 : len(wf)-1]
	if len(mid) == 0 {
		mid = nil
	}
	steps := len(mid)
	for i, n := range mid {
		t := start
		if i > 0 {
			frac := float64(i) / float64(steps)
			t = start.Add(time.Duration(frac * frac * float64(finish.Sub(start))))
		}
		is.at(g.workHours(t), change{"status", "", st(n)})
	}
	if o.stuckBeforeDone {
		return
	}
	done := []change{{"status", "", st(wf[len(wf)-1])}}
	if !o.noResolution {
		done = append(done, change{"resolution", "", g.s.resByName[strings.ToLower(g.s.cfg.Workflows.DoneResolution)]})
	}
	is.at(g.workHours(finish), done...)
	if !o.reopenAt.IsZero() && len(mid) > 0 {
		back := mid[len(mid)-1]
		if len(mid) > 1 {
			back = mid[len(mid)/2]
		}
		is.at(g.workHours(o.reopenAt), change{"status", "", st(back)}, change{"resolution", "", (*Resolution)(nil)})
		is.at(g.workHours(o.refinish), done...)
	}
}

func (g *gen) reject(is *Issue, t time.Time) {
	w := g.s.cfg.Workflows
	if w.RejectStatus == "" {
		return
	}
	ch := []change{{"status", "", g.s.statusByName[strings.ToLower(w.RejectStatus)]}}
	if r := g.s.resByName[strings.ToLower(w.RejectResolution)]; r != nil {
		ch = append(ch, change{"resolution", "", r})
	}
	is.at(g.workHours(t), ch...)
}

func (g *gen) fieldsWithRole(role string, p *Project, typ string) []*FieldCfg {
	var out []*FieldCfg
	for i := range g.s.cfg.CustomFields {
		f := &g.s.cfg.CustomFields[i]
		if f.Role == role && applies(f, p.Key, typ) {
			out = append(out, f)
		}
	}
	return out
}

func applies(f *FieldCfg, project, typ string) bool {
	ok := len(f.Projects) == 0
	for _, x := range f.Projects {
		if strings.EqualFold(x, project) {
			ok = true
		}
	}
	if !ok {
		return false
	}
	if len(f.IssueTypes) == 0 {
		return true
	}
	for _, x := range f.IssueTypes {
		if strings.EqualFold(x, typ) {
			return true
		}
	}
	return false
}

func (g *gen) pickOption(f *FieldCfg, classes ...string) *Option {
	var cand []*Option
	total := 0.0
	for i := range f.Options {
		o := &f.Options[i]
		ok := len(classes) == 0
		for _, c := range classes {
			if o.Class == c {
				ok = true
			}
		}
		if ok && o.Weight > 0 {
			cand = append(cand, o)
			total += o.Weight
		}
	}
	if len(cand) == 0 {
		return nil
	}
	x := g.r.Float64() * total
	for _, o := range cand {
		if x -= o.Weight; x <= 0 {
			return o
		}
	}
	return cand[len(cand)-1]
}

func firstOption(f *FieldCfg, class string) *Option {
	for i := range f.Options {
		if f.Options[i].Class == class {
			return &f.Options[i]
		}
	}
	return nil
}

// ---------- werkitems ----------

func (g *gen) work() {
	s, q := g.s, g.s.cfg.Quality
	w := s.cfg.Workflows
	for _, p := range s.projects {
		// Features (bovenliggend aan Epics via parentLink)
		var features []*Issue
		for i := 0; i < s.cfg.Generator.FeaturesPerProject; i++ {
			created := s.pis[0].Start.Add(-g.days(10, 60)).Add(g.days(0, float64(len(s.pis))*45))
			if created.After(s.now) {
				created = s.now.Add(-g.days(1, 20))
			}
			f := g.newIssue(p, "Feature", created, fmt.Sprintf("Feature %d van %s", i+1, p.Name))
			g.lifecycle(f, w.Feature, created.Add(g.days(5, 30)), created.Add(g.days(60, 300)), outcome{})
			features = append(features, f)
		}
		var epics []*Issue
		for _, pi := range s.pis {
			n := p.Cfg.EpicsPerPI
			if n > 2 {
				n += g.r.Intn(n/3+1) - n/6
			}
			for e := 0; e < n; e++ {
				if ep := g.epic(p, pi, features); ep != nil {
					epics = append(epics, ep)
				}
			}
		}
		for _, ep := range epics {
			g.stories(p, ep)
		}
		// Losse stories zonder Epic
		for _, t := range p.Teams {
			for _, sp := range t.Sprints {
				if sp.Start.After(s.now) {
					continue
				}
				nb := s.cfg.Generator.BugsPerTeamPerSprint
				cnt := int(nb)
				if g.chance(nb - math.Floor(nb)) {
					cnt++
				}
				for b := 0; b < cnt; b++ {
					g.item(p, t, nil, "Bug", sp.Start.Add(g.days(-5, 8)), fmt.Sprintf("Bevinding in %s", sp.Name))
				}
				if g.chance(q.OrphanStoryRate * 3) {
					g.item(p, t, nil, "Story", sp.Start.Add(g.days(-10, 5)), "Losse story zonder Epic")
				}
			}
		}
		// Links tussen Epics
		for _, ep := range epics {
			if !g.chance(q.LinkRate) {
				continue
			}
			target := epics[g.r.Intn(len(epics))]
			if g.chance(q.CrossProjectLinkRate) && len(s.projects) > 1 {
				op := s.projects[g.r.Intn(len(s.projects))]
				var cand []*Issue
				for _, x := range s.issues {
					if x.Project == op && x.Type.Name == "Epic" {
						cand = append(cand, x)
					}
				}
				if len(cand) > 0 {
					target = cand[g.r.Intn(len(cand))]
				}
			}
			if target == ep {
				continue
			}
			g.linkID++
			typ := "Blocks"
			if g.chance(0.4) {
				typ = "Relates"
			}
			l := &Link{ID: g.linkID, Type: typ, Outward: ep, Inward: target}
			ep.Links = append(ep.Links, l)
			target.Links = append(target.Links, l)
		}
	}
}

func (g *gen) epic(p *Project, pi PI, features []*Issue) *Issue {
	s, q, w := g.s, g.s.cfg.Quality, g.s.cfg.Workflows
	late := g.chance(q.LateAddRate)
	var created time.Time
	if late {
		created = pi.Start.Add(g.days(8, 40))
	} else {
		created = pi.Start.Add(-g.days(5, 60))
	}
	if created.After(s.now) {
		if pi.Start.After(s.now) {
			created = s.now.Add(-g.days(1, 20))
		} else {
			return nil // late toevoeging die nog niet bestaat
		}
	}
	team := p.Teams[g.r.Intn(len(p.Teams))]
	ep := g.newIssue(p, "Epic", created, fmt.Sprintf("%s: %s", team.Name, epicTitle(g.r)))
	ep.Team = team
	g.decorate(ep, p, team)
	if len(features) > 0 && g.chance(0.85) {
		ep.Feature = features[g.r.Intn(len(features))]
	}
	v := p.Versions[pi.Index]
	ep.initVers = []*Version{v}
	// Commitment (PI objective status)
	piLen := pi.End.Sub(pi.Start).Hours() / 24
	for _, f := range g.fieldsWithRole("commitment", p, "Epic") {
		if g.chance(q.CommitmentEmptyRate) {
			continue
		}
		var o *Option
		var t time.Time
		if late {
			o = g.pickOption(f, "uncommitted", "committed", "other")
			t = created.Add(g.days(0, 3))
		} else {
			o = g.pickOption(f, "committed", "uncommitted", "other")
			t = pi.Start.Add(-g.days(1, 5))
		}
		if o == nil {
			continue
		}
		if !t.After(ep.Created) {
			ep.initOpts[f.ID] = o.ID
		} else {
			ep.at(g.workHours(t), change{"option", f.ID, o.ID})
		}
		if g.chance(q.CommitmentChangeRate) {
			other := firstOption(f, "uncommitted")
			if o.Class == "uncommitted" {
				other = firstOption(f, "committed")
			}
			if other != nil {
				ep.at(g.workHours(pi.Start.Add(g.days(14, 60))), change{"option", f.ID, other.ID})
			}
		}
	}
	// Uitkomst
	if g.chance(q.OutOfScopeRate) {
		t := g.workHours(pi.Start.Add(g.days(10, 50)))
		ch := []change{{"removeVersion", "", v}}
		for _, f := range g.fieldsWithRole("commitment", p, "Epic") {
			if o := firstOption(f, "outOfScope"); o != nil {
				ch = append(ch, change{"option", f.ID, o.ID})
			}
		}
		ep.at(t, ch...)
		g.lifecycle(ep, w.Epic[:2], created.Add(g.days(1, 10)), created.Add(g.days(30, 60)), outcome{stuckBeforeDone: true})
		return ep
	}
	start := pi.Start.Add(g.days(-10, 20))
	if g.chance(q.RejectRate) {
		g.lifecycle(ep, w.Epic, start, start.Add(day*400), outcome{stuckBeforeDone: true})
		ep.plan = ep.plan[:min(len(ep.plan), 1)]
		g.reject(ep, pi.Start.Add(g.days(5, 60)))
		return ep
	}
	var finish time.Time
	switch {
	case g.chance(q.DeliverInPIRate):
		finish = pi.Start.Add(g.days(25, piLen-2))
	case g.chance(q.CarryOverRate) && pi.Index+1 < len(p.Versions):
		next := p.Versions[pi.Index+1]
		t := g.workHours(pi.End.Add(g.days(0, 6)))
		if g.chance(0.3) {
			ep.at(t, change{"addVersion", "", next})
		} else {
			ep.at(t, change{"removeVersion", "", v}, change{"addVersion", "", next})
		}
		finish = pi.End.Add(g.days(15, 80))
	default:
		finish = pi.End.Add(g.days(90, 200))
	}
	o := outcome{stuckBeforeDone: g.chance(q.ImplementationStuckRate), noResolution: g.chance(q.ResolutionlessDoneRate)}
	if g.chance(q.ReopenRate) {
		o.reopenAt = finish.Add(g.days(2, 20))
		o.refinish = o.reopenAt.Add(g.days(5, 30))
	}
	g.lifecycle(ep, w.Epic, start, finish, o)
	return ep
}

func (g *gen) decorate(is *Issue, p *Project, team *Team) {
	if team != nil && team.Component != nil {
		is.Components = append(is.Components, team.Component)
	}
	var shared []*Component
	for _, c := range p.Components {
		if team == nil || c != team.Component {
			isTeam := false
			for _, t := range p.Teams {
				if t.Component == c {
					isTeam = true
				}
			}
			if !isTeam {
				shared = append(shared, c)
			}
		}
	}
	if len(shared) > 0 && g.chance(0.6) {
		is.Components = append(is.Components, shared[g.r.Intn(len(shared))])
	}
	if len(p.Cfg.Labels) > 0 && g.chance(0.4) {
		is.Labels = append(is.Labels, p.Cfg.Labels[g.r.Intn(len(p.Cfg.Labels))])
	}
}

func (g *gen) stories(p *Project, ep *Issue) {
	rng := p.Cfg.StoriesPerEpic
	n := rng[0]
	if rng[1] > rng[0] {
		n += g.r.Intn(rng[1] - rng[0] + 1)
	}
	start := ep.Created
	end := ep.Created.Add(120 * day)
	for _, e := range ep.plan {
		if e.t.After(start) {
			end = e.t
		}
	}
	span := end.Sub(start).Hours() / 24
	for i := 0; i < n; i++ {
		team := ep.Team
		if g.chance(0.2) {
			team = p.Teams[g.r.Intn(len(p.Teams))]
		}
		typ := "Story"
		if g.chance(0.12) {
			typ = "Task"
		}
		created := start.Add(g.days(0, math.Max(1, span*0.7)))
		g.item(p, team, ep, typ, created, fmt.Sprintf("%s %d voor %s", typ, i+1, shortTitle(ep.Summary)))
	}
}

// item maakt een Story/Bug/Task met sprints, statusverloop en eventueel sub-tasks.
func (g *gen) item(p *Project, team *Team, ep *Issue, typ string, created time.Time, title string) {
	s, w := g.s, g.s.cfg.Workflows
	if created.After(s.now) {
		return
	}
	if ep != nil && created.Before(ep.Created) {
		created = ep.Created.Add(time.Hour)
	}
	is := g.newIssue(p, typ, created, title)
	is.Team, is.Epic = team, ep
	g.decorate(is, p, team)
	if typ != "Bug" {
		pts := s.cfg.Generator.StoryPoints
		is.points = pts[g.r.Intn(len(pts))]
	} else if g.chance(0.3) {
		is.points = 1
	}
	is.noDevStart = g.chance(s.cfg.Quality.MissingDevStartRate)
	start := is.Created.Add(g.days(0.2, 10))
	finish := start.Add(g.days(1, 6) + time.Duration(is.points*float64(day)*0.9))
	if g.chance(0.05) {
		finish = start.Add(400 * day)
	}
	var o outcome
	if g.chance(s.cfg.Quality.ReopenRate) {
		o.reopenAt = finish.Add(g.days(1, 10))
		o.refinish = o.reopenAt.Add(g.days(1, 5))
	}
	g.lifecycle(is, w.Story, start, finish, o)
	// Sprints: eerste sprint waarin het werk start, daarna doorschuiven tot afronding.
	var sprintFields []*FieldCfg
	for _, f := range g.fieldsWithRole("sprint", p, typ) {
		sprintFields = append(sprintFields, f)
	}
	if len(sprintFields) > 0 && team != nil {
		done := finish
		if !o.refinish.IsZero() {
			done = o.refinish
		}
		var ids []int
		for _, sp := range team.Sprints {
			if sp.End.Before(start) || sp.Start.After(done) || sp.Start.After(s.now) && len(ids) > 0 {
				continue
			}
			ids = append(ids, sp.ID)
			t := sp.Start.Add(-g.days(0, 2))
			if t.Before(is.Created) {
				t = is.Created.Add(time.Minute * time.Duration(5+g.r.Intn(60)))
			}
			for _, f := range sprintFields {
				is.at(t, change{"sprints", f.ID, append([]int(nil), ids...)})
			}
		}
	}
	// Sub-tasks
	nb := s.cfg.Generator.SubtasksPerStory
	cnt := int(nb)
	if g.chance(nb - math.Floor(nb)) {
		cnt++
	}
	if typ == "Bug" {
		cnt = 0
	}
	for k := 0; k < cnt; k++ {
		st := g.newIssue(p, "Sub-task", is.Created.Add(g.days(0, 2)), fmt.Sprintf("Subtaak %d", k+1))
		if st.Created.After(s.now) {
			st.Created = is.Created.Add(time.Minute)
		}
		st.Parent, st.Team = is, team
		is.Subtasks = append(is.Subtasks, st)
		g.lifecycle(st, w.Story, start.Add(g.days(0, 2)), finish.Add(-g.days(0, 1)), outcome{})
	}
}

// ---------- afronden: sleutels, afspelen tot nu, changelog ----------

func (g *gen) finish() {
	s := g.s
	sort.SliceStable(s.issues, func(i, j int) bool { return s.issues[i].Created.Before(s.issues[j].Created) })
	seq := map[*Project]int{}
	for _, is := range s.issues {
		g.nextID++
		is.ID = g.nextID
		seq[is.Project]++
		is.Num = seq[is.Project]
		is.Key = fmt.Sprintf("%s-%d", is.Project.Key, is.Num)
		s.byKey[is.Key] = is
		s.byID[strconv.Itoa(is.ID)] = is
	}
	for _, is := range s.issues {
		g.play(is)
	}
}

func (g *gen) stamp(t time.Time) time.Time {
	t = t.Truncate(time.Second)
	if g.s.cfg.Quality.SubSecondTimestamps {
		t = t.Add(time.Duration(g.r.Intn(1000)) * time.Millisecond)
	}
	return t
}

func (g *gen) play(is *Issue) {
	s, wf := g.s, g.s.cfg.Workflows
	is.Created = g.stamp(is.Created)
	wfl := wf.Story
	switch is.Type.Name {
	case "Epic":
		wfl = wf.Epic
	case "Feature":
		wfl = wf.Feature
	}
	is.Status = s.statusByName[strings.ToLower(wfl[0])]
	is.Versions = append([]*Version(nil), is.initVers...)
	is.Options = map[string]string{}
	for k, v := range is.initOpts {
		is.Options[k] = v
	}
	is.statusTimes = []statusAt{{is.Created, is.Status}}
	sort.SliceStable(is.plan, func(i, j int) bool { return is.plan[i].t.Before(is.plan[j].t) })
	last := is.Created
	for _, ev := range is.plan {
		t := ev.t
		if !t.After(last) {
			t = last.Add(time.Duration(60+g.r.Intn(3600)) * time.Second)
		}
		if t.After(s.now) {
			break
		}
		t = g.stamp(t)
		var items []HistItem
		for _, c := range ev.chg {
			items = append(items, g.apply(is, c, t)...)
		}
		if len(items) == 0 {
			continue
		}
		g.histID++
		is.Histories = append(is.Histories, History{ID: g.histID, Created: t, Author: g.user(), Items: items})
		last = t
	}
	is.Updated = last
	is.plan = nil
}

func sp(x string) *string { return &x }

func (g *gen) apply(is *Issue, c change, t time.Time) []HistItem {
	s := g.s
	switch c.kind {
	case "status":
		to := c.val.(*Status)
		if to == nil || to == is.Status {
			return nil
		}
		from := is.Status
		is.Status = to
		is.statusTimes = append(is.statusTimes, statusAt{t, to})
		return []HistItem{{Field: "status", FieldType: "jira", FieldID: "status", From: sp(from.ID), FromString: sp(from.Name), To: sp(to.ID), ToString: sp(to.Name)}}
	case "resolution":
		to, _ := c.val.(*Resolution)
		if to == is.Resolution {
			return nil
		}
		h := HistItem{Field: "resolution", FieldType: "jira", FieldID: "resolution"}
		if is.Resolution != nil {
			h.From, h.FromString = sp(is.Resolution.ID), sp(is.Resolution.Name)
		}
		if to != nil {
			h.To, h.ToString = sp(to.ID), sp(to.Name)
			tt := t
			is.ResolutionDate = &tt
		} else {
			is.ResolutionDate = nil
		}
		is.Resolution = to
		return []HistItem{h}
	case "addVersion", "removeVersion":
		v := c.val.(*Version)
		idx := -1
		for i, x := range is.Versions {
			if x == v {
				idx = i
			}
		}
		h := HistItem{Field: "Fix Version", FieldType: "jira", FieldID: "fixVersions"}
		if c.kind == "addVersion" {
			if idx >= 0 {
				return nil
			}
			is.Versions = append(is.Versions, v)
			h.To, h.ToString = sp(strconv.Itoa(v.ID)), sp(v.Name)
		} else {
			if idx < 0 {
				return nil
			}
			is.Versions = append(is.Versions[:idx], is.Versions[idx+1:]...)
			h.From, h.FromString = sp(strconv.Itoa(v.ID)), sp(v.Name)
		}
		return []HistItem{h}
	case "option":
		f := s.fieldByID[strings.ToLower(c.field)]
		to := c.val.(string)
		from := is.Options[c.field]
		if from == to {
			return nil
		}
		h := HistItem{Field: f.Name, FieldType: "custom", FieldID: f.ID}
		if from != "" {
			h.From, h.FromString = sp(from), sp(optionValue(f.Cfg, from))
		}
		if to != "" {
			h.To, h.ToString = sp(to), sp(optionValue(f.Cfg, to))
			is.Options[c.field] = to
		} else {
			delete(is.Options, c.field)
		}
		return []HistItem{h}
	case "sprints":
		ids := c.val.([]int)
		old := is.Sprints
		if len(ids) == len(old) {
			return nil
		}
		var nw []*Sprint
		for _, id := range ids {
			nw = append(nw, s.sprintByID[id])
		}
		is.Sprints = nw
		f := s.fieldByID[strings.ToLower(c.field)]
		h := HistItem{Field: f.Name, FieldType: "custom", FieldID: f.ID}
		if len(old) > 0 {
			h.From, h.FromString = sp(sprintIDs(old)), sp(sprintNames(old))
		}
		h.To, h.ToString = sp(sprintIDs(nw)), sp(sprintNames(nw))
		return []HistItem{h}
	}
	return nil
}

func sprintIDs(l []*Sprint) string {
	var a []string
	for _, x := range l {
		a = append(a, strconv.Itoa(x.ID))
	}
	return strings.Join(a, ", ")
}
func sprintNames(l []*Sprint) string {
	var a []string
	for _, x := range l {
		a = append(a, x.Name)
	}
	return strings.Join(a, ", ")
}

func optionValue(f *FieldCfg, id string) string {
	if f == nil {
		return id
	}
	for _, o := range f.Options {
		if o.ID == id {
			return o.Value
		}
	}
	return id
}

// statusMoments geeft eerste actieve, eerste en laatste afgeronde moment (voor dev-velden).
func (s *Store) statusMoments(is *Issue) (devStart, firstDone, lastDone *time.Time) {
	active := map[string]bool{}
	for _, a := range s.cfg.Workflows.ActiveStatuses {
		active[strings.ToLower(a)] = true
	}
	for i, x := range is.statusTimes {
		t := x.t
		if devStart == nil && active[strings.ToLower(x.s.Name)] {
			devStart = &t
		}
		if x.s.Category == "done" && (i == 0 || is.statusTimes[i-1].s.Category != "done") {
			if firstDone == nil {
				firstDone = &t
			}
			lastDone = &t
		}
	}
	if is.noDevStart {
		devStart = nil
	}
	return
}

// hash01 geeft een stabiele pseudo-willekeurige waarde 0..1 per (seed, issue, veld).
func (s *Store) hash01(parts ...string) float64 {
	h := fnv.New64a()
	fmt.Fprint(h, s.cfg.Generator.Seed)
	for _, p := range parts {
		h.Write([]byte{0})
		h.Write([]byte(p))
	}
	return float64(h.Sum64()%1000000) / 1000000
}

// ---------- tekst en kleine hulpjes ----------

var epicWords1 = []string{"Digitaal", "Vernieuwd", "Centraal", "Automatisch", "Veilig", "Snel", "Integraal", "Klantgericht", "Slim", "Robuust"}
var epicWords2 = []string{"aanvraagproces", "dossierbeheer", "betaalmodule", "rapportage", "zaakregistratie", "notificaties", "autorisatie", "archivering", "berichtenbox", "planningsmodule", "koppelvlak", "zoekfunctie"}

func epicTitle(r *rand.Rand) string {
	return epicWords1[r.Intn(len(epicWords1))] + " " + epicWords2[r.Intn(len(epicWords2))]
}
func shortTitle(s string) string {
	if i := strings.Index(s, ": "); i >= 0 {
		s = s[i+2:]
	}
	return s
}

func fill(p string, m map[string]string) string {
	for k, v := range m {
		p = strings.ReplaceAll(p, "{"+k+"}", v)
	}
	return p
}
func floorDiv(a, b int) int {
	q := a / b
	if (a%b != 0) && ((a < 0) != (b < 0)) {
		q--
	}
	return q
}
func containsInt(l []int, x int) bool {
	for _, v := range l {
		if v == x {
			return true
		}
	}
	return false
}

func mod(a, b int) int { return ((a % b) + b) % b }

func parseUserDate(v string, loc *time.Location) (time.Time, error) {
	v = strings.TrimSpace(strings.ReplaceAll(v, "/", "-"))
	for _, f := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(f, v, loc); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("onbekend datumformaat %q", v)
}
