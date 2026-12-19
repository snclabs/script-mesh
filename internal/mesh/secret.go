package mesh

import (
	"regexp"
	"strings"
)

// The map and the log of runs are files that stay on disk and are read by
// the AI again later, so what looks like a secret is kept out of them: it
// is cut from the outputs of steps, and a script that has one written into
// it is not stored at all.

const redacted = "[redacted]"

var (
	secKeyBlock = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?(?:-----END [A-Z ]*PRIVATE KEY-----|\z)`)
	// Tokens with a shape of their own: cloud access keys, source-host
	// tokens, API keys, chat tokens, signed web tokens.
	secToken  = regexp.MustCompile(`\b(?:(?:AKIA|ASIA)[0-9A-Z]{16}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|sk-[A-Za-z0-9_-]{20,}|xox[abprs]-[A-Za-z0-9-]{10,}|eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,})`)
	secBearer = regexp.MustCompile(`(?i)\b(bearer|basic)(\s+)([A-Za-z0-9._~+/=-]{8,})`)
	secURL    = regexp.MustCompile(`(://[^/\s:@]+:)([^/\s@]+)(@)`)
	secAssign = regexp.MustCompile(`(?i)((?:password|passwd|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|credential)[a-z0-9_]*["']?\s*[:=]\s*)("[^"\n]*"|'[^'\n]*'|[^\s"',;&|)]+)`)
)

// looksRandom tells a token from a word: "bearer authentication failed" is
// not a secret, "Bearer 9f8a7c6d5e4b" is.
func looksRandom(v string) bool {
	if len(v) >= 20 {
		return true
	}
	return strings.ContainsAny(v, "0123456789")
}

// reference reports whether a value is taken from somewhere else when the
// script runs (a variable, a command, a slot) rather than written out.
func reference(v string) bool {
	v = strings.TrimLeft(v, `"'`)
	return v == "" || strings.ContainsAny(v[:1], "$<({`")
}

func secrets(s string, script bool, each func(whole, before, value, after string) string) string {
	s = secKeyBlock.ReplaceAllStringFunc(s, func(w string) string { return each(w, "", w, "") })
	s = secToken.ReplaceAllStringFunc(s, func(w string) string { return each(w, "", w, "") })
	s = secBearer.ReplaceAllStringFunc(s, func(w string) string {
		p := secBearer.FindStringSubmatch(w)
		if !looksRandom(p[3]) {
			return w
		}
		return each(w, p[1]+p[2], p[3], "")
	})
	s = secURL.ReplaceAllStringFunc(s, func(w string) string {
		p := secURL.FindStringSubmatch(w)
		if script && reference(p[2]) {
			return w
		}
		return each(w, p[1], p[2], p[3])
	})
	s = secAssign.ReplaceAllStringFunc(s, func(w string) string {
		p := secAssign.FindStringSubmatch(w)
		v := strings.Trim(p[2], `"'`)
		if len(v) < 6 || v == redacted || script && (reference(p[2]) || len(v) < 8) {
			return w
		}
		return each(w, p[1], p[2], "")
	})
	return s
}

// Redact cuts what looks like a secret out of an output: private keys,
// access tokens, passwords in URLs, and values given to names such as
// password, token or api_key.
func Redact(output string) string {
	return secrets(output, false, func(_, before, _, after string) string { return before + redacted + after })
}

// HasSecret reports whether a script has a secret written into it. A
// script that reads one when it runs ("$API_TOKEN", $(cat key)) has none.
func HasSecret(script string) bool {
	found := false
	secrets(script, true, func(whole, _, _, _ string) string { found = true; return whole })
	return found
}
