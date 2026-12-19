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

func (it *Intent) branches(from string) []PlanBranch {
	var out []PlanBranch
	for _, es := range it.Edges {
		if es.From != from {
			continue
		}
		for _, e := range es.To {
			out = append(out, PlanBranch{When: es.Cond, Then: e.To, Seen: e.Seen, Trusted: e.Trusted})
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
	p.Start = it.branches(Start)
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
		p.Steps = append(p.Steps, PlanStep{Node: id, Name: n.Name, Script: Render(n.Script, params), Runs: n.Runs, Branches: it.branches(id)})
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
	return strings.NewReplacer(`"`, "'", "[", "(", "]", ")", "{", "(", "}", ")", "|", "/", "<", "‹", ">", "›").Replace(s)
}

// Mermaid draws one intent's pipeline (or, with a nil intent, the whole
// map) as a Mermaid flowchart. Trusted edges are solid, edges still being
// learned are dotted.
func (m *Mesh) Mermaid(only *Intent, params map[string]string) string {
	var b strings.Builder
	b.WriteString("flowchart TD\n")
	intents := m.sortedIntents()
	if only != nil {
		intents = []*Intent{only}
	}
	drawn := map[string]bool{}
	node := func(id string) {
		if drawn[id] || id == End {
			return
		}
		drawn[id] = true
		if n := m.Nodes[id]; n != nil {
			label := n.Name
			if label == "" {
				label = short(Render(n.Script, params), 44)
			}
			fmt.Fprintf(&b, "  %s[\"%s\"]\n", id, mermaidText(label))
		}
	}
	for _, it := range intents {
		start := "S_" + it.ID
		end := "E_" + it.ID
		fmt.Fprintf(&b, "  %s([\"%s\"])\n", start, mermaidText(short(TemplateString(it.Template), 50)))
		hasEnd := false
		keys := make([]string, 0, len(it.Edges))
		for k := range it.Edges {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			es := it.Edges[k]
			from := es.From
			if from == Start {
				from = start
			} else {
				node(from)
			}
			for _, e := range es.To {
				to := e.To
				if to == End {
					to, hasEnd = end, true
				} else {
					node(to)
				}
				arrow, label := "-->", strings.TrimPrefix(es.Cond, "exit:0")
				if es.Cond == "exit:0" {
					label = "ok"
				}
				if !e.Trusted {
					arrow = "-.->"
					label = strings.TrimSpace(label + " learning " + fmt.Sprint(e.Seen) + "/" + fmt.Sprint(max(m.PromoteAfter, 1)))
				}
				if label == "" {
					fmt.Fprintf(&b, "  %s %s %s\n", from, arrow, to)
				} else {
					fmt.Fprintf(&b, "  %s %s|\"%s\"| %s\n", from, arrow, mermaidText(label), to)
				}
			}
		}
		if hasEnd {
			fmt.Fprintf(&b, "  %s([\"done\"])\n", end)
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
		return fmt.Sprintf("%-14s -> %s  [%s]", when, then, state)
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
