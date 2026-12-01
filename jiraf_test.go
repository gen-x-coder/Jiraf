package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	cfg, err := parseConfig(defaultConfig)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Generator.Now = "2026-11-26T12:00:00"
	s, err := generate(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// De changelog moet sluitend zijn: elke 'from' is de vorige 'to', en de laatste 'to' is de huidige waarde.
func TestChangelogConsistent(t *testing.T) {
	s := testStore(t)
	for _, i := range s.issues {
		status := ""
		vers := map[string]bool{}
		opts := map[string]string{}
		first := true
		for _, h := range i.Histories {
			if h.Created.Before(i.Created) || h.Created.After(s.now) {
				t.Fatalf("%s: historie buiten [created, now]", i.Key)
			}
			for _, it := range h.Items {
				switch it.FieldID {
				case "status":
					if !first && status != *it.From {
						t.Fatalf("%s: status-keten breekt (%s ≠ %s)", i.Key, status, *it.From)
					}
					status, first = *it.To, false
				case "fixVersions":
					if it.From != nil {
						delete(vers, *it.From)
					}
					if it.To != nil {
						vers[*it.To] = true
					}
				default:
					if it.FieldType == "custom" && s.fieldByID[strings.ToLower(it.FieldID)].Cfg.Role == "commitment" {
						if it.To == nil {
							delete(opts, it.FieldID)
						} else {
							opts[it.FieldID] = *it.To
						}
					}
				}
			}
		}
		if !first && status != i.Status.ID {
			t.Fatalf("%s: laatste status-overgang %s ≠ huidige %s", i.Key, status, i.Status.ID)
		}
		for _, v := range i.Versions {
			if !vers[strconv.Itoa(v.ID)] && !containsVersion(i.initVers, v) {
				t.Fatalf("%s: versie %s niet verklaard door historie of aanmaak", i.Key, v.Name)
			}
		}
		for k, v := range opts {
			if i.Options[k] != v {
				t.Fatalf("%s: commitment %s ≠ laatste historie %s", i.Key, i.Options[k], v)
			}
		}
		if (i.Resolution == nil) != (i.ResolutionDate == nil) {
			t.Fatalf("%s: resolution en resolutiondate niet consistent", i.Key)
		}
	}
}

func containsVersion(l []*Version, v *Version) bool {
	for _, x := range l {
		if x == v {
			return true
		}
	}
	return false
}

func TestDeterministic(t *testing.T) {
	a, b := testStore(t), testStore(t)
	if len(a.issues) != len(b.issues) {
		t.Fatal("zelfde seed, ander aantal issues")
	}
	for k := range a.issues {
		x, y := a.issues[k], b.issues[k]
		if x.Key != y.Key || x.Status.ID != y.Status.ID || len(x.Histories) != len(y.Histories) || !x.Created.Equal(y.Created) {
			t.Fatalf("zelfde seed, ander issue %s/%s", x.Key, y.Key)
		}
	}
}

func TestJQL(t *testing.T) {
	s := testStore(t)
	count := func(q string) int {
		t.Helper()
		l, err := s.search(q)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return len(l)
	}
	epics := 0
	for _, i := range s.issues {
		if i.Type.Name == "Epic" {
			epics++
		}
	}
	if n := count(`project in ("NRD1","NRD2","ZUID") AND issuetype in ("Epic") ORDER BY key ASC`); n != epics {
		t.Fatalf("Radix-basisquery: %d ≠ %d Epics", n, epics)
	}
	all := count(`category = "ART Noord" AND updated >= "2025-01-01" AND issuetype not in subTaskIssueTypes() ORDER BY created DESC`)
	if all == 0 {
		t.Fatal("ART-Flow-query vindt niets")
	}
	open := count(`statusCategory != Done`)
	done := count(`statusCategory = Done`)
	if open+done != len(s.issues) {
		t.Fatalf("statusCategory splitst niet sluitend: %d + %d ≠ %d", open, done, len(s.issues))
	}
	var ep *Issue
	for _, i := range s.issues {
		if i.Type.Name == "Epic" && len(s.childrenOf(i)) > 0 {
			ep = i
			break
		}
	}
	if n := count(`cf[10005] = "` + ep.Key + `" ORDER BY key ASC`); n != len(s.childrenOf(ep)) {
		t.Fatalf("Epic Link-query: %d ≠ %d", n, len(s.childrenOf(ep)))
	}
	if n := count(`"Epic Link" = ` + ep.Key); n != len(s.childrenOf(ep)) {
		t.Fatal("Epic Link op naam werkt niet")
	}
	if n := count(`parent = "` + ep.Key + `"`); n != 0 {
		t.Fatal("parent = Epic hoort zonder parentIncludesEpic niets te vinden")
	}
	if n := count(`id in (` + strconv.Itoa(ep.ID) + `)`); n != 1 {
		t.Fatal("id in (...) werkt niet")
	}
	if count(`resolution = Unresolved`)+count(`resolution is not EMPTY`) != len(s.issues) {
		t.Fatal("resolution Unresolved/not EMPTY niet sluitend")
	}
	if count(`updated >= -30d`) == 0 || count(`created < startOfYear()`) == 0 {
		t.Fatal("relatieve datums of functies werken niet")
	}
	if count(`sprint in openSprints()`) == 0 {
		t.Fatal("openSprints() vindt niets")
	}
	// Radix Scrum: bordquery
	if count(`Project="NRD1" AND (updated >= "2026-09-01" OR statusCategory != Done) AND issuetype not in subTaskIssueTypes()`) == 0 {
		t.Fatal("Radix Scrum-bordquery vindt niets")
	}
	if count(`"PI objective status" = Committed`) == 0 {
		t.Fatal("custom field op naam werkt niet")
	}
	for _, bad := range []string{`foo = 1`, `project = `, `status was Done`, `project in ("A"`, `x = membersOf("y")`} {
		if _, err := s.search(bad); err == nil {
			t.Fatalf("ongeldige JQL %q geaccepteerd", bad)
		}
	}
}

func (s *Store) childrenOf(ep *Issue) []*Issue {
	var o []*Issue
	for _, i := range s.issues {
		if i.Epic == ep {
			o = append(o, i)
		}
	}
	return o
}

func TestHTTP(t *testing.T) {
	cfg, _ := parseConfig(defaultConfig)
	cfg.Generator.Now = "2026-11-26T12:00:00"
	st, _ := generate(cfg)
	app := &App{cfg: cfg, store: st, path: t.TempDir() + "/x.json"}
	srv := httptest.NewServer(app)
	defer srv.Close()
	get := func(p string, h ...string) (*http.Response, map[string]any) {
		req, _ := http.NewRequest("GET", srv.URL+p, nil)
		for k := 0; k+1 < len(h); k += 2 {
			req.Header.Set(h[k], h[k+1])
		}
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		json.NewDecoder(r.Body).Decode(&m)
		r.Body.Close()
		return r, m
	}
	r, m := get("/rest/api/2/search?jql=issuetype%3DEpic&maxResults=5000&fields=summary,customfield_12500")
	if r.StatusCode != 200 || int(m["maxResults"].(float64)) != 1000 {
		t.Fatalf("search: %d %v", r.StatusCode, m["maxResults"])
	}
	iss := m["issues"].([]any)[0].(map[string]any)["fields"].(map[string]any)
	if _, ok := iss["status"]; ok {
		t.Fatal("fields-filter laat ongevraagd veld door")
	}
	r, _ = get("/rest/api/2/search?jql=bogus%3D1")
	if r.StatusCode != 400 {
		t.Fatal("ongeldige JQL geeft geen 400")
	}
	// CORS: toegestane origin krijgt credentials-headers, andere niet
	r, _ = get("/rest/api/2/myself", "Origin", "http://localhost:8081")
	if r.Header.Get("Access-Control-Allow-Origin") != "http://localhost:8081" || r.Header.Get("Access-Control-Allow-Credentials") != "true" {
		t.Fatal("CORS voor toegestane origin ontbreekt")
	}
	r, _ = get("/rest/api/2/myself", "Origin", "http://evil.example")
	if r.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("CORS voor onbekende origin")
	}
	// Changelog-paginering
	var ep *Issue
	for _, i := range st.issues {
		if len(i.Histories) > 3 {
			ep = i
			break
		}
	}
	_, m = get("/rest/api/2/issue/" + ep.Key + "/changelog?startAt=1&maxResults=2")
	if int(m["total"].(float64)) != len(ep.Histories) || len(m["values"].([]any)) != 2 {
		t.Fatal("changelog-paginering klopt niet")
	}
	// Agile: borden per project met paginering, en bordissues
	_, m = get("/rest/agile/1.0/board?projectKeyOrId=NRD1")
	if len(m["values"].([]any)) != 3 || m["isLast"] != true {
		t.Fatalf("borden NRD1: %v", m["total"])
	}
	bid := int(m["values"].([]any)[0].(map[string]any)["id"].(float64))
	_, m = get("/rest/agile/1.0/board/" + strconv.Itoa(bid) + "/issue?maxResults=1000&jql=issuetype%20not%20in%20subTaskIssueTypes()")
	if int(m["maxResults"].(float64)) != 50 || int(m["total"].(float64)) == 0 {
		t.Fatal("bordissues of paginering klopt niet")
	}
	// Foutsimulatie 429
	app.cfg.Faults.Rate429Every = 1
	r, _ = get("/rest/api/2/myself")
	if r.StatusCode != 429 || r.Header.Get("Retry-After") == "" {
		t.Fatal("429-simulatie werkt niet")
	}
	app.cfg.Faults.Rate429Every = 0
	// Cookie-auth
	app.cfg.Server.Auth = "cookie"
	r, _ = get("/rest/api/2/myself")
	if r.StatusCode != 401 {
		t.Fatal("cookie-auth zonder cookie geeft geen 401")
	}
	r, _ = get("/rest/api/2/myself", "Cookie", "JSESSIONID=jiraf-sessie")
	if r.StatusCode != 200 {
		t.Fatal("cookie-auth met cookie werkt niet")
	}
}

