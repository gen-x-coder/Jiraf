package main

// Kleine JQL-parser en -evaluator. Ondersteunt de constructies die de dashboards gebruiken
// (en meer): AND/OR/NOT, haakjes, = != > >= < <= ~ !~ IN, NOT IN, IS [NOT] EMPTY,
// functies (subTaskIssueTypes(), openSprints(), currentUser(), startOfDay(-1) ...), cf[12345],
// veldnamen met aanhalingstekens, relatieve datums (-30d) en ORDER BY.
// Onbekende velden of functies geven, net als Jira, een HTTP 400 met errorMessages.

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type tok struct {
	kind string // word | str | op | ( | ) | ,
	v    string
}

func lex(q string) ([]tok, error) {
	var out []tok
	rs := []rune(q)
	for i := 0; i < len(rs); {
		c := rs[i]
		switch {
		case unicode.IsSpace(c):
			i++
		case c == '(' || c == ')' || c == ',':
			out = append(out, tok{string(c), string(c)})
			i++
		case c == '"' || c == '\'':
			j := i + 1
			var b strings.Builder
			for j < len(rs) && rs[j] != c {
				if rs[j] == '\\' && j+1 < len(rs) {
					j++
				}
				b.WriteRune(rs[j])
				j++
			}
			if j >= len(rs) {
				return nil, fmt.Errorf("Error in the JQL Query: unterminated quote (at position %d)", i)
			}
			out = append(out, tok{"str", b.String()})
			i = j + 1
		case strings.ContainsRune("=!<>~", c):
			j := i + 1
			if j < len(rs) && (rs[j] == '=' || rs[j] == '~') {
				j++
			}
			op := string(rs[i:j])
			if op == "!" {
				return nil, fmt.Errorf("Error in the JQL Query: unexpected '!' (at position %d)", i)
			}
			out = append(out, tok{"op", op})
			i = j
		default:
			j := i
			for j < len(rs) && !unicode.IsSpace(rs[j]) && !strings.ContainsRune("()=!<>~,\"'", rs[j]) {
				j++
			}
			out = append(out, tok{"word", string(rs[i:j])})
			i = j
		}
	}
	return out, nil
}

type node interface{}
type andNode struct{ a, b node }
type orNode struct{ a, b node }
type notNode struct{ a node }
type clause struct {
	field string
	op    string // = != > >= < <= ~ !~ in notin is isnot
	vals  []jval
}
type jval struct {
	s     string
	fn    string
	args  []string
	empty bool
}
type orderKey struct {
	field string
	desc  bool
}
type query struct {
	root  node
	order []orderKey
}

type parser struct {
	t []tok
	i int
}

func (p *parser) peek() *tok {
	if p.i < len(p.t) {
		return &p.t[p.i]
	}
	return nil
}
func (p *parser) isWord(w string) bool {
	t := p.peek()
	return t != nil && t.kind == "word" && strings.EqualFold(t.v, w)
}

func parseJQL(q string) (*query, error) {
	toks, err := lex(q)
	if err != nil {
		return nil, err
	}
	p := &parser{t: toks}
	out := &query{}
	if len(toks) > 0 && !p.isWord("order") {
		if out.root, err = p.or(); err != nil {
			return nil, err
		}
	}
	if p.isWord("order") {
		p.i++
		if !p.isWord("by") {
			return nil, fmt.Errorf("Error in the JQL Query: Expecting 'by' after 'order'.")
		}
		p.i++
		for {
			t := p.peek()
			if t == nil || (t.kind != "word" && t.kind != "str") {
				return nil, fmt.Errorf("Error in the JQL Query: Expecting a field name in ORDER BY.")
			}
			k := orderKey{field: strings.ToLower(t.v)}
			p.i++
			if p.isWord("desc") {
				k.desc = true
				p.i++
			} else if p.isWord("asc") {
				p.i++
			}
			out.order = append(out.order, k)
			if t := p.peek(); t != nil && t.kind == "," {
				p.i++
				continue
			}
			break
		}
	}
	if p.peek() != nil {
		return nil, fmt.Errorf("Error in the JQL Query: Expecting either 'OR' or 'AND' but got '%s'.", p.peek().v)
	}
	return out, nil
}

