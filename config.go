package main

// Configuratie van Jiraf. Alles wat via de GUI instelbaar is, staat hier en in jiraf.json.

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
)

type Config struct {
	Server       ServerCfg    `json:"server"`
	Faults       Faults       `json:"faults"`
	Generator    GenCfg       `json:"generator"`
	Quality      Quality      `json:"quality"`
	Statuses     []StatusCfg  `json:"statuses"`
	Resolutions  []NamedID    `json:"resolutions"`
	Workflows    Workflows    `json:"workflows"`
	Projects     []ProjectCfg `json:"projects"`
	CustomFields []FieldCfg   `json:"customFields"`
}

type ServerCfg struct {
	Host               string   `json:"host"` // "127.0.0.1" = alleen deze laptop; "0.0.0.0" = ook vanaf het netwerk
	Port               int      `json:"port"`
	ContextPath        string   `json:"contextPath"`        // bv. "/jira" om een Jira onder een contextpad te simuleren
	Auth               string   `json:"auth"`               // "open" | "cookie" | "basic"
	Password           string   `json:"password"`           // voor auth=basic
	CORSOrigins        []string `json:"corsOrigins"`        // "*" = elke origin terugspiegelen (met credentials)
	StaticDir          string   `json:"staticDir"`          // map die op /www/ wordt geserveerd
	StaticPort         int      `json:"staticPort"`         // >0: dezelfde map ook op een tweede poort (ander origin, CORS-test)
	SearchMaxResults   int      `json:"searchMaxResults"`   // Jira DC standaard 1000
	ChangelogEmbedMax  int      `json:"changelogEmbedMax"`  // 0 = volledige changelog bij expand=changelog (DC), 100 = Cloud-gedrag
	SprintFormat       string   `json:"sprintFormat"`       // "greenhopper" (DC-string) | "object" (Cloud)
	ParentIncludesEpic bool     `json:"parentIncludesEpic"` // JQL parent = EPIC-1 vindt ook stories van die Epic (Cloud-gedrag)
	TimeZone           string   `json:"timeZone"`
	User               UserCfg  `json:"user"`
}

type UserCfg struct {
	Name        string `json:"name"`
	Key         string `json:"key"`
	DisplayName string `json:"displayName"`
	Email       string `json:"email"`
}

// Faults zijn live aan te passen zonder dat de data opnieuw wordt gegenereerd.
type Faults struct {
	LatencyMs     int     `json:"latencyMs"`
	JitterMs      int     `json:"jitterMs"`
	Rate429Every  int     `json:"rate429Every"` // elke N-de API-call een 429 (0 = uit)
	RetryAfterSec int     `json:"retryAfterSec"`
	Force401      bool    `json:"force401"`
	HTMLLogin     bool    `json:"htmlLogin"`    // API geeft 200 met HTML-loginpagina (SSO-sessie verlopen)
	SSORedirect   bool    `json:"ssoRedirect"`  // API geeft 302 naar /login.jsp
	Error500Rate  float64 `json:"error500Rate"` // kans 0..1 op HTTP 500
	HangPaths     string  `json:"hangPaths"`    // regex: deze paden blijven 90 s hangen (timeout-test)
}

type GenCfg struct {
	Seed                 int64     `json:"seed"`
	Now                  string    `json:"now"` // leeg = echte tijd; anders vaste datum voor reproduceerbare data
	PIsBack              int       `json:"pisBack"`
	PIsForward           int       `json:"pisForward"`
	PINamePattern        string    `json:"piNamePattern"` // {yyyy} {yy} {q}
	SprintsPerPI         int       `json:"sprintsPerPI"`
	SprintNamePatterns   []string  `json:"sprintNamePatterns"` // per team roulerend: {yyyy} {yy} {q} {s} {seq} {team}
	TeamNamePool         []string  `json:"teamNamePool"`
	StoryPoints          []float64 `json:"storyPoints"`
	BugsPerTeamPerSprint float64   `json:"bugsPerTeamPerSprint"`
	SubtasksPerStory     float64   `json:"subtasksPerStory"`
	FeaturesPerProject   int       `json:"featuresPerProject"`
	Users                int       `json:"users"`
}

// Quality bepaalt ruis en randgevallen in de data. Alle rates zijn kansen 0..1.
type Quality struct {
	DeliverInPIRate         float64        `json:"deliverInPIRate"`
	CarryOverRate           float64        `json:"carryOverRate"`
	RejectRate              float64        `json:"rejectRate"`
	ReopenRate              float64        `json:"reopenRate"`
	LateAddRate             float64        `json:"lateAddRate"`
	CommitmentEmptyRate     float64        `json:"commitmentEmptyRate"`
	CommitmentChangeRate    float64        `json:"commitmentChangeRate"`
	OutOfScopeRate          float64        `json:"outOfScopeRate"`
	ImplementationStuckRate float64        `json:"implementationStuckRate"`
	ResolutionlessDoneRate  float64        `json:"resolutionlessDoneRate"`
	OrphanStoryRate         float64        `json:"orphanStoryRate"`
	LinkRate                float64        `json:"linkRate"`
	CrossProjectLinkRate    float64        `json:"crossProjectLinkRate"`
	MissingDevStartRate     float64        `json:"missingDevStartRate"`
	SubSecondTimestamps     bool           `json:"subSecondTimestamps"`
	PIDateShiftDays         map[string]int `json:"piDateShiftDays"` // project → verschuiving van PI-versiedatums (conflicttest)
}

