package mesh

import (
	"fmt"
	"time"
)

// Step is one executed script of a run.
type Step struct {
	Script string  `json:"script"`           // as executed
	Name   string  `json:"name,omitempty"`   // short label, from the planner
	Checks []Check `json:"checks,omitempty"` // output labels, from the planner
	Exit   int     `json:"exit"`
	Output string  `json:"output,omitempty"` // tail of the output
	Ms     int64   `json:"ms"`
	Source string  `json:"source"` // "replay" (ScriptMesh ran it from the map) or "ai" (the AI decided it)
	Cond   string  `json:"cond"`   // how it ended (Classify)
}

// Trace is one run: a request and the steps that were executed for it.
type Trace struct {
	Request  string            `json:"request"`
	IntentID string            `json:"intent,omitempty"` // matched before the run
	Params   map[string]string `json:"params,omitempty"`
	AliasOf  string            `json:"alias_of,omitempty"` // the AI said: same as this intent
	Steps    []Step            `json:"steps"`
	Finished bool              `json:"finished"` // reached the end successfully
	Tokens   int64             `json:"tokens"`   // tokens the AI spent on this run, when it reports them
	At       time.Time         `json:"at"`
}

// Mode says who did the work of a run: "replay" (ScriptMesh alone), "ai"
// (the AI alone) or "assisted" (shared).
func (t *Trace) Mode() string {
	replayed, planned := 0, 0
	for _, s := range t.Steps {
		if s.Source == "replay" {
			replayed++
		} else {
			planned++
		}
	}
	switch {
	case planned == 0 && replayed > 0:
		return "replay"
	case replayed == 0:
		return "ai"
	}
	return "assisted"
}

// Learned reports what a run added to the map.
type Learned struct {
	Intent      string   `json:"intent"`
	Template    string   `json:"template"`
	NewIntent   bool     `json:"new_intent,omitempty"`
	Generalized string   `json:"generalized,omitempty"` // a template was proven from this template
	AliasAdded  bool     `json:"alias_added,omitempty"`
	NewNodes    []string `json:"new_nodes,omitempty"`
	Promoted    []string `json:"promoted,omitempty"` // edges now replayed without the AI
	Mode        string   `json:"mode"`
	Saved       int64    `json:"saved_tokens"`
}

// sibling is an intent whose template differs from a request in a few words.
type sibling struct {
	it   *Intent
	diff []int // token positions that differ
}

// MaxDiff is how many words may differ for two requests to be compared as
// the same kind of request.
const MaxDiff = 3

