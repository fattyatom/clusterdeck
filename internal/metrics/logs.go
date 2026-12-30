package metrics

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
)

// LogLimit is how many lines one answer holds at most.
const LogLimit = 500

// Logs is optional: a metrics backend that also keeps the logs of apps.
type Logs interface {
	SearchLogs(ctx context.Context, q LogSearch) (*FoundLogs, error)
}

// LogSearch asks for the lines of some workloads. Level is empty, "warn" or "error".
type LogSearch struct {
	Sources    []LogSource
	Level      string
	Text       string
	Start, End time.Time
}

// LogSource is where lines come from: one pod or some workloads of a Kubernetes
// namespace, all of the namespace when it names none, or a Docker app in one environment, by the OpenTelemetry names for these.
type LogSource struct {
	Namespace string
	Pod       string
	Workloads []string
	Service   string
	Env       string
}

type FoundLine struct {
	Time   time.Time         `json:"time"`
	Level  string            `json:"level"`
	Text   string            `json:"text"`
	Source string            `json:"source"`
	Fields map[string]string `json:"fields"`
}

// FoundLogs has the newest lines first, and the errors and warnings over time.
// More says that there are older lines than those.
type FoundLogs struct {
	Lines  []FoundLine `json:"lines"`
	More   bool        `json:"more"`
	Series []Series    `json:"series"`
}

// Many apps write their level only as text. SigNoz compares without case, and
// lowers the pattern too, so this has nothing where case matters, such as \W.
func levelText(words string) string {
	return `(?:^|[\s\[(|:])(?:` + words + `)(?:$|[\s\]):|,])|(?:level|lvl|severity|levelname)[^a-z0-9]{1,4}(?:` + words + `)`
}

var (
	errorText = levelText("error|err|fatal|panic|critical|crit|severe")
	warnText  = levelText("warn|warning|wrn")
	isError   = regexp.MustCompile("(?i)" + errorText)
	isWarn    = regexp.MustCompile("(?i)" + warnText)
)

var levelFilter = map[string]string{
	"error": "(severity_number >= 17 OR (severity_number = 0 AND body REGEXP " + Quote(errorText) + "))",
	"warn": "((severity_number >= 13 AND severity_number < 17) OR (severity_number = 0 AND body REGEXP " + Quote(warnText) +
		" AND NOT body REGEXP " + Quote(errorText) + "))",
}

// levelOf gives a line the level under which levelFilter finds it.
func levelOf(severity int, text string) string {
	switch {
	case severity >= 17 || severity == 0 && isError.MatchString(text):
		return "error"
	case severity >= 13 || severity == 0 && isWarn.MatchString(text):
		return "warn"
	case severity >= 9:
		return "info"
	case severity >= 1:
		return "debug"
	}
	return ""
}

// Has says that an object of the cluster, such as a pod or a workload, is of
// this source, by the rule that filter uses for lines.
func (l LogSource) Has(namespace, name string) bool {
	if l.Service != "" || l.Namespace != namespace {
		return false
	}
	if l.Pod != "" {
		return name == l.Pod
	}
	return len(l.Workloads) == 0 || slices.ContainsFunc(l.Workloads, func(w string) bool {
		return name == w || strings.HasPrefix(name, w+"-")
	})
}

func (l LogSource) filter() string {
	if l.Service != "" {
		return "(service.name = " + Quote(l.Service) + " AND deployment.environment = " + Quote(l.Env) + ")"
	}
	if l.Pod != "" {
		return "(k8s.namespace.name = " + Quote(l.Namespace) + " AND k8s.pod.name = " + Quote(l.Pod) + ")"
	}
	if len(l.Workloads) == 0 {
		return "k8s.namespace.name = " + Quote(l.Namespace)
	}
	names := make([]string, len(l.Workloads))
	for i, w := range l.Workloads {
		names[i] = regexp.QuoteMeta(w)
	}
	return "(k8s.namespace.name = " + Quote(l.Namespace) + " AND k8s.pod.name REGEXP " + Quote("^(?:"+strings.Join(names, "|")+")-") + ")"
}

