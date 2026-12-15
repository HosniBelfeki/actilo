// Package redact removes secrets (API keys, tokens, private keys, card
// numbers) from text before it is written to traces, logs, or events.
//
// The rules are intentionally conservative: they target well-known secret
// shapes so ordinary prose is left untouched.
package redact

import (
	"regexp"
	"strings"
)

// Placeholder replaces each detected secret.
const Placeholder = "[REDACTED]"

type rule struct {
	kind string
	re   *regexp.Regexp
}

var rules = []rule{
	{"private_key", regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----`)},
	{"anthropic_key", regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_\-]{16,}`)},
	{"openai_key", regexp.MustCompile(`\bsk-(?:proj-|svcacct-)?[A-Za-z0-9_\-]{20,}`)},
	{"stripe_key", regexp.MustCompile(`\b(?:sk|rk)_(?:live|test)_[A-Za-z0-9]{16,}`)},
	{"google_api_key", regexp.MustCompile(`\bAIza[0-9A-Za-z_\-]{35}\b`)},
	{"aws_access_key", regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`)},
	{"github_token", regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{40,})`)},
	{"slack_token", regexp.MustCompile(`\bxox[abposr]-[A-Za-z0-9\-]{10,}`)},
	{"vercel_gateway_key", regexp.MustCompile(`\bvck_[A-Za-z0-9]{20,}`)},
	{"openrouter_key", regexp.MustCompile(`\bsk-or-v1-[A-Za-z0-9]{32,}`)},
	{"jwt", regexp.MustCompile(`\beyJ[A-Za-z0-9_\-]{8,}\.eyJ[A-Za-z0-9_\-]{8,}\.[A-Za-z0-9_\-]{8,}`)},
	{"bearer", regexp.MustCompile(`(?i)\b(bearer|authorization:)\s+[A-Za-z0-9._\-+/=]{16,}`)},
	{"url_credentials", regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.\-]*://)[^\s/:@]+:[^\s/@]+@`)},
}

// cardRe finds 13 to 19 digit groups, optionally split by spaces or dashes.
var cardRe = regexp.MustCompile(`\b(?:\d[ \-]?){12,18}\d\b`)

// Finding describes one detected secret without exposing its value.
type Finding struct {
	Kind  string `json:"kind"`
	Start int    `json:"start"`
	End   int    `json:"end"`
}

// String returns s with every detected secret replaced by Placeholder.
func String(s string) string {
	if s == "" {
		return s
	}
	for _, r := range rules {
		switch r.kind {
		case "bearer":
			s = r.re.ReplaceAllString(s, "${1} "+Placeholder)
		case "url_credentials":
			s = r.re.ReplaceAllString(s, "${1}"+Placeholder+"@")
		default:
			s = r.re.ReplaceAllString(s, Placeholder)
		}
	}
	return cardRe.ReplaceAllStringFunc(s, func(m string) string {
		if luhnValid(m) {
			return Placeholder
		}
		return m
	})
}

// Find reports the secrets detected in s, in rule order.
func Find(s string) []Finding {
	var out []Finding
	for _, r := range rules {
		for _, loc := range r.re.FindAllStringIndex(s, -1) {
			out = append(out, Finding{Kind: r.kind, Start: loc[0], End: loc[1]})
		}
	}
	for _, loc := range cardRe.FindAllStringIndex(s, -1) {
		if luhnValid(s[loc[0]:loc[1]]) {
			out = append(out, Finding{Kind: "payment_card", Start: loc[0], End: loc[1]})
		}
	}
	return out
}

// Contains reports whether s holds at least one detected secret.
func Contains(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range rules {
		if r.re.MatchString(s) {
			return true
		}
	}
	for _, m := range cardRe.FindAllString(s, -1) {
		if luhnValid(m) {
			return true
		}
	}
	return false
}

// Map returns a copy of m with every string value redacted. Nested maps and
// string slices are handled; other values are copied as is.
func Map(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = value(v)
	}
	return out
}

func value(v any) any {
	switch t := v.(type) {
	case string:
		return String(t)
	case map[string]any:
		return Map(t)
	case []string:
		cp := make([]string, len(t))
		for i, s := range t {
			cp[i] = String(s)
		}
		return cp
	default:
		return v
	}
}

func luhnValid(s string) bool {
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
	if len(digits) < 13 || len(digits) > 19 {
		return false
	}
	sum := 0
	double := false
	for i := len(digits) - 1; i >= 0; i-- {
		d := int(digits[i] - '0')
		if double {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
		double = !double
	}
	return sum%10 == 0
}