type StatusCfg struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Category string `json:"category"` // new | indeterminate | done
}

type NamedID struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Workflows struct {
	Epic             []string `json:"epic"` // volgorde; laatste = afgerond
	Story            []string `json:"story"`
	Feature          []string `json:"feature"`
	ActiveStatuses   []string `json:"activeStatuses"` // voor dev-start velden
	RejectStatus     string   `json:"rejectStatus"`
	RejectResolution string   `json:"rejectResolution"`
	DoneResolution   string   `json:"doneResolution"`
}

type ProjectCfg struct {
	Key                 string   `json:"key"`
	Name                string   `json:"name"`
	Category            string   `json:"category"`
	Teams               int      `json:"teams"`
	TeamNames           []string `json:"teamNames,omitempty"`
	EpicsPerPI          int      `json:"epicsPerPI"`
	StoriesPerEpic      [2]int   `json:"storiesPerEpic"`
	Components          []string `json:"components,omitempty"` // extra (gedeelde) componenten, willekeurig toegekend
	Labels              []string `json:"labels,omitempty"`
	TeamComponentPrefix string   `json:"teamComponentPrefix"` // bv. "T " → component "T Alpha"
	// PI-versies zonder datums, als relatieve PI's: 0 = lopende PI, -1 = vorige, 1 = volgende.
	PIWithoutStart   []int `json:"piWithoutStart,omitempty"`
	PIWithoutRelease []int `json:"piWithoutRelease,omitempty"`
}

type FieldCfg struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Type       string   `json:"type"`             // option | string | number | date | datetime | sprint | issuekey | labels
	Role       string   `json:"role"`             // commitment | team | sprint | sprintLegacy | storyPoints | epicLink | parentLink | devStart | devEndFirst | devEndLast | random
	Format     string   `json:"format,omitempty"` // team: option|string|array ; parentLink: string|object|advancedRoadmaps
	IssueTypes []string `json:"issueTypes,omitempty"`
	Projects   []string `json:"projects,omitempty"` // leeg = alle projecten
	FillRate   *float64 `json:"fillRate,omitempty"` // 0..1; leeg = altijd gevuld
	Options    []Option `json:"options,omitempty"`
	Min        float64  `json:"min,omitempty"`
	Max        float64  `json:"max,omitempty"`
}

func (f *FieldCfg) fill() float64 {
	if f.FillRate == nil {
		return 1
	}
	return *f.FillRate
}

type Option struct {
	ID     string  `json:"id"`
	Value  string  `json:"value"`
	Weight float64 `json:"weight"`
	Class  string  `json:"class,omitempty"` // commitment: committed | uncommitted | outOfScope | other
}

func loadConfig(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseConfig(b)
}

func parseConfig(b []byte) (*Config, error) {
	c := &Config{}
	if err := json.Unmarshal(b, c); err != nil {
		return nil, fmt.Errorf("ongeldige JSON: %w", err)
	}
	c.applyDefaults()
	return c, c.validate()
}

func (c *Config) save(path string) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

func (c *Config) applyDefaults() {
	s := &c.Server
	if s.Port == 0 {
		s.Port = 8080
	}
	if s.Host == "" {
		s.Host = "127.0.0.1"
	}
	if s.Auth == "" {
		s.Auth = "open"
	}
	if s.SearchMaxResults <= 0 {
		s.SearchMaxResults = 1000
	}
	if s.SprintFormat == "" {
		s.SprintFormat = "greenhopper"
	}
	if s.TimeZone == "" {
		s.TimeZone = "Europe/Amsterdam"
	}
	if s.StaticDir == "" {
		s.StaticDir = "www"
	}
	if s.User.Name == "" {
		s.User = UserCfg{Name: "jiraf", Key: "JIRAUSER10000", DisplayName: "Jiraf Testgebruiker", Email: "jiraf@example.invalid"}
	}
	s.ContextPath = strings.TrimRight(s.ContextPath, "/")
	if s.ContextPath != "" && !strings.HasPrefix(s.ContextPath, "/") {
		s.ContextPath = "/" + s.ContextPath
	}
	g := &c.Generator
	if g.PINamePattern == "" {
		g.PINamePattern = "PI {yyyy} Q{q}"
	}
	if g.SprintsPerPI <= 0 {
		g.SprintsPerPI = 6
	}
	if len(g.SprintNamePatterns) == 0 {
		g.SprintNamePatterns = []string{"{yyyy} Q{q} - Sprint {s}"}
	}
	if len(g.StoryPoints) == 0 {
		g.StoryPoints = []float64{1, 2, 3, 5, 8, 13}
	}
	if g.Users <= 0 {
		g.Users = 20
	}
	if c.Faults.RetryAfterSec <= 0 {
		c.Faults.RetryAfterSec = 2
	}
	if c.Quality.PIDateShiftDays == nil {
		c.Quality.PIDateShiftDays = map[string]int{}
	}
	for i := range c.Projects {
		p := &c.Projects[i]
		p.Key = strings.ToUpper(strings.TrimSpace(p.Key))
		if p.Name == "" {
			p.Name = p.Key
		}
		if p.StoriesPerEpic[1] < p.StoriesPerEpic[0] {
			p.StoriesPerEpic[1] = p.StoriesPerEpic[0]
		}
	}
	for i := range c.CustomFields {
		f := &c.CustomFields[i]
		if f.Role == "" {
			f.Role = "random"
		}
	}
}