func (s *SigNoz) SearchLogs(ctx context.Context, q LogSearch) (*FoundLogs, error) {
	if len(q.Sources) == 0 {
		return &FoundLogs{Lines: []FoundLine{}, Series: []Series{}}, nil
	}
	sources := make([]string, len(q.Sources))
	for i, l := range q.Sources {
		sources[i] = l.filter()
	}
	filter := "(" + strings.Join(sources, " OR ") + ")"
	if q.Text != "" {
		filter += " AND body CONTAINS " + Quote(q.Text)
	}
	out := &FoundLogs{}
	var err error
	if out.Series, err = s.troubleOverTime(ctx, filter, q.Start, q.End); err != nil {
		return nil, err
	}
	if q.Level != "" {
		filter += " AND " + levelFilter[q.Level]
	}
	out.Lines, err = s.logLines(ctx, filter, q.Start, q.End)
	out.More = len(out.Lines) == LogLimit
	return out, err
}

func (s *SigNoz) logLines(ctx context.Context, filter string, start, end time.Time) ([]FoundLine, error) {
	raw, err := s.queryRange(ctx, "raw", start, end, map[string]any{
		"name": "A", "signal": "logs", "limit": LogLimit,
		"filter": map[string]any{"expression": filter},
		"order":  []any{map[string]any{"key": map[string]any{"name": "timestamp"}, "direction": "desc"}},
	})
	if err != nil {
		return nil, err
	}
	var r struct {
		Results []struct {
			Rows []struct {
				Timestamp time.Time `json:"timestamp"`
				Data      struct {
					Body       string            `json:"body"`
					Severity   int               `json:"severity_number"`
					Resource   map[string]string `json:"resources_string"`
					Attributes map[string]string `json:"attributes_string"`
				} `json:"data"`
			} `json:"rows"`
		} `json:"results"`
	}
	if err := signozData(raw, &r); err != nil {
		return nil, err
	}
	lines := []FoundLine{}
	for _, res := range r.Results {
		for _, row := range res.Rows {
			d := row.Data
			d.Body = strings.TrimRight(d.Body, "\r\n")
			fields := map[string]string{}
			maps.Copy(fields, d.Resource)
			maps.Copy(fields, d.Attributes)
			maps.Copy(fields, jsonFields(d.Body))
			lines = append(lines, FoundLine{
				Time: row.Timestamp, Level: levelOf(d.Severity, d.Body), Text: d.Body, Fields: fields,
				Source: cmp.Or(d.Resource["k8s.pod.name"], d.Resource["container.name"], d.Resource["service.name"]),
			})
		}
	}
	return lines, nil
}

// jsonFields reads the fields of a line that is a JSON object.
func jsonFields(text string) map[string]string {
	var object map[string]json.RawMessage
	if json.Unmarshal([]byte(text), &object) != nil {
		return nil
	}
	fields := map[string]string{}
	for k, raw := range object {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			s = string(raw)
		}
		fields[k] = s
	}
	return fields
}

// troubleOverTime counts errors and warnings. A step without any has no answer,
// and is a zero here so that a graph does not draw a line across it.
func (s *SigNoz) troubleOverTime(ctx context.Context, filter string, start, end time.Time) ([]Series, error) {
	step := StepFor(end.Sub(start))
	spec := func(name string) map[string]any {
		q := logCount(filter + " AND " + levelFilter[name])
		q["name"], q["stepInterval"] = name, int(step.Seconds())
		return q
	}
	raw, err := s.queryRange(ctx, "time_series", start, end, spec("error"), spec("warn"))
	if err != nil {
		return nil, err
	}
	var r signozSeries
	if err := signozData(raw, &r); err != nil {
		return nil, err
	}
	counts := map[string]map[int64]float64{"error": {}, "warn": {}}
	for _, res := range r.Results {
		for _, agg := range res.Aggregations {
			for _, series := range agg.Series {
				for _, v := range series.Values {
					counts[res.QueryName][v.Timestamp] = v.Value
				}
			}
		}
	}
	errs, warns := Series{Label: "Errors"}, Series{Label: "Warnings"}
	for t := start.Truncate(step); t.Before(end); t = t.Add(step) {
		at := t.UnixMilli()
		errs.Points = append(errs.Points, Point{T: at, V: counts["error"][at]})
		warns.Points = append(warns.Points, Point{T: at, V: counts["warn"][at]})
	}
	return []Series{errs, warns}, nil
}
