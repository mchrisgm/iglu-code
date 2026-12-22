package agentapi

import "regexp"

// Masked stands in for a secret value in logs and arguments.
const Masked = "[masked]"

// tokenShapes are tokens that give themselves away: they are masked whole.
var tokenShapes = []*regexp.Regexp{
	regexp.MustCompile(`eyJ[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]+`),       // JWT
	regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`),                                 // AWS access key ID
	regexp.MustCompile(`\b(?:gh[oprsu]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})`), // GitHub
	regexp.MustCompile(`\biglu_(?:at|rt|dc)_[A-Za-z0-9_-]+`),                            // the iglu command's own
}

// keyedSecrets keep their key and lose their value: password=…, pwd=… in
// connection strings, a URL's user:password@ and an Authorization header.
var keyedSecrets = []*regexp.Regexp{
	regexp.MustCompile(`(?i)((?:password|passwd|pwd)\s*=\s*)("[^"]*"|'[^']*'|[^;\s&]+)()`),
	regexp.MustCompile(`([a-z][a-z0-9+.-]*://[^:/@\s]+:)([^@/\s]+)(@)`),
	regexp.MustCompile(`(?i)(\b(?:bearer|basic)\s+)([A-Za-z0-9._~+/=-]{12,})()`),
}

// argumentSecrets are the command-audit redaction rules (spec §12.13):
// password=, token= and --password style arguments keep their name and lose
// their value.
// shortcut: built in, not yet admin-editable; the setting comes with command auditing (§12.13, P2).
var argumentSecrets = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(--?(?:password|passwd|pwd|token|secret|api[-_]?key|access[-_]?key)(?:=|\s+))(\S+)()`),
	regexp.MustCompile(`(?i)(\b(?:[a-z0-9]+[-_])*(?:password|passwd|pwd|token|secret|api[-_]?key|access[-_]?key)\s*[=:]\s*)("[^"]*"|'[^']*'|[^\s,;&"']+)()`),
}

// MaskLog masks what a line of a log should not hold: known token shapes,
// and passwords in connection strings and addresses.
func MaskLog(s string) string { return keyed(shapes(s), keyedSecrets) }

// MaskArguments masks a command's arguments: what MaskLog does, and the
// values of options and variables with a secret's name.
func MaskArguments(s string) string { return keyed(MaskLog(s), argumentSecrets) }

func shapes(s string) string {
	for _, p := range tokenShapes {
		s = p.ReplaceAllString(s, Masked)
	}
	return s
}

func keyed(s string, rules []*regexp.Regexp) string {
	for _, p := range rules {
		s = p.ReplaceAllString(s, "${1}"+Masked+"${3}")
	}
	return s
}
