package mesh

import (
	"fmt"
	"sort"
	"strings"
)

// PlanStep is one node of a pipeline as shown to the AI or a person.
type PlanStep struct {
	Node     string       `json:"node"`
	Name     string       `json:"name,omitempty"`
	Script   string       `json:"script"`
	Runs     int          `json:"runs"`
	Branches []PlanBranch `json:"branches"`
}

// PlanBranch is what follows a node under one condition.
type PlanBranch struct {
	When    string `json:"when"`    // "exit:0", "exit:1:conflict", ...
	Then    string `json:"then"`    // a node id, "END", or "AI" when unknown
	Seen    int    `json:"seen"`    // how often this was observed
	Trusted bool   `json:"trusted"` // replayed by ScriptMesh; otherwise the AI does it
	// Meaning says what a failure signature stands for: the error message
	// it was made from.
	Meaning string `json:"meaning,omitempty"`
}

// Plan is the layout of one intent's pipeline: what ScriptMesh will run for
// a request, where it branches, and where it hands the work to the AI.
type Plan struct {
	Known     bool              `json:"known"`
	Intent    string            `json:"intent,omitempty"`
	Template  string            `json:"template,omitempty"`
	Params    map[string]string `json:"params,omitempty"`
	Start     []PlanBranch      `json:"start,omitempty"`
	Steps     []PlanStep        `json:"steps,omitempty"`
	MainPath  []string          `json:"main_path,omitempty"` // node ids when every step succeeds
	Complete  bool              `json:"complete"`            // the main path reaches END without the AI
	Note      string            `json:"note,omitempty"`
	Diagram   string            `json:"diagram,omitempty"` // Mermaid
	Replays   int               `json:"replays"`
	AIRuns    int               `json:"ai_runs"`
	AvgTokens int64             `json:"avg_ai_tokens,omitempty"`
}

// meaning is what a condition stands for when its name does not say.
func (m *Mesh) meaning(es *EdgeSet) string {
	if _, ok := generic(es.Cond); ok {
		if n := m.Nodes[es.From]; n != nil {
			return n.Signals[es.Cond]
		}
	}
	if es.CatchAll {
		return "any other failure with this exit code"
	}
	return ""
}

// condText is a condition as written on an arrow.
func (m *Mesh) condText(es *EdgeSet) string {
	switch es.Cond {
	case "":
		return ""
	case "exit:0":
		return "ok"
	}
	if g, ok := generic(es.Cond); ok {
		if sig := m.meaning(es); sig != "" {
			if i := strings.LastIndex(sig, " | "); i >= 0 {
				sig = sig[i+3:]
			}
			return g + " · " + short(sig, 48)
		}
		return es.Cond
	}
	if es.CatchAll {
		return es.Cond + " · any other"
	}
	return es.Cond
}

func (m *Mesh) branches(it *Intent, from string) []PlanBranch {
	var out []PlanBranch
	for _, es := range it.Edges {
		if es.From != from {
			continue
		}
		for _, e := range es.To {
			out = append(out, PlanBranch{When: es.Cond, Then: e.To, Seen: e.Seen, Trusted: e.Trusted, Meaning: m.meaning(es)})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].When != out[j].When {
			return out[i].When < out[j].When
		}
		return out[i].Seen > out[j].Seen
	})
	return out
}

// PlanFor lays out the pipeline of an intent, with scripts filled in for
// the given slot values.
func (m *Mesh) PlanFor(it *Intent, params map[string]string) *Plan {
	p := &Plan{Known: true, Intent: it.ID, Template: TemplateString(it.Template), Params: params,
		Replays: it.Replays, AIRuns: it.AIRuns, AvgTokens: it.AvgAITokens()}
	p.Start = m.branches(it, Start)
	ids := map[string]bool{}
	for _, es := range it.Edges {
		if es.From != Start {
			ids[es.From] = true
		}
		for _, e := range es.To {
			if e.To != End {
				ids[e.To] = true
			}
		}
	}
	// Main path first, then the rest by id.
	cur, cond := Start, ""
	seen := map[string]bool{}
	for {
		e := it.Next(cur, cond)
		if e == nil {
			break
		}
		if e.To == End {
			p.Complete = true
			break
		}
		if seen[e.To] {
			break
		}
		seen[e.To] = true
		p.MainPath = append(p.MainPath, e.To)
		cur, cond = e.To, "exit:0"
	}
	order := append([]string{}, p.MainPath...)
	var rest []string
	for id := range ids {
		if !seen[id] {
			rest = append(rest, id)
		}
	}
	sort.Strings(rest)
	for _, id := range append(order, rest...) {
		n := m.Nodes[id]
		if n == nil {
			continue
		}
		p.Steps = append(p.Steps, PlanStep{Node: id, Name: n.Name, Script: Render(n.Script, params), Runs: n.Runs, Branches: m.branches(it, id)})
	}
	switch {
	case p.Complete:
		p.Note = "ScriptMesh runs this request from START to END without the AI when every step succeeds. A condition with no trusted branch is handed to the AI."
	case len(p.MainPath) > 0:
		p.Note = "ScriptMesh runs the first steps and hands the rest to the AI."
	default:
		p.Note = "This request was seen, but not often enough to be replayed yet: the AI does it and ScriptMesh records it."
	}
	p.Diagram = m.Mermaid(it, params)
	return p
}