func (m *Mesh) siblings(toks []string) []sibling {
	var out []sibling
	for _, it := range m.sortedIntents() {
		if len(it.Template) != len(toks) {
			continue
		}
		var diff []int
		for i, tok := range it.Template {
			if tok.Slot == "" && fold(tok.Text) != fold(toks[i]) {
				diff = append(diff, i)
			}
		}
		if len(diff) >= 1 && len(diff) <= MaxDiff && len(diff) < len(toks) {
			out = append(out, sibling{it, diff})
		}
	}
	// Fewest differences first.
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && len(out[j].diff) < len(out[j-1].diff); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// proves checks whether a finished run of another request followed the
// sibling's trusted pipeline step by step, with scripts that are the
// sibling's scripts after replacing the differing words. It returns
// "template" when every differing word shows in the scripts (the words are
// parameters), "alias" when none does (the wording differs, the work does
// not), and "" when the run proves neither.
func (m *Mesh) proves(sb sibling, toks []string, tr *Trace) string {
	it := sb.it
	// The same word at two differing positions could stand for two
	// different values: that proves nothing.
	seenOld := map[string]bool{}
	for _, pos := range sb.diff {
		w := fold(it.Template[pos].Text)
		if seenOld[w] {
			return ""
		}
		seenOld[w] = true
	}
	params := map[string]string{}
	for i, tok := range it.Template {
		if tok.Slot != "" {
			params[tok.Slot] = toks[i]
		}
	}
	used := make([]bool, len(sb.diff))
	cur, cond := Start, ""
	for _, s := range tr.Steps {
		e := it.Next(cur, cond)
		if e == nil || e.To == End {
			return ""
		}
		n := m.Nodes[e.To]
		if n == nil {
			return ""
		}
		want := Render(n.Script, params)
		for k, pos := range sb.diff {
			var ch bool
			want, ch = replaceToken(want, it.Template[pos].Text, toks[pos])
			used[k] = used[k] || ch
		}
		if want != s.Script {
			return ""
		}
		cur, cond = n.ID, Classify(n.Checks, s.Exit, s.Output, tr.Params)
	}
	if e := it.Next(cur, cond); e == nil || e.To != End {
		return ""
	}
	all, none := true, true
	for _, u := range used {
		all, none = all && u, none && !u
	}
	switch {
	case all:
		return "template"
	case none:
		return "alias"
	}
	return ""
}

// generalize turns the differing words of an intent's template into slots,
// in the template and in every script of its pipeline.
func (m *Mesh) generalize(sb sibling, now time.Time) *Intent {
	it := sb.it
	n := slots(it.Template)
	olds := map[string]string{} // old word -> slot
	for _, pos := range sb.diff {
		n++
		slot := fmt.Sprintf("p%d", n)
		olds[it.Template[pos].Text] = slot
		it.Template[pos] = Tok{Slot: slot}
	}
	remap := map[string]string{}
	for _, es := range it.Edges {
		for _, id := range append([]string{es.From}, edgeTargets(es)...) {
			old := m.Nodes[id]
			if old == nil || remap[id] != "" {
				continue
			}
			script := old.Script
			for word, slot := range olds {
				script, _ = replaceToken(script, word, "{{"+slot+"}}")
			}
			if script == old.Script {
				continue
			}
			nn := m.ensureNode(script, old.Name, old.Checks, now)
			nn.Runs, nn.Failures, nn.TotalMs, nn.LastRun = nn.Runs+old.Runs, nn.Failures+old.Failures, nn.TotalMs+old.TotalMs, old.LastRun
			remap[id] = nn.ID
		}
	}
	to := func(id string) string {
		if r := remap[id]; r != "" {
			return r
		}
		return id
	}
	edges := map[string]*EdgeSet{}
	for _, es := range it.Edges {
		es.From = to(es.From)
		for _, e := range es.To {
			e.To = to(e.To)
		}
		edges[edgeKey(es.From, es.Cond)] = es
	}
	it.Edges = edges
	oldID := it.ID
	delete(m.Intents, oldID)
	it.ID = intentID(it.Template)
	m.Intents[it.ID] = it
	// Requests that pointed at the old intent keep working, with the old
	// words as the values of the new slots.
	for k, a := range m.Aliases {
		if a.Intent == oldID {
			if a.Params == nil {
				a.Params = map[string]string{}
			}
			for word, slot := range olds {
				a.Params[slot] = word
			}
			a.Intent = it.ID
			m.Aliases[k] = a
		}
	}
	m.prune()
	return it
}

func edgeTargets(es *EdgeSet) []string {
	out := make([]string, len(es.To))
	for i, e := range es.To {
		out[i] = e.To
	}
	return out
}

func (m *Mesh) ensureNode(script, name string, checks []Check, now time.Time) *Node {
	id := NodeID(script)
	n := m.Nodes[id]
	if n == nil {
		n = &Node{ID: id, Script: script, Created: now}
		m.Nodes[id] = n
	}
	if n.Name == "" {
		n.Name = name
	}
	for _, c := range checks {
		have := false
		for _, x := range n.Checks {
			have = have || x.Label == c.Label
		}
		if !have && c.Label != "" && c.Pattern != "" {
			n.Checks = append(n.Checks, c)
		}
	}
	return n
}

// Learn adds a run to the map. Only finished runs change the pipeline; any
// run updates the token accounts of its intent.
func (m *Mesh) Learn(tr *Trace) *Learned {
	now := tr.At
	if now.IsZero() {
		now = time.Now()
	}
	out := &Learned{Mode: tr.Mode()}
	toks := Tokenize(tr.Request)
	if len(toks) == 0 {
		return out
	}
	var it *Intent
	params := copyParams(tr.Params)
	switch {
	case tr.IntentID != "" && m.Intents[tr.IntentID] != nil:
		it = m.Intents[tr.IntentID]
	case tr.AliasOf != "" && m.Intents[tr.AliasOf] != nil:
		it = m.Intents[tr.AliasOf]
		if tr.Finished {
			m.Aliases[Key(tr.Request)] = Alias{Intent: it.ID, Params: copyParams(params)}
			out.AliasAdded = true
		}
	}
	if it == nil && tr.Finished {
		// Does this run prove that a known request and this one are the
		// same kind of request?
		for _, sb := range m.siblings(toks) {
			switch m.proves(sb, toks, tr) {
			case "template":
				out.Generalized = TemplateString(sb.it.Template)
				it = m.generalize(sb, now)
				params, _ = match(it.Template, toks)
			case "alias":
				it = sb.it
				params, _ = match(it.Template, toks)
				// The fixed words differ, so the slots are read by position.
				params = map[string]string{}
				for i, tok := range it.Template {
					if tok.Slot != "" {
						params[tok.Slot] = toks[i]
					}
				}
				m.Aliases[Key(tr.Request)] = Alias{Intent: it.ID, Params: copyParams(params)}
				out.AliasAdded = true
			}
			if it != nil {
				break
			}
		}
	}
	if it == nil {
		if !tr.Finished {
			return out // nothing to attach an unfinished first run to
		}
		tmpl := make([]Tok, len(toks))
		for i, t := range toks {
			tmpl[i] = Tok{Text: t}
		}
		id := intentID(tmpl)
		it = m.Intents[id]
		if it == nil {
			it = &Intent{ID: id, Template: tmpl, Example: tr.Request, Edges: map[string]*EdgeSet{}, Created: now}
			m.Intents[id] = it
			out.NewIntent = true
		}
		params = map[string]string{}
	}
	out.Intent, out.Template = it.ID, TemplateString(it.Template)

	// Who did how many steps, and the token accounts.
	for _, s := range tr.Steps {
		if s.Source == "replay" {
			it.StepsByMesh++
		} else {
			it.StepsByAI++
		}
	}
	baseline := it.AvgAITokens()
	it.LastUsed = now
	it.SpentTokens += tr.Tokens
	switch out.Mode {
	case "ai":
		if tr.Finished {
			it.AIRuns++
			it.AITokens += tr.Tokens
		}
	case "replay", "assisted":
		if out.Mode == "replay" {
			it.Replays++
		} else {
			it.Assisted++
		}
		if tr.Finished && baseline > tr.Tokens {
			out.Saved = baseline - tr.Tokens
			it.SavedTokens += out.Saved
		}
	}
	if !tr.Finished {
		return out
	}

	// The pipeline: one edge per step, and one to END.
	cur, cond := Start, ""
	for _, s := range tr.Steps {
		script := Abstract(s.Script, params)
		isNew := m.Nodes[NodeID(script)] == nil
		n := m.ensureNode(script, s.Name, s.Checks, now)
		if isNew {
			out.NewNodes = append(out.NewNodes, n.ID)
		}
		n.Runs++
		if s.Exit != 0 {
			n.Failures++
		}
		n.TotalMs += s.Ms
		n.LastRun = now
		if _, promoted := m.bump(it, cur, cond, n.ID, now); promoted {
			out.Promoted = append(out.Promoted, edgeLabel(cur, cond, n.ID))
		}
		cur, cond = n.ID, s.Cond
		if cond == "" {
			cond = Classify(n.Checks, s.Exit, s.Output, params)
		}
		if _, isSig := generic(cond); isSig {
			if n.Signals == nil {
				n.Signals = map[string]string{}
			}
			if sig := Signature(s.Output, params); sig != "" {
				n.Signals[cond] = sig
			}
		}
	}
	if _, promoted := m.bump(it, cur, cond, End, now); promoted {
		out.Promoted = append(out.Promoted, edgeLabel(cur, cond, End))
	}
	m.forgetStale(it, now)
	return out
}

// StaleAfter is how long a continuation seen too rarely to be trusted is
// kept. Scripts that differ on every run (an id from an earlier output, a
// date) would otherwise pile up as steps nobody will run again.
const StaleAfter = 30 * 24 * time.Hour

func (m *Mesh) forgetStale(it *Intent, now time.Time) {
	changed := false
	for k, es := range it.Edges {
		kept := es.To[:0]
		for _, e := range es.To {
			if e.Trusted || now.Sub(e.LastSeen) < StaleAfter {
				kept = append(kept, e)
			} else {
				changed = true
			}
		}
		es.To = kept
		if len(es.To) == 0 {
			delete(it.Edges, k)
		}
	}
	if changed {
		m.prune()
	}
}

func edgeLabel(from, cond, to string) string {
	if cond == "" {
		return from + " -> " + to
	}
	return from + " [" + cond + "] -> " + to
}
