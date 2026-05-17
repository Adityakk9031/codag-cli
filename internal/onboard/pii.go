package onboard

import "regexp"

// PII scrubbers — opt-in via FetchOpts.ScrubPII or `codag onboard
// --scrub-pii`. These are deliberately conservative; the goal is to
// reduce surface area, not provide DLP-grade redaction. Anything secret
// enough to require strong scrubbing should not be in production logs
// in the first place.
var (
	reEmail   = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	reIPv4    = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	reHexLong = regexp.MustCompile(`\b[A-Fa-f0-9]{32,}\b`)
	reBearer  = regexp.MustCompile(`(?i)\b(bearer|token|apikey|api_key)[=: ]+[A-Za-z0-9._\-]{16,}`)
)

// Scrub returns line with emails/IPs/long-hex/bearer-style tokens masked.
// Idempotent.
func Scrub(line string) string {
	out := reBearer.ReplaceAllString(line, "$1=<REDACTED>")
	out = reEmail.ReplaceAllString(out, "<EMAIL>")
	out = reIPv4.ReplaceAllString(out, "<IP>")
	out = reHexLong.ReplaceAllString(out, "<HEX>")
	return out
}