func (p *parser) or() (node, error) {
	a, err := p.and()
	if err != nil {
		return nil, err
	}
	for p.isWord("or") {
		p.i++
		b, err := p.and()
		if err != nil {
			return nil, err
		}
		a = orNode{a, b}
	}
	return a, nil
}

func (p *parser) and() (node, error) {
	a, err := p.not()
	if err != nil {
		return nil, err
	}
	for p.isWord("and") {
		p.i++
		b, err := p.not()
		if err != nil {
			return nil, err
		}
		a = andNode{a, b}
	}
	return a, nil
}

func (p *parser) not() (node, error) {
	if p.isWord("not") {
		p.i++
		a, err := p.not()
		return notNode{a}, err
	}
	if t := p.peek(); t != nil && t.kind == "(" {
		p.i++
		a, err := p.or()
		if err != nil {
			return nil, err
		}
		if t := p.peek(); t == nil || t.kind != ")" {
			return nil, fmt.Errorf("Error in the JQL Query: Expecting ')'.")
		}
		p.i++
		return a, nil
	}
	return p.clause()
}

func (p *parser) clause() (node, error) {
	t := p.peek()
	if t == nil || (t.kind != "word" && t.kind != "str") {
		return nil, fmt.Errorf("Error in the JQL Query: Expecting a field name.")
	}
	c := &clause{field: strings.ToLower(t.v)}
	p.i++
	t = p.peek()
	switch {
	case t == nil:
		return nil, fmt.Errorf("Error in the JQL Query: Expecting operator after '%s'.", c.field)
	case t.kind == "op":
		c.op = t.v
		p.i++
	case p.isWord("in"):
		c.op = "in"
		p.i++
	case p.isWord("not"):
		p.i++
		if !p.isWord("in") {
			return nil, fmt.Errorf("Error in the JQL Query: Expecting 'IN' after 'NOT'.")
		}
		c.op = "notin"
		p.i++
	case p.isWord("is"):
		p.i++
		c.op = "is"
		if p.isWord("not") {
			c.op = "isnot"
			p.i++
		}
	case p.isWord("was") || p.isWord("changed"):
		return nil, fmt.Errorf("Jiraf ondersteunt de JQL-operator '%s' (historie-zoeken) niet.", strings.ToUpper(t.v))
	default:
		return nil, fmt.Errorf("Error in the JQL Query: Expecting operator but got '%s'.", t.v)
	}
	if c.op == "in" || c.op == "notin" {
		if t := p.peek(); t != nil && t.kind == "(" {
			p.i++
			for {
				v, err := p.value()
				if err != nil {
					return nil, err
				}
				c.vals = append(c.vals, v)
				t := p.peek()
				if t != nil && t.kind == "," {
					p.i++
					continue
				}
				if t == nil || t.kind != ")" {
					return nil, fmt.Errorf("Error in the JQL Query: Expecting ')' to close the list.")
				}
				p.i++
				break
			}
			return c, nil
		}
	}
	v, err := p.value()
	if err != nil {
		return nil, err
	}
	c.vals = []jval{v}
	return c, nil
}

func (p *parser) value() (jval, error) {
	t := p.peek()
	if t == nil || (t.kind != "word" && t.kind != "str") {
		return jval{}, fmt.Errorf("Error in the JQL Query: Expecting a value.")
	}
	p.i++
	if t.kind == "word" && (strings.EqualFold(t.v, "empty") || strings.EqualFold(t.v, "null")) {
		return jval{empty: true}, nil
	}
	if n := p.peek(); t.kind == "word" && n != nil && n.kind == "(" {
		p.i++
		v := jval{fn: strings.ToLower(t.v)}
		for {
			a := p.peek()
			if a == nil {
				return v, fmt.Errorf("Error in the JQL Query: unclosed function call.")
			}
			p.i++
			if a.kind == ")" {
				break
			}
			if a.kind == "," {
				continue
			}
			v.args = append(v.args, a.v)
		}
		return v, nil
	}
	return jval{s: t.v}, nil
}

