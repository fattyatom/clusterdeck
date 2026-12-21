package doco

import "regexp"

const masked = "***"

const secretName = `(?:password|passwd|passphrase|pwd|secret|token|credential|api[_-]?key|access[_-]?key|private[_-]?key|encryption[_-]?key)`

// A value is quoted, quoted inside JSON that was itself quoted, or runs to the
// next space.
const secretValue = `(?:\\"(?:[^"\\]|\\[^"])*\\"|"(?:[^"\\]|\\.)*"|'[^']*'|[^\s"'\\]\S*)`

var masks = []struct {
	find *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(?:-----END [A-Z ]*PRIVATE KEY-----|$)`), masked},
	{regexp.MustCompile(`(://)[^\s/"']+@`), "${1}" + masked + "@"},
	{regexp.MustCompile(`(?i)(authorization(?:\\?["'])?\s*[:=]\s*)[^\r\n]+`), "${1}" + masked},
	{regexp.MustCompile(`(?i)(--[\w-]*` + secretName + `[\w-]*\s+)` + secretValue), "${1}" + masked},
	{regexp.MustCompile(`(?i)(` + secretName + `[\w-]*(?:\\?["'])?\s*[:=]\s*)` + secretValue), "${1}" + masked},
	{regexp.MustCompile(`(?i)\b(bearer\s+)[\w.~+/=-]{8,}`), "${1}" + masked},
	{regexp.MustCompile(`\b(?:gh[a-z]_[A-Za-z0-9]{20,}|github_pat_\w{20,}|glpat-[\w-]{20,}|(?:AKIA|ASIA)[A-Z0-9]{16}|eyJ[\w-]+\.[\w-]+\.[\w-]*)`), masked},
}

// mask hides secrets in text doco-cd wrote. It knows secrets by the name next to
// them or by their format, and hides too much rather than too little; a bare
// value with neither passes.
func mask(text string) string {
	for _, m := range masks {
		text = m.find.ReplaceAllString(text, m.with)
	}
	return text
}