var (
	reKey   = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,19}$`)
	reCF    = regexp.MustCompile(`^customfield_\d+$`)
	reNumID = regexp.MustCompile(`^\d+$`)
)

func (c *Config) validate() error {
	var errs []string
	add := func(f string, a ...any) { errs = append(errs, fmt.Sprintf(f, a...)) }
	if c.Server.Auth != "open" && c.Server.Auth != "cookie" && c.Server.Auth != "basic" {
		add("server.auth moet open, cookie of basic zijn")
	}
	if c.Server.SprintFormat != "greenhopper" && c.Server.SprintFormat != "object" {
		add("server.sprintFormat moet greenhopper of object zijn")
	}
	if c.Faults.HangPaths != "" {
		if _, err := regexp.Compile(c.Faults.HangPaths); err != nil {
			add("faults.hangPaths is geen geldige regex")
		}
	}
	if len(c.Projects) == 0 {
		add("minstens één project nodig")
	}
	seen := map[string]bool{}
	for _, p := range c.Projects {
		if !reKey.MatchString(p.Key) {
			add("projectsleutel %q ongeldig (A-Z, cijfers, _)", p.Key)
		}
		if seen[p.Key] {
			add("projectsleutel %q dubbel", p.Key)
		}
		seen[p.Key] = true
		if p.Teams < 1 || p.Teams > 50 {
			add("project %s: teams moet 1..50 zijn", p.Key)
		}
		for _, rel := range append(append([]int{}, p.PIWithoutStart...), p.PIWithoutRelease...) {
			if rel < -c.Generator.PIsBack || rel > c.Generator.PIsForward {
				add("project %s: relatieve PI %d valt buiten -%d..%d (pisBack/pisForward)", p.Key, rel, c.Generator.PIsBack, c.Generator.PIsForward)
			}
		}
		if p.EpicsPerPI < 0 || p.EpicsPerPI > 500 || p.StoriesPerEpic[0] < 0 || p.StoriesPerEpic[1] > 200 {
			add("project %s: aantallen buiten bereik (epicsPerPI 0..500, storiesPerEpic 0..200)", p.Key)
		}
	}
	st := map[string]bool{}
	ids := map[string]bool{}
	for _, s := range c.Statuses {
		if s.Category != "new" && s.Category != "indeterminate" && s.Category != "done" {
			add("status %q: categorie moet new, indeterminate of done zijn", s.Name)
		}
		if ids[s.ID] || !reNumID.MatchString(s.ID) {
			add("status-ID %q ongeldig of dubbel", s.ID)
		}
		ids[s.ID] = true
		st[strings.ToLower(s.Name)] = true
	}
	for name, wf := range map[string][]string{"epic": c.Workflows.Epic, "story": c.Workflows.Story, "feature": c.Workflows.Feature} {
		if len(wf) < 2 {
			add("workflow %s heeft minstens 2 statussen nodig", name)
		}
		for _, s := range wf {
			if !st[strings.ToLower(s)] {
				add("workflow %s: status %q bestaat niet", name, s)
			}
		}
	}
	if c.Workflows.RejectStatus != "" && !st[strings.ToLower(c.Workflows.RejectStatus)] {
		add("rejectStatus %q bestaat niet", c.Workflows.RejectStatus)
	}
	fids := map[string]bool{}
	for _, f := range c.CustomFields {
		if !reCF.MatchString(f.ID) {
			add("custom field-ID %q moet de vorm customfield_12345 hebben", f.ID)
		}
		if fids[f.ID] {
			add("custom field %s dubbel", f.ID)
		}
		fids[f.ID] = true
		if !validRoles[f.Role] {
			add("custom field %s: onbekende rol %q", f.ID, f.Role)
		}
		if (f.Type == "option" || f.Role == "commitment") && len(f.Options) == 0 && f.Role != "team" {
			add("custom field %s: type option zonder opties", f.ID)
		}
		for _, o := range f.Options {
			if !reNumID.MatchString(o.ID) {
				add("custom field %s: optie-ID %q moet numeriek zijn", f.ID, o.ID)
			}
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

var validRoles = map[string]bool{"commitment": true, "team": true, "sprint": true, "sprintLegacy": true, "storyPoints": true,
	"epicLink": true, "parentLink": true, "devStart": true, "devEndFirst": true, "devEndLast": true, "random": true}