// ---------- evaluatie ----------

type evalCtx struct {
	s *Store
}

var reRel = regexp.MustCompile(`^([-+]?)(\d+)([wdhm])$`)

func (e *evalCtx) date(v jval) (time.Time, error) {
	s := e.s
	if v.fn != "" {
		base := s.now
		off := 0
		if len(v.args) > 0 {
			if m := reRel.FindStringSubmatch(v.args[0]); m != nil {
				n, _ := strconv.Atoi(m[2])
				if m[1] == "-" {
					n = -n
				}
				off = n
			}
		}
		d := time.Date(base.Year(), base.Month(), base.Day(), 0, 0, 0, 0, s.loc)
		switch v.fn {
		case "now":
			return base, nil
		case "startofday":
			return d.AddDate(0, 0, off), nil
		case "endofday":
			return d.AddDate(0, 0, off+1).Add(-time.Second), nil
		case "startofweek":
			return d.AddDate(0, 0, -int((d.Weekday()+6)%7)+7*off), nil
		case "startofmonth":
			return time.Date(d.Year(), d.Month()+time.Month(off), 1, 0, 0, 0, 0, s.loc), nil
		case "startofyear":
			return time.Date(d.Year()+off, 1, 1, 0, 0, 0, 0, s.loc), nil
		}
		return time.Time{}, fmt.Errorf("Unable to find JQL function '%s()'.", v.fn)
	}
	if m := reRel.FindStringSubmatch(strings.ReplaceAll(v.s, " ", "")); m != nil {
		n, _ := strconv.Atoi(m[2])
		if m[1] == "-" {
			n = -n
		}
		u := map[string]time.Duration{"w": 7 * day, "d": day, "h": time.Hour, "m": time.Minute}[m[3]]
		return s.now.Add(time.Duration(n) * u), nil
	}
	t, err := parseUserDate(v.s, s.loc)
	if err != nil {
		return t, fmt.Errorf("Date value '%s' for field is invalid. Valid formats include: 'yyyy/MM/dd HH:mm', 'yyyy-MM-dd HH:mm', 'yyyy/MM/dd', 'yyyy-MM-dd', or a period format e.g. '-5d', '4w 2d'.", v.s)
	}
	return t, nil
}

// expand zet functiewaarden om in gewone waarden.
func (e *evalCtx) expand(vals []jval) ([]string, bool, error) {
	var out []string
	hasEmpty := false
	for _, v := range vals {
		if v.empty {
			hasEmpty = true
			continue
		}
		switch v.fn {
		case "":
			out = append(out, strings.ToLower(v.s))
		case "subtaskissuetypes", "standardissuetypes":
			for _, t := range e.s.issueTypes {
				if t.Subtask == (v.fn == "subtaskissuetypes") {
					out = append(out, strings.ToLower(t.Name))
				}
			}
		case "currentuser":
			out = append(out, strings.ToLower(e.s.cfg.Server.User.Name))
		case "opensprints", "closedsprints", "futuresprints":
			want := map[string]string{"opensprints": "active", "closedsprints": "closed", "futuresprints": "future"}[v.fn]
			for _, sp := range e.s.sprints {
				if sp.State == want {
					out = append(out, strconv.Itoa(sp.ID))
				}
			}
		default:
			return nil, false, fmt.Errorf("Unable to find JQL function '%s()'.", v.fn)
		}
	}
	return out, hasEmpty, nil
}

type fieldKind int

const (
	kText fieldKind = iota
	kDate
	kNum
)

