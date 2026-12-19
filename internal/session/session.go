// Package session is how the AI and ScriptMesh share one piece of work.
//
// A run starts with a request. ScriptMesh runs the part of the request its
// map knows (Begin, Continue) and hands the work to the AI where the map
// ends. The AI does that part, through ScriptMesh (Exec) or by itself
// (Record), and ScriptMesh takes over again when the map knows how to go on.
// When the request is done (Finish), the run is added to the map, so the
// part the AI did this time is the part ScriptMesh does next time, once it
// has been seen often enough.
package session

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/snclabs/script-mesh/internal/mesh"
	"github.com/snclabs/script-mesh/internal/runner"
	"github.com/snclabs/script-mesh/internal/store"
)

// Who does the next part of a run.
const (
	StatusDone    = "done"    // ScriptMesh reached the end; nothing is left
	StatusHandoff = "handoff" // the map ends here: the AI continues
	StatusUnknown = "unknown" // the map does not know this request: the AI does it
	StatusBlocked = "blocked" // the next script needs a go-ahead
	StatusActive  = "active"  // the AI is working; the map has no opinion yet
	StatusReady   = "ready"   // after an AI step: the map knows how to go on
)

// Run is a request in progress.
type Run struct {
	ID       string            `json:"id"`
	Request  string            `json:"request"`
	IntentID string            `json:"intent,omitempty"`
	Params   map[string]string `json:"params,omitempty"`
	AliasOf  string            `json:"alias_of,omitempty"`
	Cur      string            `json:"cur"`
	Cond     string            `json:"cond"`
	Steps    []mesh.Step       `json:"steps"`
	Created  time.Time         `json:"created"`
	// NoLearn says why this run must not be added to the map.
	NoLearn string `json:"no_learn,omitempty"`
}

// AbandonedAfter is how long a run nobody finished is kept.
const AbandonedAfter = 7 * 24 * time.Hour

// StepReport is one step as told to the AI.
type StepReport struct {
	Node   string `json:"node"`
	Name   string `json:"name,omitempty"`
	Script string `json:"script"`
	Exit   int    `json:"exit"`
	Cond   string `json:"cond"`
	Output string `json:"output,omitempty"`
	Ms     int64  `json:"ms"`
	By     string `json:"by"` // "scriptmesh" or "ai"
}

// Report is the answer to every call: what ScriptMesh did, where the run
// stands, and who does what next.
type Report struct {
	RunID    string            `json:"run_id,omitempty"`
	Status   string            `json:"status"`
	Intent   string            `json:"intent,omitempty"`
	Template string            `json:"template,omitempty"`
	Params   map[string]string `json:"params,omitempty"`
	Ran      []StepReport      `json:"ran"`  // steps of this call
	Next     string            `json:"next"` // what the caller should do now
	Blocked  string            `json:"blocked_script,omitempty"`
	Learned  *mesh.Learned     `json:"learned,omitempty"`
	Plan     *mesh.Plan        `json:"plan,omitempty"` // the layout of the pipeline, on Begin
}

// Service runs sessions against one store.
type Service struct {
	Store  *store.Store
	Config store.Config
	Runner runner.Runner
	Now    func() time.Time
}

// New builds the service of a store.
func New(st *store.Store) (*Service, error) {
	cfg, err := st.Config()
	if err != nil {
		return nil, err
	}
	return &Service{Store: st, Config: cfg, Now: time.Now,
		Runner: runner.Runner{Shell: cfg.Shell, Dir: cfg.WorkDir, Timeout: time.Duration(cfg.StepTimeoutSeconds) * time.Second}}, nil
}

func newID() string {
	var b [6]byte
	rand.Read(b[:])
	return "r_" + hex.EncodeToString(b[:])
}

func tailOf(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[len(s)-n:]
	for i := 0; i < len(s) && i < 4; i++ {
		if s[i]&0xC0 != 0x80 { // start of a character
			return "…" + s[i:]
		}
	}
	return "…" + s
}

// BeginOptions adjust how a run starts.
type BeginOptions struct {
	// SameAs names an intent the AI recognizes this request as, with the
	// values of its slots. The wording is remembered when the run finishes.
	SameAs           string
	Params           map[string]string
	AllowDestructive bool
}

