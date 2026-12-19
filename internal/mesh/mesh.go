// Package mesh is the pipeline map: what ScriptMesh has learned about which
// scripts an AI runs for which request, and in which order under which
// conditions.
//
//   - A Node is one script (a step). The same script used by several
//     pipelines is one node, which is what makes the map a mesh.
//   - An Intent is a kind of request: a token template such as
//     "deploy {p1} to {p2}", with its own conditional edges through the
//     nodes, from START to END.
//   - An edge says "after this node ended with this condition (exit code and
//     optional output label), this node came next". Every edge counts how
//     often it was seen; it is trusted, and replayed without the AI, once it
//     was seen often enough.
//
// The map only grows from finished runs, and a template with slots is only
// created when two runs prove it: same steps, differing exactly by the words
// that differ in the two requests.
package mesh

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
)

// Pseudo-nodes every pipeline starts from and ends at.
const (
	Start = "START"
	End   = "END"
)

// FormatVersion is the version of the stored map.
const FormatVersion = 1

// Tok is one token of an intent template: fixed text or a named slot.
type Tok struct {
	Text string `json:"text,omitempty"`
	Slot string `json:"slot,omitempty"`
}

// Check labels a step's output so that one exit code can branch two ways.
type Check struct {
	Label   string `json:"label"`
	Pattern string `json:"pattern"`
}

// Node is one script step.
type Node struct {
	ID     string  `json:"id"`
	Script string  `json:"script"`
	Name   string  `json:"name,omitempty"`
	Checks []Check `json:"checks,omitempty"`
	// Signals keeps, for each failure signature seen at this node, the
	// normalized error line it stands for, so a branch can be read.
	Signals  map[string]string `json:"signals,omitempty"`
	Runs     int               `json:"runs"`
	Failures int               `json:"failures"`
	TotalMs  int64             `json:"total_ms"`
	Created  time.Time         `json:"created"`
	LastRun  time.Time         `json:"last_run"`
}

// Edge is one observed continuation.
type Edge struct {
	To       string    `json:"to"`
	Seen     int       `json:"seen"`
	Trusted  bool      `json:"trusted"`
	LastSeen time.Time `json:"last_seen"`
}

// EdgeSet holds the continuations seen after one node ended one way.
type EdgeSet struct {
	From string  `json:"from"`
	Cond string  `json:"cond"`
	To   []*Edge `json:"to"`
	// CatchAll marks a branch the AI stored for an exit code whatever the
	// error message: it is used when no branch fits the message exactly.
	CatchAll bool `json:"catch_all,omitempty"`
}

// Intent is one kind of request and its pipeline.
type Intent struct {
	ID       string              `json:"id"`
	Template []Tok               `json:"template"`
	Example  string              `json:"example"`
	Edges    map[string]*EdgeSet `json:"edges"`

	AIRuns      int       `json:"ai_runs"`       // runs planned entirely by the AI
	Assisted    int       `json:"assisted"`      // runs partly replayed, partly planned
	Replays     int       `json:"replays"`       // runs replayed without the AI
	StepsByMesh int       `json:"steps_by_mesh"` // steps ScriptMesh ran from the map
	StepsByAI   int       `json:"steps_by_ai"`   // steps the AI decided
	AITokens    int64     `json:"ai_tokens"`     // tokens spent by the AI runs
	SpentTokens int64     `json:"spent_tokens"`  // tokens spent by all runs
	SavedTokens int64     `json:"saved_tokens"`  // against the average AI run
	Created     time.Time `json:"created"`
	LastUsed    time.Time `json:"last_used"`
}

// Alias maps a request text that was proven or declared equal to an intent.
type Alias struct {
	Intent string            `json:"intent"`
	Params map[string]string `json:"params,omitempty"`
}

// Mesh is the whole map.
type Mesh struct {
	Version int                `json:"version"`
	Nodes   map[string]*Node   `json:"nodes"`
	Intents map[string]*Intent `json:"intents"`
	Aliases map[string]Alias   `json:"aliases"`

	// PromoteAfter is how often an edge must be seen before it is replayed
	// without the AI. Not stored: it comes from the configuration.
	PromoteAfter int `json:"-"`
}