// accessor geeft het soort veld en een functie die de (kleine letters) waarden van een issue levert.
func (e *evalCtx) accessor(name string) (fieldKind, func(*Issue) []string, func(*Issue) *time.Time, error) {
	s := e.s
	lc := strings.ToLower(strings.TrimSpace(name))
	dateF := func(f func(*Issue) *time.Time) (fieldKind, func(*Issue) []string, func(*Issue) *time.Time, error) {
		return kDate, nil, f, nil
	}
	low := func(a ...string) []string {
		var o []string
		for _, x := range a {
			if x != "" {
				o = append(o, strings.ToLower(x))
			}
		}
		return o
	}
	switch lc {
	case "project":
		return kText, func(i *Issue) []string { return low(i.Project.Key, i.Project.Name, strconv.Itoa(i.Project.ID)) }, nil, nil
	case "issuetype", "type":
		return kText, func(i *Issue) []string { return low(i.Type.Name, i.Type.ID) }, nil, nil
	case "status":
		return kText, func(i *Issue) []string { return low(i.Status.Name, i.Status.ID) }, nil, nil
	case "statuscategory":
		return kText, func(i *Issue) []string {
			c := i.Status.Category
			return low(c, catName(c), catID(c))
		}, nil, nil
	case "category":
		return kText, func(i *Issue) []string {
			if i.Project.Category == nil {
				return nil
			}
			return low(i.Project.Category.Name, strconv.Itoa(i.Project.Category.ID))
		}, nil, nil
	case "key", "issuekey", "id", "issue":
		return kNum, func(i *Issue) []string { return low(i.Key, strconv.Itoa(i.ID)) }, nil, nil
	case "resolution":
		return kText, func(i *Issue) []string {
			if i.Resolution == nil {
				return []string{"unresolved"}
			}
			return low(i.Resolution.Name, i.Resolution.ID)
		}, nil, nil
	case "created", "createddate":
		return dateF(func(i *Issue) *time.Time { return &i.Created })
	case "updated", "updateddate":
		return dateF(func(i *Issue) *time.Time { return &i.Updated })
	case "resolved", "resolutiondate":
		return dateF(func(i *Issue) *time.Time { return i.ResolutionDate })
	case "fixversion":
		return kText, func(i *Issue) []string {
			var o []string
			for _, v := range i.Versions {
				o = append(o, low(v.Name, strconv.Itoa(v.ID))...)
			}
			return o
		}, nil, nil
	case "component":
		return kText, func(i *Issue) []string {
			var o []string
			for _, c := range i.Components {
				o = append(o, low(c.Name, strconv.Itoa(c.ID))...)
			}
			return o
		}, nil, nil
	case "labels":
		return kText, func(i *Issue) []string { return low(i.Labels...) }, nil, nil
	case "assignee", "reporter":
		return kText, func(i *Issue) []string {
			u := i.Assignee
			if lc == "reporter" {
				u = i.Reporter
			}
			if u == nil {
				return nil
			}
			return low(u.Name, u.Key, u.DisplayName)
		}, nil, nil
	case "priority":
		return kText, func(i *Issue) []string { return low(i.Priority) }, nil, nil
	case "summary", "text", "description":
		return kText, func(i *Issue) []string { return low(i.Summary) }, nil, nil
	case "parent":
		return kText, func(i *Issue) []string {
			var o []string
			if i.Parent != nil {
				o = low(i.Parent.Key, strconv.Itoa(i.Parent.ID))
			}
			if s.cfg.Server.ParentIncludesEpic && i.Epic != nil {
				o = append(o, low(i.Epic.Key, strconv.Itoa(i.Epic.ID))...)
			}
			return o
		}, nil, nil
	case "sprint":
		return kText, func(i *Issue) []string {
			var o []string
			for _, sp := range i.Sprints {
				o = append(o, low(sp.Name, strconv.Itoa(sp.ID))...)
			}
			return o
		}, nil, nil
	}
	// custom field: cf[123], customfield_123 of veldnaam
	var fd *FieldDef
	if m := regexp.MustCompile(`^cf\[(\d+)\]$`).FindStringSubmatch(lc); m != nil {
		fd = s.fieldByID["customfield_"+m[1]]
	} else if x := s.fieldByID[lc]; x != nil && x.Custom {
		fd = x
	} else if x := s.fieldByName[lc]; x != nil && x.Custom {
		fd = x
	}
	if fd == nil || fd.Cfg == nil {
		return 0, nil, nil, fmt.Errorf("Field '%s' does not exist or you do not have permission to view it.", name)
	}
	f := fd.Cfg
	switch {
	case f.Role == "devStart" || f.Role == "devEndFirst" || f.Role == "devEndLast" || f.Type == "date" || f.Type == "datetime":
		return dateF(func(i *Issue) *time.Time {
			v := s.customValue(i, f)
			if t, ok := v.(time.Time); ok {
				return &t
			}
			return nil
		})
	}
	return kText, func(i *Issue) []string { return low(s.customStrings(i, f)...) }, nil, nil
}

