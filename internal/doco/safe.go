package doco

import "regexp"

// doco-cd's messages quote whatever failed, which can be a password or an
// internal address, and no filter recognises every secret. So its text never
// leaves this package: known messages are rebuilt from fixed words plus service
// names and exit codes, and everything else becomes unknownReason.
const (
	unknownReason = "see doco-cd's log for the error"
	badSchedule   = "doco-cd rejected the job's labels or schedule"
)

var reasons = []struct {
	find *regexp.Regexp
	text string
}{
	{regexp.MustCompile(`service "([A-Za-z0-9._-]+)" didn't complete successfully: exit (\d+)`), "service $1 did not complete: exit $2"},
	{regexp.MustCompile(`\bcontainer ([A-Za-z0-9._-]+(?:/[A-Za-z0-9._-]+)?) exited with status (\d+)`), "container $1 exited with status $2"},
	{regexp.MustCompile(`\bcontainer ([A-Za-z0-9._-]+) is unhealthy`), "container $1 is unhealthy"},
	{regexp.MustCompile(`failed to pull images`), "an image could not be pulled"},
	{regexp.MustCompile(`exceeded timeout of`), "timed out"},
	{regexp.MustCompile(`^deployment retry suppressed`), "waiting to retry a failed deployment"},
	{regexp.MustCompile(`deferred by sync window`), "waiting for a sync window"},
	{regexp.MustCompile(`^deployment paused`), "deployment paused"},
	{selfUpdate, "doco-cd was updating itself"},
}

// selfUpdate matches the whole message: doco-cd adds other text only when
// something failed too.
var selfUpdate = regexp.MustCompile(`^self-update handover in progress$`)

func reason(status, message string) string {
	if status != "failed" && status != "skipped" {
		return ""
	}
	for _, r := range reasons {
		if m := r.find.FindStringSubmatchIndex(message); m != nil {
			return string(r.find.ExpandString(nil, r.text, message, m))
		}
	}
	return unknownReason
}

var (
	namePattern     = regexp.MustCompile(`^(?:scheduled:)?[A-Za-z0-9._-]+(?:/[A-Za-z0-9._-]+)*$`)
	stackPattern    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)
	revisionPattern = regexp.MustCompile(`^(?:sha256:)?[0-9a-f]{7,64}$`)
)

// name keeps a repository, branch or target name and drops anything else, such
// as a clone URL with a token in it.
func name(s string) string { return keep(namePattern, s) }

func keep(pattern *regexp.Regexp, s string) string {
	if !pattern.MatchString(s) {
		return ""
	}
	return s
}