// Begin starts a run and lets ScriptMesh do as much of it as the map knows.
func (s *Service) Begin(ctx context.Context, request string, o BeginOptions) (*Report, error) {
	if len(mesh.Tokenize(request)) == 0 {
		return nil, errors.New("empty request")
	}
	m, err := s.Store.Load()
	if err != nil {
		return nil, err
	}
	s.Store.PruneRuns(AbandonedAfter)
	run := &Run{ID: newID(), Request: request, Cur: mesh.Start, Created: s.Now()}
	var it *mesh.Intent
	unsafe := false
	if o.SameAs != "" {
		it = m.Intents[o.SameAs]
		if it == nil {
			return nil, fmt.Errorf("no intent %s (see mesh_intents)", o.SameAs)
		}
		for _, tok := range it.Template {
			if tok.Slot == "" {
				continue
			}
			v, ok := o.Params[tok.Slot]
			if !ok || !mesh.SafeValue(v) {
				return nil, fmt.Errorf("intent %s needs a safe value for {%s}", it.ID, tok.Slot)
			}
		}
		run.AliasOf, run.Params = it.ID, o.Params
	} else {
		it, run.Params, unsafe = m.Match(request)
	}
	if it != nil {
		run.IntentID = it.ID
	}
	rep, err := s.advance(ctx, m, run, o.AllowDestructive)
	if err != nil {
		return nil, err
	}
	// Keep answers small: they are tokens for the AI. The layout is added
	// only when the AI has work to do around it; mesh_explain and mesh_graph
	// give the full picture, with a diagram.
	if it != nil && rep.Status != StatusDone {
		rep.Plan = m.PlanFor(it, run.Params)
		rep.Plan.Diagram = ""
	} else if it == nil && len(rep.Ran) == 0 {
		rep.Status = StatusUnknown
		rep.Next = "The map does not know this request. Do it yourself: run each script with mesh_exec (or report what you ran with mesh_record), then call mesh_finish. ScriptMesh will remember the steps."
		if unsafe {
			rep.Next = "A known pipeline fits this request, but a value in it may not be put into a script safely, so it is not replayed. " + rep.Next
		}
	}
	return rep, nil
}

// Continue lets ScriptMesh go on from where the run stands.
func (s *Service) Continue(ctx context.Context, runID string, allowDestructive bool) (*Report, error) {
	run, m, err := s.load(runID)
	if err != nil {
		return nil, err
	}
	return s.advance(ctx, m, run, allowDestructive)
}

func (s *Service) load(runID string) (*Run, *mesh.Mesh, error) {
	run := &Run{}
	if err := s.Store.LoadRun(runID, run); err != nil {
		return nil, nil, err
	}
	m, err := s.Store.Load()
	return run, m, err
}

func (s *Service) report(m *mesh.Mesh, run *Run, status string) *Report {
	rep := &Report{RunID: run.ID, Status: status, Intent: run.IntentID, Params: run.Params, Ran: []StepReport{}}
	if it := m.Intents[run.IntentID]; it != nil {
		rep.Template = mesh.TemplateString(it.Template)
	}
	return rep
}

func stepReport(st mesh.Step, node string) StepReport {
	by := "ai"
	if st.Source == "replay" {
		by = "scriptmesh"
	}
	return StepReport{Node: node, Name: st.Name, Script: st.Script, Exit: st.Exit, Cond: st.Cond, Output: tailOf(st.Output, 4<<10), Ms: st.Ms, By: by}
}