func catName(c string) string {
	return map[string]string{"new": "To Do", "indeterminate": "In Progress", "done": "Done"}[c]
}
func catID(c string) string {
	return map[string]string{"new": "2", "indeterminate": "4", "done": "3"}[c]
}

func (e *evalCtx) match(n node, i *Issue, cache map[*clause]*compiled) (bool, error) {
	switch x := n.(type) {
	case nil:
		return true, nil
	case andNode:
		a, err := e.match(x.a, i, cache)
		if err != nil || !a {
			return false, err
		}
		return e.match(x.b, i, cache)
	case orNode:
		a, err := e.match(x.a, i, cache)
		if err != nil || a {
			return a, err
		}
		return e.match(x.b, i, cache)
	case notNode:
		a, err := e.match(x.a, i, cache)
		return !a, err
	case *clause:
		c := cache[x]
		if c == nil {
			var err error
			if c, err = e.compile(x); err != nil {
				return false, err
			}
			cache[x] = c
		}
		return c.test(i), nil
	}
	return false, fmt.Errorf("interne fout in JQL")
}

type compiled struct {
	test func(*Issue) bool
}

func (e *evalCtx) compile(c *clause) (*compiled, error) {
	kind, getS, getT, err := e.accessor(c.field)
	if err != nil {
		return nil, err
	}
	if c.op == "is" || c.op == "isnot" {
		if len(c.vals) != 1 || !c.vals[0].empty {
			return nil, fmt.Errorf("Error in the JQL Query: IS only accepts EMPTY or NULL.")
		}
		want := c.op == "is"
		return &compiled{func(i *Issue) bool {
			var empty bool
			if kind == kDate {
				empty = getT(i) == nil
			} else {
				v := getS(i)
				empty = len(v) == 0 || (c.field == "resolution" && v[0] == "unresolved")
			}
			return empty == want
		}}, nil
	}
	if kind == kDate {
		if c.op == "in" || c.op == "notin" || c.op == "~" || c.op == "!~" {
			return nil, fmt.Errorf("The operator '%s' is not supported by the '%s' field.", c.op, c.field)
		}
		ref, err := e.date(c.vals[0])
		if err != nil {
			return nil, err
		}
		return &compiled{func(i *Issue) bool {
			t := getT(i)
			if t == nil {
				return false
			}
			switch c.op {
			case "=":
				return t.Equal(ref)
			case "!=":
				return !t.Equal(ref)
			case ">":
				return t.After(ref)
			case ">=":
				return !t.Before(ref)
			case "<":
				return t.Before(ref)
			case "<=":
				return !t.After(ref)
			}
			return false
		}}, nil
	}
	vals, hasEmpty, err := e.expand(c.vals)
	if err != nil {
		return nil, err
	}
	set := map[string]bool{}
	for _, v := range vals {
		set[v] = true
	}
	switch c.op {
	case "=", "in":
		return &compiled{func(i *Issue) bool {
			v := getS(i)
			if hasEmpty && (len(v) == 0 || (c.field == "resolution" && v[0] == "unresolved")) {
				return true
			}
			for _, x := range v {
				if set[x] {
					return true
				}
			}
			return false
		}}, nil
	case "!=", "notin":
		return &compiled{func(i *Issue) bool {
			v := getS(i)
			if len(v) == 0 {
				return false // Jira: != en NOT IN slaan lege velden over
			}
			if hasEmpty && c.field == "resolution" && v[0] == "unresolved" {
				return false
			}
			for _, x := range v {
				if set[x] {
					return false
				}
			}
			return true
		}}, nil
	case "~", "!~":
		needle := strings.Trim(strings.ToLower(strings.Join(vals, " ")), "*")
		return &compiled{func(i *Issue) bool {
			hit := false
			for _, x := range getS(i) {
				if strings.Contains(x, needle) {
					hit = true
				}
			}
			return hit == (c.op == "~")
		}}, nil
	case ">", ">=", "<", "<=":
		if kind != kNum || len(vals) != 1 {
			return nil, fmt.Errorf("The operator '%s' is not supported by the '%s' field.", c.op, c.field)
		}
		ref, ok := e.numRef(vals[0])
		if !ok {
			return nil, fmt.Errorf("The value '%s' does not exist for the field '%s'.", vals[0], c.field)
		}
		return &compiled{func(i *Issue) bool {
			n := i.ID
			switch c.op {
			case ">":
				return n > ref
			case ">=":
				return n >= ref
			case "<":
				return n < ref
			}
			return n <= ref
		}}, nil
	}
	return nil, fmt.Errorf("Error in the JQL Query: unsupported operator '%s'.", c.op)
}