func short(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func mermaidText(s string) string {
	return strings.NewReplacer("#", "#35;", `"`, "'", "[", "(", "]", ")", "|", "/", "<", "‹", ">", "›").Replace(s)
}

// walk lists an intent's edge sets from START outwards, the successful
// result of each step first, so that a drawing reads from top to bottom.
func (it *Intent) walk() []*EdgeSet {
	byFrom := map[string][]*EdgeSet{}
	for _, es := range it.Edges {
		byFrom[es.From] = append(byFrom[es.From], es)
	}
	rank := func(cond string) int {
		switch cond {
		case "":
			return 0
		case "exit:0":
			return 1
		}
		return 2
	}
	for _, l := range byFrom {
		sort.Slice(l, func(i, j int) bool {
			if rank(l[i].Cond) != rank(l[j].Cond) {
				return rank(l[i].Cond) < rank(l[j].Cond)
			}
			return l[i].Cond < l[j].Cond
		})
	}
	var out []*EdgeSet
	seen := map[string]bool{Start: true}
	queue := []string{Start}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, es := range byFrom[cur] {
			out = append(out, es)
			for _, e := range es.To {
				if e.To != End && !seen[e.To] {
					seen[e.To] = true
					queue = append(queue, e.To)
				}
			}
		}
	}
	// Steps no path from START reaches any more.
	var rest []string
	for from := range byFrom {
		if !seen[from] {
			rest = append(rest, from)
		}
	}
	sort.Strings(rest)
	for _, from := range rest {
		out = append(out, byFrom[from]...)
	}
	return out
}

// circled is the mark of the i-th pipeline in a drawing of several.
func circled(i int) string {
	if i >= 0 && i < 20 {
		return string(rune('①' + i))
	}
	return fmt.Sprintf("(%d)", i+1)
}

// Mermaid draws one intent's pipeline (or, with a nil intent, the whole
// map) as a Mermaid flowchart. Trusted edges are solid, edges still being
// learned are dotted.
//
// In a drawing of several pipelines each one has a mark (①, ②, ...). A step
// they share is drawn once, with a thick border, and so is an arrow they
// share. Where they part after the same step and the same result, each
// arrow carries the marks of the pipelines that take it.
func (m *Mesh) Mermaid(only *Intent, params map[string]string) string {
	intents := m.sortedIntents()
	if only != nil {
		intents = []*Intent{only}
	}
	multi := len(intents) > 1
	type arrow struct {
		from, to, group, label string
		trusted                bool
		marks                  []string
	}
	var (
		b        strings.Builder
		arrows   []*arrow
		byKey    = map[string]*arrow{}
		targets  = map[string]map[string]bool{} // step and result -> where the pipelines go
		takers   = map[string]map[string]bool{} // step and result -> the pipelines that pass
		nodes    []string
		users    = map[string]map[string]bool{} // step -> the pipelines that use it
		endLines []string
		user     string
	)
	node := func(id string) {
		if m.Nodes[id] == nil {
			return
		}
		if users[id] == nil {
			users[id] = map[string]bool{}
			nodes = append(nodes, id)
		}
		users[id][user] = true
	}
	b.WriteString("flowchart TD\n")
	for i, it := range intents {
		mark := ""
		if multi {
			mark = circled(i)
		}
		start, end := "S_"+it.ID, "E_"+it.ID
		fmt.Fprintf(&b, "  %s([\"%s\"])\n", start, mermaidText(strings.TrimSpace(mark+" "+short(TemplateString(it.Template), 50))))
		hasEnd := false
		user = it.ID
		for _, es := range it.walk() {
			from := es.From
			if from == Start {
				from = start
			} else {
				node(from)
			}
			for _, e := range es.To {
				to := e.To
				if to == End {
					to = end
					if !hasEnd {
						hasEnd = true
						endLines = append(endLines, fmt.Sprintf("  %s([\"%s\"])\n", end, strings.TrimSpace("done "+mark)))
					}
				} else {
					node(to)
				}
				label := m.condText(es)
				if !e.Trusted {
					label = strings.TrimSpace(label + " learning " + fmt.Sprint(e.Seen) + "/" + fmt.Sprint(max(m.PromoteAfter, 1)))
				}
				group := from + "\x00" + es.Cond
				key := group + "\x00" + to + "\x00" + label + fmt.Sprint(e.Trusted)
				a := byKey[key]
				if a == nil {
					a = &arrow{from: from, to: to, group: group, label: label, trusted: e.Trusted}
					byKey[key] = a
					arrows = append(arrows, a)
				}
				if mark != "" {
					a.marks = append(a.marks, mark)
				}
				if targets[group] == nil {
					targets[group], takers[group] = map[string]bool{}, map[string]bool{}
				}
				targets[group][to] = true
				takers[group][it.ID] = true
			}
		}
	}
	for _, id := range nodes {
		n := m.Nodes[id]
		label := n.Name
		if label == "" {
			label = short(Render(n.Script, params), 44)
		}
		fmt.Fprintf(&b, "  %s[\"%s\"]\n", id, mermaidText(label))
	}
	for _, l := range endLines {
		b.WriteString(l)
	}
	if multi {
		var shared []string
		for _, id := range nodes {
			if len(users[id]) > 1 {
				shared = append(shared, id)
			}
		}
		if len(shared) > 0 {
			b.WriteString("  classDef shared stroke-width:3px\n")
			fmt.Fprintf(&b, "  class %s shared\n", strings.Join(shared, ","))
		}
	}
	for _, a := range arrows {
		label := a.label
		if len(targets[a.group]) > 1 && len(takers[a.group]) > 1 {
			label = strings.TrimSpace(label + " " + strings.Join(a.marks, ""))
		}
		line := "-->"
		if !a.trusted {
			line = "-.->"
		}
		if label == "" {
			fmt.Fprintf(&b, "  %s %s %s\n", a.from, line, a.to)
		} else {
			fmt.Fprintf(&b, "  %s %s|\"%s\"| %s\n", a.from, line, mermaidText(label), a.to)
		}
	}
	return b.String()
}