// New returns an empty map.
func New() *Mesh {
	return &Mesh{Version: FormatVersion, Nodes: map[string]*Node{}, Intents: map[string]*Intent{}, Aliases: map[string]Alias{}, PromoteAfter: 2}
}

// ---- requests ---------------------------------------------------------------

// Tokenize splits a request into tokens: on white space, keeping a
// double-quoted phrase as one token, and without the sentence punctuation
// at the very end.
func Tokenize(request string) []string {
	var out []string
	var cur strings.Builder
	quoted := false
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for _, r := range strings.TrimSpace(request) {
		switch {
		case r == '"':
			quoted = !quoted
		case unicode.IsSpace(r) && !quoted:
			flush()
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	if n := len(out); n > 0 {
		out[n-1] = strings.TrimRight(out[n-1], ".!?。！？")
		if out[n-1] == "" {
			out = out[:n-1]
		}
	}
	return out
}

func fold(s string) string { return strings.ToLower(s) }

// Key is the normalized form of a request, used for aliases.
func Key(request string) string {
	toks := Tokenize(request)
	for i := range toks {
		toks[i] = fold(toks[i])
	}
	return strings.Join(toks, " ")
}

// TemplateString shows a template: "deploy {p1} to {p2}".
func TemplateString(t []Tok) string {
	parts := make([]string, len(t))
	for i, tok := range t {
		if tok.Slot != "" {
			parts[i] = "{" + tok.Slot + "}"
		} else {
			parts[i] = tok.Text
		}
	}
	return strings.Join(parts, " ")
}

func intentID(t []Tok) string {
	parts := make([]string, len(t))
	for i, tok := range t {
		if tok.Slot != "" {
			parts[i] = "{}"
		} else {
			parts[i] = fold(tok.Text)
		}
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return "i_" + hex.EncodeToString(sum[:5])
}

// NodeID is the identity of a script template.
func NodeID(script string) string {
	sum := sha256.Sum256([]byte(script))
	return "n_" + hex.EncodeToString(sum[:5])
}

var safeValue = regexp.MustCompile(`^[\pL\pN_.:/@=+,-]{1,200}$`)

// SafeValue reports whether a slot value may be put into a script: letters,
// digits and a few separators only, not starting like an option, and with
// no ".." that could climb out of a directory. A request with any other
// value is not replayed.
func SafeValue(v string) bool {
	return safeValue.MatchString(v) && !strings.HasPrefix(v, "-") && !strings.Contains(v, "..")
}

// slots returns how many slots a template has.
func slots(t []Tok) int {
	n := 0
	for _, tok := range t {
		if tok.Slot != "" {
			n++
		}
	}
	return n
}

// match fits tokens to a template and returns the slot values.
func match(t []Tok, toks []string) (map[string]string, bool) {
	if len(t) != len(toks) {
		return nil, false
	}
	params := map[string]string{}
	for i, tok := range t {
		switch {
		case tok.Slot != "":
			if prev, ok := params[tok.Slot]; ok && prev != toks[i] {
				return nil, false
			}
			params[tok.Slot] = toks[i]
		case fold(tok.Text) != fold(toks[i]):
			return nil, false
		}
	}
	return params, true
}

// Match finds the intent of a request: by alias, else the template that
// fits with the fewest slots. unsafe is true when a template fits but a
// slot value may not be put into a script.
func (m *Mesh) Match(request string) (in *Intent, params map[string]string, unsafe bool) {
	if a, ok := m.Aliases[Key(request)]; ok {
		if it := m.Intents[a.Intent]; it != nil {
			return it, copyParams(a.Params), false
		}
	}
	toks := Tokenize(request)
	for _, it := range m.sortedIntents() {
		p, ok := match(it.Template, toks)
		if !ok {
			continue
		}
		bad := false
		for _, v := range p {
			if !SafeValue(v) {
				bad = true
			}
		}
		if bad {
			unsafe = true
			continue
		}
		if in == nil || slots(it.Template) < slots(in.Template) ||
			slots(it.Template) == slots(in.Template) && it.LastUsed.After(in.LastUsed) {
			in, params = it, p
		}
	}
	return in, params, unsafe && in == nil
}

func copyParams(p map[string]string) map[string]string {
	out := make(map[string]string, len(p))
	for k, v := range p {
		out[k] = v
	}
	return out
}

func (m *Mesh) sortedIntents() []*Intent {
	out := make([]*Intent, 0, len(m.Intents))
	for _, it := range m.Intents {
		out = append(out, it)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// ---- scripts and slots --------------------------------------------------------

func wordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' }

// replaceToken replaces old with new wherever old stands as a whole word.
func replaceToken(s, old, new string) (string, bool) {
	if old == "" {
		return s, false
	}
	var b strings.Builder
	changed := false
	for i := 0; i < len(s); {
		j := strings.Index(s[i:], old)
		if j < 0 {
			b.WriteString(s[i:])
			break
		}
		j += i
		end := j + len(old)
		before, after := rune(' '), rune(' ')
		if j > 0 {
			before = lastRune(s[:j])
		}
		if end < len(s) {
			after = firstRune(s[end:])
		}
		b.WriteString(s[i:j])
		if wordRune(before) || wordRune(after) {
			b.WriteString(old)
		} else {
			b.WriteString(new)
			changed = true
		}
		i = end
	}
	return b.String(), changed
}

func firstRune(s string) rune {
	for _, r := range s {
		return r
	}
	return ' '
}

func lastRune(s string) rune {
	r := []rune(s)
	if len(r) == 0 {
		return ' '
	}
	return r[len(r)-1]
}

// Render fills a script template's {{slots}} with values.
func Render(script string, params map[string]string) string {
	for k, v := range params {
		script = strings.ReplaceAll(script, "{{"+k+"}}", v)
	}
	return script
}

// Abstract is the reverse of Render: slot values in a concrete script become
// {{slots}}, longest value first.
func Abstract(script string, params map[string]string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if len(params[keys[i]]) != len(params[keys[j]]) {
			return len(params[keys[i]]) > len(params[keys[j]])
		}
		return keys[i] < keys[j]
	})
	for _, k := range keys {
		script, _ = replaceToken(script, params[k], "{{"+k+"}}")
	}
	return script
}

// ---- conditions and edges -------------------------------------------------------

var (
	sigAnsi   = regexp.MustCompile("\x1b\\[[0-9;?]*[A-Za-z]")
	sigQuoted = regexp.MustCompile("'[^']*'|\"[^\"]*\"|`[^`]*`")
	sigPath   = regexp.MustCompile(`[^\s:,;()=]*[/\\][^\s:,;()=]*`)
	sigFile   = regexp.MustCompile(`\b[\w-]+\.[a-z][a-z0-9]{0,4}\b`)
	sigHex    = regexp.MustCompile(`\b[0-9a-f]{7,}\b`)
	sigNumber = regexp.MustCompile(`[0-9]+`)
)

// Signature reduces an error output to what tells one failure from
// another: its last three lines, without the parts that change from run to
// run (quoted names become Q, paths and file names P, numbers and ids N,
// and the values of the request's slots V, so that "api is not healthy" and
// "web is not healthy" are one failure of "deploy {p1}"). Two runs that
// fail for the same reason get the same signature; a different reason gets
// a different one.
func Signature(output string, params map[string]string) string {
	values := make([]string, 0, len(params))
	for _, v := range params {
		if v != "" {
			values = append(values, strings.ToLower(v))
		}
	}
	sort.Slice(values, func(i, j int) bool {
		if len(values[i]) != len(values[j]) {
			return len(values[i]) > len(values[j])
		}
		return values[i] < values[j]
	})
	lines := strings.Split(sigAnsi.ReplaceAllString(output, ""), "\n")
	var last []string
	for i := len(lines) - 1; i >= 0 && len(last) < 3; i-- {
		l := strings.ToLower(strings.TrimSpace(lines[i]))
		if l == "" {
			continue
		}
		for _, v := range values {
			l, _ = replaceToken(l, v, "V")
		}
		l = sigQuoted.ReplaceAllString(l, "Q")
		l = sigPath.ReplaceAllString(l, "P")
		l = sigFile.ReplaceAllString(l, "P")
		l = sigHex.ReplaceAllString(l, "N")
		l = sigNumber.ReplaceAllString(l, "N")
		last = append([]string{strings.Join(strings.Fields(l), " ")}, last...)
	}
	sig := strings.Join(last, " | ")
	if r := []rune(sig); len(r) > 240 {
		sig = string(r[len(r)-240:])
	}
	return sig
}

func sigTag(sig string) string {
	sum := sha256.Sum256([]byte(sig))
	return "~" + hex.EncodeToString(sum[:3])
}

// Classify names how a step ended. A success is "exit:0". A failure is told
// apart by more than its exit code, because one code covers many reasons:
// "exit:1:conflict" when one of the node's checks matches the output, else
// "exit:1:~3fa2c1" from the signature of the error message, else "exit:1"
// when there was no output.
func Classify(checks []Check, exit int, output string, params map[string]string) string {
	cond := fmt.Sprintf("exit:%d", exit)
	for _, c := range checks {
		if re, err := regexp.Compile(c.Pattern); err == nil && re.MatchString(output) {
			return cond + ":" + c.Label
		}
	}
	if exit != 0 {
		if sig := Signature(output, params); sig != "" {
			return cond + ":" + sigTag(sig)
		}
	}
	return cond
}

// generic is the condition without its failure signature: "exit:1:~3fa2c1"
// -> "exit:1". Other conditions have none.
func generic(cond string) (string, bool) {
	if i := strings.Index(cond, ":~"); i > 0 {
		return cond[:i], true
	}
	return "", false
}

func edgeKey(from, cond string) string { return from + "|" + cond }

// Next returns the trusted continuation after node from ended with cond, or
// nil when the map does not know one. When several are trusted, the one
// seen most often (then most recently) is taken.
func (it *Intent) Next(from, cond string) *Edge {
	if e := trusted(it.Edges[edgeKey(from, cond)]); e != nil {
		return e
	}
	// No trusted branch for this exact error message: a branch the AI
	// stored for the exit code as a whole applies.
	if g, ok := generic(cond); ok {
		if es := it.Edges[edgeKey(from, g)]; es != nil && es.CatchAll {
			return trusted(es)
		}
	}
	return nil
}

func trusted(es *EdgeSet) *Edge {
	if es == nil {
		return nil
	}
	var best *Edge
	for _, e := range es.To {
		if !e.Trusted {
			continue
		}
		if best == nil || e.Seen > best.Seen || e.Seen == best.Seen && e.LastSeen.After(best.LastSeen) {
			best = e
		}
	}
	return best
}

// Candidate returns the most seen continuation, trusted or not.
func (it *Intent) Candidate(from, cond string) *Edge {
	es := it.Edges[edgeKey(from, cond)]
	if es == nil {
		return nil
	}
	var best *Edge
	for _, e := range es.To {
		if best == nil || e.Seen > best.Seen {
			best = e
		}
	}
	return best
}

func (m *Mesh) bump(it *Intent, from, cond, to string, now time.Time) (e *Edge, promoted bool) {
	k := edgeKey(from, cond)
	es := it.Edges[k]
	if es == nil {
		es = &EdgeSet{From: from, Cond: cond}
		it.Edges[k] = es
	}
	for _, x := range es.To {
		if x.To == to {
			e = x
		}
	}
	if e == nil {
		e = &Edge{To: to}
		es.To = append(es.To, e)
	}
	e.Seen++
	e.LastSeen = now
	if !e.Trusted && e.Seen >= max(m.PromoteAfter, 1) {
		e.Trusted, promoted = true, true
	}
	return e, promoted
}

// AvgAITokens is what one AI-planned run of this intent costs on average.
func (it *Intent) AvgAITokens() int64 {
	if it.AIRuns == 0 {
		return 0
	}
	return it.AITokens / int64(it.AIRuns)
}

// Forget removes an intent and the nodes only it used.
func (m *Mesh) Forget(id string) bool {
	if _, ok := m.Intents[id]; !ok {
		return false
	}
	delete(m.Intents, id)
	for k, a := range m.Aliases {
		if a.Intent == id {
			delete(m.Aliases, k)
		}
	}
	m.prune()
	return true
}

// prune drops nodes no intent refers to.
func (m *Mesh) prune() {
	used := map[string]bool{}
	for _, it := range m.Intents {
		for _, es := range it.Edges {
			used[es.From] = true
			for _, e := range es.To {
				used[e.To] = true
			}
		}
	}
	for id := range m.Nodes {
		if !used[id] {
			delete(m.Nodes, id)
		}
	}
}
