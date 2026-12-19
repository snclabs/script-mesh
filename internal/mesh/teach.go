package mesh

import (
	"errors"
	"fmt"
	"regexp"
	"time"
)

// TaughtStep is one script the AI stores directly.
type TaughtStep struct {
	Script string  `json:"script"`
	Name   string  `json:"name,omitempty"`
	Checks []Check `json:"checks,omitempty"`
}

var slotTok = regexp.MustCompile(`^\{([A-Za-z][A-Za-z0-9_]{0,31})\}$`)

// templateOf reads a request the AI wrote as a template: a token such as
// {service} is a slot, used in scripts as {{service}}.
func templateOf(request string) []Tok {
	toks := Tokenize(request)
	out := make([]Tok, len(toks))
	for i, t := range toks {
		if m := slotTok.FindStringSubmatch(t); m != nil {
			out[i] = Tok{Slot: m[1]}
		} else {
			out[i] = Tok{Text: t}
		}
	}
	return out
}

func (m *Mesh) chain(it *Intent, from, cond string, steps []TaughtStep, then string, trust bool, now time.Time) (ids []string, err error) {
	for _, s := range steps {
		if s.Script == "" {
			return nil, errors.New("a step has no script")
		}
		if HasSecret(s.Script) {
			return nil, fmt.Errorf("the script %q has what looks like a secret written into it; it would be kept in the map as written. Read it from the environment instead (for example \"$API_TOKEN\")", short(Redact(s.Script), 60))
		}
		for _, c := range s.Checks {
			if _, err := regexp.Compile(c.Pattern); err != nil {
				return nil, fmt.Errorf("check %q: %v", c.Label, err)
			}
		}
	}
	add := func(from, cond, to string) {
		e, _ := m.bump(it, from, cond, to, now)
		if trust {
			e.Seen = max(e.Seen, max(m.PromoteAfter, 1))
			e.Trusted = true
		}
	}
	for _, s := range steps {
		n := m.ensureNode(s.Script, s.Name, s.Checks, now)
		ids = append(ids, n.ID)
		add(from, cond, n.ID)
		from, cond = n.ID, "exit:0"
	}
	if then != "" {
		add(from, cond, then)
	}
	return ids, nil
}

// Teach stores a pipeline the AI states outright: for this request, these
// scripts in this order, each continuing when the one before succeeded.
// With trust, ScriptMesh runs it by itself from the next request on;
// without, it counts as one sighting. The request may be a template:
// "deploy {service} to {env}" with scripts using {{service}} and {{env}}.
func (m *Mesh) Teach(request string, steps []TaughtStep, trust bool, now time.Time) (*Intent, []string, error) {
	tmpl := templateOf(request)
	if len(tmpl) == 0 {
		return nil, nil, errors.New("empty request")
	}
	if len(steps) == 0 {
		return nil, nil, errors.New("no steps")
	}
	id := intentID(tmpl)
	it := m.Intents[id]
	if it == nil {
		it = &Intent{ID: id, Template: tmpl, Example: request, Edges: map[string]*EdgeSet{}, Created: now}
		m.Intents[id] = it
	}
	ids, err := m.chain(it, Start, "", steps, End, trust, now)
	if err != nil {
		if len(it.Edges) == 0 {
			delete(m.Intents, id)
		}
		return nil, nil, err
	}
	return it, ids, nil
}

// Extend stores scripts that follow a node of an intent under a condition:
// "after this step ends this way, these scripts come next". The chain ends
// at then: a node id to rejoin the pipeline, END, or "" to hand the rest to
// the AI. The condition is "exit:0", a check label ("exit:1:conflict"), a
// failure signature as reported for a step ("exit:1:~3fa2c1"), or an exit
// code alone ("exit:1") for every other failure with that code.
func (m *Mesh) Extend(intentID, after, when string, steps []TaughtStep, then string, trust bool, now time.Time) ([]string, error) {
	it := m.Intents[intentID]
	if it == nil {
		return nil, fmt.Errorf("no intent %s", intentID)
	}
	if after != Start && m.Nodes[after] == nil {
		return nil, fmt.Errorf("no node %s", after)
	}
	if then != "" && then != End && m.Nodes[then] == nil {
		return nil, fmt.Errorf("no node %s to continue at", then)
	}
	if when == "" && after != Start {
		when = "exit:0"
	}
	if len(steps) == 0 && then == "" {
		return nil, errors.New("nothing to add")
	}
	ids, err := m.chain(it, after, when, steps, then, trust, now)
	if err != nil {
		return nil, err
	}
	// A failure stored by its exit code alone stands for every failure with
	// that code that has no branch of its own.
	if plainFailure.MatchString(when) && when != "exit:0" {
		if es := it.Edges[edgeKey(after, when)]; es != nil {
			es.CatchAll = true
		}
	}
	return ids, nil
}

var plainFailure = regexp.MustCompile(`^exit:-?[0-9]+$`)