func (e *evalCtx) numRef(v string) (int, bool) {
	if n, err := strconv.Atoi(v); err == nil {
		return n, true
	}
	if is := e.s.byKey[strings.ToUpper(v)]; is != nil {
		return is.ID, true
	}
	return 0, false
}

func (s *Store) search(jql string) ([]*Issue, error) {
	q, err := parseJQL(jql)
	if err != nil {
		return nil, err
	}
	e := &evalCtx{s: s}
	cache := map[*clause]*compiled{}
	var out []*Issue
	for _, i := range s.issues {
		ok, err := e.match(q.root, i, cache)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, i)
		}
	}
	order := q.order
	if len(order) == 0 {
		order = []orderKey{{"created", true}}
	}
	for _, k := range order {
		switch k.field {
		case "key", "issuekey", "id", "created", "createddate", "updated", "updateddate", "resolved", "resolutiondate", "status", "priority", "rank", "project", "issuetype", "type":
		default:
			if _, _, _, err := e.accessor(k.field); err != nil {
				return nil, fmt.Errorf("Not able to sort using field '%s'.", k.field)
			}
		}
	}
	sort.SliceStable(out, func(a, b int) bool {
		for _, k := range order {
			c := compareBy(k.field, out[a], out[b])
			if c != 0 {
				if k.desc {
					return c > 0
				}
				return c < 0
			}
		}
		return false
	})
	return out, nil
}

func compareBy(f string, a, b *Issue) int {
	cmpT := func(x, y *time.Time) int {
		switch {
		case x == nil && y == nil:
			return 0
		case x == nil:
			return 1
		case y == nil:
			return -1
		case x.Before(*y):
			return -1
		case x.After(*y):
			return 1
		}
		return 0
	}
	switch f {
	case "key", "issuekey":
		if a.Project.Key != b.Project.Key {
			return strings.Compare(a.Project.Key, b.Project.Key)
		}
		return a.Num - b.Num
	case "id", "rank":
		return a.ID - b.ID
	case "created", "createddate":
		return cmpT(&a.Created, &b.Created)
	case "updated", "updateddate":
		return cmpT(&a.Updated, &b.Updated)
	case "resolved", "resolutiondate":
		return cmpT(a.ResolutionDate, b.ResolutionDate)
	case "status":
		return strings.Compare(a.Status.Name, b.Status.Name)
	case "priority":
		return strings.Compare(a.Priority, b.Priority)
	case "project":
		return strings.Compare(a.Project.Key, b.Project.Key)
	case "issuetype", "type":
		return strings.Compare(a.Type.Name, b.Type.Name)
	}
	return 0
}