// advance replays trusted steps until the map ends, the pipeline ends, or a
// script needs a go-ahead.
func (s *Service) advance(ctx context.Context, m *mesh.Mesh, run *Run, allowDestructive bool) (*Report, error) {
	rep := s.report(m, run, StatusHandoff)
	it := m.Intents[run.IntentID]
	looped := ""
	for it != nil {
		if len(run.Steps) >= s.Config.MaxSteps {
			rep.Next = fmt.Sprintf("The run reached max_steps (%d). Finish it with mesh_finish (success false if the request is not done).", s.Config.MaxSteps)
			return rep, s.Store.SaveRun(run.ID, run)
		}
		e := it.Next(run.Cur, run.Cond)
		if e == nil {
			break
		}
		if e.To == mesh.End {
			learned, err := s.finish(run, true, 0)
			if err != nil {
				return nil, err
			}
			rep.Status, rep.Learned = StatusDone, learned
			rep.Next = "Nothing: ScriptMesh ran this request to the end."
			trim(rep)
			return rep, nil
		}
		n := m.Nodes[e.To]
		if n == nil {
			break
		}
		script := mesh.Render(n.Script, run.Params)
		if runner.Destructive(script) && !allowDestructive && !s.Config.AllowDestructive {
			rep.Status, rep.Blocked = StatusBlocked, script
			rep.Next = "The next script of the pipeline looks destructive. If the user agrees, call mesh_continue with allow_destructive true; otherwise handle this step yourself or finish the run."
			return rep, s.Store.SaveRun(run.ID, run)
		}
		// A pipeline may loop ("failed, repair, try again"), but one that
		// keeps coming back to the same script is not getting anywhere.
		if times(run, script) >= s.Config.MaxRepeats {
			looped = script
			break
		}
		res := s.Runner.Run(ctx, script)
		out := mesh.Redact(res.Output)
		st := mesh.Step{Script: script, Name: n.Name, Exit: res.Exit, Output: tailOf(out, 4<<10), Ms: res.Ms, Source: "replay",
			Cond: mesh.Classify(n.Checks, res.Exit, out, run.Params)}
		run.Steps = append(run.Steps, st)
		run.Cur, run.Cond = n.ID, st.Cond
		rep.Ran = append(rep.Ran, stepReport(st, n.ID))
		if ctx.Err() != nil {
			break
		}
	}
	trim(rep)
	switch {
	case looped != "":
		rep.Next = fmt.Sprintf("The pipeline came back to %q, which already ran %d times in this run: it looks like a loop that is not getting anywhere, so ScriptMesh stops here. Look at the last outputs and go on yourself with mesh_exec or mesh_record, or call mesh_finish with success false.", looped, s.Config.MaxRepeats)
	case it == nil:
		rep.Next = "Do the request yourself: run each script with mesh_exec (or report what you ran with mesh_record), then call mesh_finish."
	case len(run.Steps) == 0:
		rep.Next = "ScriptMesh has seen this request but not often enough to run it alone. Do it yourself with mesh_exec or mesh_record, then call mesh_finish; the steps are counted."
	default:
		last := run.Steps[len(run.Steps)-1]
		rep.Next = fmt.Sprintf("The map ends after %q, which ended with %s. Continue from here yourself with mesh_exec or mesh_record; call mesh_continue when status says ready, and mesh_finish when the request is done.", last.Script, last.Cond)
	}
	return rep, s.Store.SaveRun(run.ID, run)
}

// times counts how often a script already ran in a run.
func times(run *Run, script string) int {
	n := 0
	for _, st := range run.Steps {
		if st.Script == script {
			n++
		}
	}
	return n
}

// trim shortens the outputs of all but the last step ScriptMesh ran in one
// call: the AI usually needs the final result, not every step's output.
func trim(rep *Report) {
	for i := 0; i < len(rep.Ran)-1; i++ {
		if rep.Ran[i].Exit == 0 {
			rep.Ran[i].Output = tailOf(rep.Ran[i].Output, 600)
		}
	}
}

// after tells, following an AI step, whether the map knows how to go on.
func (s *Service) after(m *mesh.Mesh, run *Run, rep *Report) {
	rep.Status = StatusActive
	rep.Next = "Go on with mesh_exec or mesh_record; call mesh_finish when the request is done."
	it := m.Intents[run.IntentID]
	if it == nil {
		return
	}
	switch e := it.Next(run.Cur, run.Cond); {
	case e == nil:
	case e.To == mesh.End:
		rep.Status = StatusReady
		rep.Next = "The pipeline ends here. Call mesh_finish."
	default:
		rep.Status = StatusReady
		rep.Next = "The map knows the steps from here. Call mesh_continue and ScriptMesh runs them."
	}
}

// add records a step the AI decided, at the run's position.
func (s *Service) add(m *mesh.Mesh, run *Run, st mesh.Step) (string, mesh.Step) {
	script := mesh.Abstract(st.Script, run.Params)
	id := mesh.NodeID(script)
	checks := st.Checks
	if n := m.Nodes[id]; n != nil {
		checks = append(append([]mesh.Check{}, n.Checks...), st.Checks...)
	}
	st.Source = "ai"
	st.Output = mesh.Redact(st.Output)
	if mesh.HasSecret(st.Script) {
		// The map keeps scripts as written. One with a secret in it is not
		// kept, and neither is the run it belongs to.
		run.NoLearn = "a script had what looks like a secret written into it"
		st.Script = mesh.Redact(st.Script)
	}
	st.Cond = mesh.Classify(checks, st.Exit, st.Output, run.Params)
	st.Output = tailOf(st.Output, 4<<10)
	run.Steps = append(run.Steps, st)
	run.Cur, run.Cond = id, st.Cond
	return id, st
}