// PI-versies zonder datums: de velden ontbreken in het antwoord, zoals in Jira.
func TestVersionsWithoutDates(t *testing.T) {
	cfg, _ := parseConfig(defaultConfig)
	cfg.Generator.Now = "2026-11-26T12:00:00"
	for i := range cfg.Projects {
		if cfg.Projects[i].Key == "ZUID" {
			cfg.Projects[i].PIWithoutStart = []int{-1, 1}
			cfg.Projects[i].PIWithoutRelease = []int{0, 1}
		}
	}
	st, err := generate(cfg)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][2]bool{}
	for _, v := range st.projByKey["ZUID"].Versions {
		m := st.versionJSON("", v)
		_, hs := m["startDate"]
		_, hr := m["releaseDate"]
		got[v.Name] = [2]bool{hs, hr}
	}
	want := map[string][2]bool{"PI 2026 Q3": {false, true}, "PI 2026 Q4": {true, false}, "PI 2027 Q1": {false, false}, "PI 2026 Q2": {true, true}}
	for name, w := range want {
		if got[name] != w {
			t.Fatalf("%s: start/release aanwezig = %v, verwacht %v", name, got[name], w)
		}
	}
	// standaardconfig: NRD2 heeft een toekomstige PI (+2) zonder datums
	def, _ := parseConfig(defaultConfig)
	if p := def.Projects[1]; p.Key != "NRD2" || len(p.PIWithoutStart) != 1 || p.PIWithoutStart[0] != 2 {
		t.Fatal("standaardconfig mist de datumloze toekomstige PI voor NRD2")
	}
	bad, _ := parseConfig(defaultConfig)
	bad.Projects[0].PIWithoutStart = []int{9}
	if bad.validate() == nil {
		t.Fatal("relatieve PI buiten bereik niet geweigerd")
	}
}