// Text describes one intent's pipeline in plain lines.
func (m *Mesh) Text(it *Intent, params map[string]string) string {
	p := m.PlanFor(it, params)
	var b strings.Builder
	fmt.Fprintf(&b, "intent %s  \"%s\"\n", it.ID, p.Template)
	fmt.Fprintf(&b, "  runs: %d by the AI, %d shared, %d replayed without the AI", it.AIRuns, it.Assisted, it.Replays)
	if it.SavedTokens > 0 {
		fmt.Fprintf(&b, "; %d tokens saved", it.SavedTokens)
	}
	b.WriteString("\n")
	show := func(br PlanBranch) string {
		then := br.Then
		if n := m.Nodes[then]; n != nil && n.Name != "" {
			then += " (" + n.Name + ")"
		}
		state := "trusted"
		if !br.Trusted {
			state = fmt.Sprintf("learning %d/%d, the AI does this", br.Seen, max(m.PromoteAfter, 1))
		}
		when := br.When
		if when == "" {
			when = "always"
		}
		line := fmt.Sprintf("%-14s -> %s  [%s]", when, then, state)
		if br.Meaning != "" {
			line += "  (" + short(br.Meaning, 90) + ")"
		}
		return line
	}
	b.WriteString("  START\n")
	for _, br := range p.Start {
		b.WriteString("      " + show(br) + "\n")
	}
	for _, s := range p.Steps {
		fmt.Fprintf(&b, "  %s  $ %s\n", s.Node, short(s.Script, 90))
		for _, br := range s.Branches {
			b.WriteString("      " + show(br) + "\n")
		}
		if len(s.Branches) == 0 {
			b.WriteString("      (no continuation known: the AI takes over)\n")
		}
	}
	return b.String()
}

// Stats summarizes the whole map.
type Stats struct {
	Intents     int   `json:"intents"`
	Nodes       int   `json:"nodes"`
	SharedNodes int   `json:"shared_nodes"` // used by more than one intent
	Edges       int   `json:"edges"`
	Trusted     int   `json:"trusted_edges"`
	AIRuns      int   `json:"ai_runs"`
	Assisted    int   `json:"assisted_runs"`
	Replays     int   `json:"replayed_runs"`
	StepsByMesh int   `json:"steps_by_scriptmesh"` // steps run from the map, without the AI
	StepsByAI   int   `json:"steps_by_ai"`
	SpentTokens int64 `json:"spent_tokens"`
	SavedTokens int64 `json:"saved_tokens"`
}

// Stats counts what the map holds and what it saved.
func (m *Mesh) Stats() Stats {
	s := Stats{Intents: len(m.Intents), Nodes: len(m.Nodes)}
	users := map[string]map[string]bool{}
	for _, it := range m.Intents {
		s.AIRuns += it.AIRuns
		s.Assisted += it.Assisted
		s.Replays += it.Replays
		s.StepsByMesh += it.StepsByMesh
		s.StepsByAI += it.StepsByAI
		s.SpentTokens += it.SpentTokens
		s.SavedTokens += it.SavedTokens
		for _, es := range it.Edges {
			for _, e := range es.To {
				s.Edges++
				if e.Trusted {
					s.Trusted++
				}
				for _, id := range []string{es.From, e.To} {
					if id != Start && id != End {
						if users[id] == nil {
							users[id] = map[string]bool{}
						}
						users[id][it.ID] = true
					}
				}
			}
		}
	}
	for _, u := range users {
		if len(u) > 1 {
			s.SharedNodes++
		}
	}
	return s
}