// Exec runs a script the AI decided and records it as the run's next step.
func (s *Service) Exec(ctx context.Context, runID, script, name string, checks []mesh.Check, allowDestructive bool) (*Report, error) {
	if script == "" {
		return nil, errors.New("empty script")
	}
	run, m, err := s.load(runID)
	if err != nil {
		return nil, err
	}
	rep := s.report(m, run, StatusActive)
	if len(run.Steps) >= s.Config.MaxSteps {
		return nil, fmt.Errorf("the run reached max_steps (%d); finish it with mesh_finish", s.Config.MaxSteps)
	}
	if runner.Destructive(script) && !allowDestructive && !s.Config.AllowDestructive {
		rep.Status, rep.Blocked = StatusBlocked, script
		rep.Next = "This script looks destructive. If the user agrees, call mesh_exec again with allow_destructive true."
		return rep, nil
	}
	res := s.Runner.Run(ctx, script)
	id, st := s.add(m, run, mesh.Step{Script: script, Name: name, Checks: checks, Exit: res.Exit, Output: res.Output, Ms: res.Ms})
	rep.Ran = append(rep.Ran, stepReport(st, id))
	s.after(m, run, rep)
	return rep, s.Store.SaveRun(run.ID, run)
}

// Recorded is a step the AI ran by its own means.
type Recorded struct {
	Script string       `json:"script"`
	Name   string       `json:"name,omitempty"`
	Checks []mesh.Check `json:"checks,omitempty"`
	Exit   int          `json:"exit"`
	Output string       `json:"output,omitempty"`
	Ms     int64        `json:"ms,omitempty"`
}

// Record adds steps the AI ran by itself to the run, in order.
func (s *Service) Record(runID string, steps []Recorded) (*Report, error) {
	run, m, err := s.load(runID)
	if err != nil {
		return nil, err
	}
	rep := s.report(m, run, StatusActive)
	for _, r := range steps {
		if r.Script == "" {
			return nil, errors.New("a recorded step has no script")
		}
		id, st := s.add(m, run, mesh.Step{Script: r.Script, Name: r.Name, Checks: r.Checks, Exit: r.Exit, Output: r.Output, Ms: r.Ms})
		rep.Ran = append(rep.Ran, stepReport(st, id))
	}
	s.after(m, run, rep)
	return rep, s.Store.SaveRun(run.ID, run)
}

func (s *Service) finish(run *Run, success bool, tokens int64) (*mesh.Learned, error) {
	tr := &mesh.Trace{Request: run.Request, IntentID: run.IntentID, Params: run.Params, AliasOf: run.AliasOf,
		Steps: run.Steps, Finished: success && len(run.Steps) > 0 && run.NoLearn == "", Tokens: tokens, At: s.Now()}
	if run.AliasOf != "" {
		tr.IntentID = ""
	}
	var learned *mesh.Learned
	err := s.Store.Update(func(m *mesh.Mesh) error {
		learned = m.Learn(tr)
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.Store.DeleteRun(run.ID)
	return learned, s.Store.AppendTrace(tr)
}

// Finish ends a run. With success, the run is added to the map; tokens is
// what the AI spent on it, when it knows.
func (s *Service) Finish(runID string, success bool, tokens int64) (*Report, error) {
	run, m, err := s.load(runID)
	if err != nil {
		return nil, err
	}
	rep := s.report(m, run, StatusDone)
	learned, err := s.finish(run, success, tokens)
	if err != nil {
		return nil, err
	}
	rep.Learned = learned
	rep.Intent, rep.Template = learned.Intent, learned.Template
	switch {
	case !success:
		rep.Next = "Recorded as not successful: the pipeline was not changed."
	case run.NoLearn != "":
		rep.Next = "Not added to the map: " + run.NoLearn + ", and the map keeps scripts as written. Read the secret from the environment in the script (for example \"$API_TOKEN\") and the steps can be remembered."
	case len(learned.Promoted) > 0:
		rep.Next = fmt.Sprintf("Learned. %d step(s) are now run by ScriptMesh without the AI.", len(learned.Promoted))
	default:
		rep.Next = "Learned. Steps become ScriptMesh's once they were seen often enough (promote_after)."
	}
	return rep, nil
}

// Explain lays out what ScriptMesh would do for a request, without running
// anything.
func (s *Service) Explain(request string) (*mesh.Plan, error) {
	m, err := s.Store.Load()
	if err != nil {
		return nil, err
	}
	it, params, unsafe := m.Match(request)
	if it == nil {
		p := &mesh.Plan{Known: false, Note: "The map does not know this request. The AI does it; ScriptMesh records it."}
		if unsafe {
			p.Note = "A known pipeline fits, but a value in the request may not be put into a script safely, so it is not replayed."
		}
		return p, nil
	}
	return m.PlanFor(it, params), nil
}
