package metrics

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

var logsNow = time.UnixMilli(1797889800000).UTC()

// logBackend answers the graph and the lines, and keeps the filter of each query.
func logBackend(t *testing.T, graph, lines string) (*SigNoz, map[string]string) {
	t.Helper()
	filters := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var q struct {
			RequestType    string
			CompositeQuery struct {
				Queries []struct {
					Spec struct {
						Name, Signal string
						Filter       struct{ Expression string }
					}
				}
			}
		}
		if err := json.Unmarshal(body, &q); err != nil {
			t.Error(err)
		}
		for _, query := range q.CompositeQuery.Queries {
			if query.Spec.Signal != "logs" {
				t.Errorf("signal = %q", query.Spec.Signal)
			}
			filters[query.Spec.Name] = query.Spec.Filter.Expression
		}
		if q.RequestType == "raw" {
			io.WriteString(w, lines)
			return
		}
		io.WriteString(w, graph)
	}))
	t.Cleanup(srv.Close)
	return &SigNoz{URL: srv.URL}, filters
}

const (
	noGraph = `{"status":"success","data":{"data":{"results":[{"queryName":"error","aggregations":null},{"queryName":"warn","aggregations":null}]}}}`
	noLines = `{"status":"success","data":{"data":{"results":[{"queryName":"A","rows":null}]}}}`
)

func TestSearchLogsReadsLinesWithTheirFields(t *testing.T) {
	s, _ := logBackend(t, noGraph, `{"status":"success","data":{"data":{"results":[{"queryName":"A","rows":[
		{"timestamp":"2026-12-24T10:00:02.5Z","data":{"body":"{\"level\":\"error\",\"msg\":\"no\",\"status\":503}\n","severity_number":0,"resources_string":{"k8s.pod.name":"web-1"},"attributes_string":{"stream":"stderr"}}},
		{"timestamp":"2026-12-24T10:00:01Z","data":{"body":"started","severity_number":9,"resources_string":{"container.name":"blog","service.name":"blog-service"}}}]}]}}}`)
	got, err := s.SearchLogs(context.Background(), LogSearch{Sources: []LogSource{{Service: "blog", Env: "testing"}}, Start: logsNow.Add(-time.Hour), End: logsNow})
	if err != nil || len(got.Lines) != 2 || got.More {
		t.Fatalf("logs = %+v (%v)", got, err)
	}
	pod, docker := got.Lines[0], got.Lines[1]
	if pod.Level != "error" || pod.Source != "web-1" || pod.Text != `{"level":"error","msg":"no","status":503}` || pod.Time.Nanosecond() != 5e8 {
		t.Errorf("pod's line = %+v", pod)
	}
	for name, want := range map[string]string{"stream": "stderr", "k8s.pod.name": "web-1", "msg": "no", "status": "503"} {
		if pod.Fields[name] != want {
			t.Errorf("field %s = %q, want %q", name, pod.Fields[name], want)
		}
	}
	if docker.Level != "info" || docker.Source != "blog" || len(docker.Fields) != 2 {
		t.Errorf("Docker line = %+v", docker)
	}
}

func TestSearchLogsAsksForTheAppOnly(t *testing.T) {
	s, filters := logBackend(t, noGraph, noLines)
	got, err := s.SearchLogs(context.Background(), LogSearch{
		Sources: []LogSource{{Namespace: "shop", Workloads: []string{"web", "db.main"}}, {Service: "blog", Env: "testing"}},
		Level:   "error", Text: "it's", Start: logsNow.Add(-time.Hour), End: logsNow,
	})
	if err != nil || got.Lines == nil {
		t.Fatalf("logs = %+v (%v), want an empty list", got, err)
	}
	app := `((k8s.namespace.name = 'shop' AND k8s.pod.name REGEXP '^(?:web|db\\.main)-') OR (service.name = 'blog' AND deployment.environment = 'testing')) AND body CONTAINS 'it\'s'`
	for _, name := range []string{"A", "error"} {
		if want := app + " AND " + levelFilter["error"]; filters[name] != want {
			t.Errorf("%s asked for\n%s\nwant\n%s", name, filters[name], want)
		}
	}
	if want := app + " AND " + levelFilter["warn"]; filters["warn"] != want {
		t.Errorf("the graph shows warnings whatever the level: %s", filters["warn"])
	}
}

func TestSearchLogsOfNothingAsksNothing(t *testing.T) {
	s := &SigNoz{URL: "http://127.0.0.1:1"}
	if got, err := s.SearchLogs(context.Background(), LogSearch{}); err != nil || len(got.Lines) != 0 {
		t.Errorf("logs = %+v (%v): without sources a query would be about every app", got, err)
	}
}

func TestSearchLogsCountsAStepWithoutTroubleAsZero(t *testing.T) {
	at := logsNow.Add(-2 * time.Minute).Truncate(time.Minute).UnixMilli()
	raw, _ := json.Marshal(at)
	s, _ := logBackend(t, `{"status":"success","data":{"data":{"results":[{"queryName":"error","aggregations":[{"series":[{"values":[{"timestamp":`+string(raw)+`,"value":4}]}]}]}]}}}`, noLines)
	got, err := s.SearchLogs(context.Background(), LogSearch{Sources: []LogSource{{Service: "blog", Env: "testing"}}, Start: logsNow.Add(-4 * time.Minute), End: logsNow})
	if err != nil || len(got.Series) != 2 || got.Series[0].Label != "Errors" || got.Series[1].Label != "Warnings" {
		t.Fatalf("series = %+v (%v)", got, err)
	}
	total := 0.0
	for _, p := range got.Series[0].Points {
		if total += p.V; p.V != 0 && p.T != at {
			t.Errorf("point = %+v", p)
		}
	}
	if len(got.Series[0].Points) != 4 || total != 4 || len(got.Series[1].Points) != 4 {
		t.Errorf("series = %+v, want a point each minute", got.Series)
	}
}

func TestSearchLogsSaysWhenThereAreMore(t *testing.T) {
	row := `{"timestamp":"2026-12-24T10:00:02Z","data":{"body":"x"}}`
	s, _ := logBackend(t, noGraph, `{"status":"success","data":{"data":{"results":[{"rows":[`+row+strings.Repeat(","+row, LogLimit-1)+`]}]}}}`)
	if got, err := s.SearchLogs(context.Background(), LogSearch{Sources: []LogSource{{Service: "blog"}}, Start: logsNow.Add(-time.Hour), End: logsNow}); err != nil || !got.More {
		t.Errorf("more = %v (%v)", got.More, err)
	}
}

func TestSearchLogsFailsOnAnAnswerItCannotRead(t *testing.T) {
	for _, answers := range [][2]string{{"nonsense", noLines}, {noGraph, "nonsense"}, {`{"status":"error"}`, noLines}, {noGraph, `{"status":"error"}`}} {
		s, _ := logBackend(t, answers[0], answers[1])
		if _, err := s.SearchLogs(context.Background(), LogSearch{Sources: []LogSource{{Service: "blog"}}, Start: logsNow.Add(-time.Hour), End: logsNow}); err == nil {
			t.Errorf("no error for %q", answers)
		}
	}
}

func TestLevelOf(t *testing.T) {
	for _, c := range []struct {
		severity int
		text     string
		want     string
	}{
		{17, "fine", "error"}, {21, "fine", "error"}, {13, "error", "warn"}, {9, "error", "info"}, {9, "WARN slow", "info"}, {5, "error", "debug"},
		{0, "ERR no route", "error"}, {0, "poll error (HTTP 503)", "error"}, {0, `{"level":"fatal"}`, "error"}, {0, `level=error msg=x`, "error"},
		{0, "[WARN] slow", "warn"}, {0, `{"severity": "Warning"}`, "warn"}, {0, "WARN after an ERROR ", "error"},
		{0, "terror errors", ""}, {0, "started", ""},
	} {
		if got := levelOf(c.severity, c.text); got != c.want {
			t.Errorf("levelOf(%d, %q) = %q, want %q", c.severity, c.text, got, c.want)
		}
	}
}

func TestLogSourceHasTheObjectsWhoseLinesItFinds(t *testing.T) {
	some, all := LogSource{Namespace: "shop", Workloads: []string{"web"}}, LogSource{Namespace: "shop"}
	for _, c := range []struct {
		source          LogSource
		namespace, name string
		want            bool
	}{
		{some, "shop", "web", true},
		{some, "shop", "web-1", true},
		{some, "shop", "website-1", false},
		{some, "other", "web-1", false},
		{all, "shop", "website-1", true},
		{all, "other", "web-1", false},
		{LogSource{Namespace: "shop", Pod: "web-1"}, "shop", "web-1", true},
		{LogSource{Namespace: "shop", Pod: "web-1"}, "shop", "web-10", false},
		{LogSource{Namespace: "shop", Pod: "web-1"}, "other", "web-1", false},
		{LogSource{Service: "blog", Env: "testing"}, "", "blog", false},
	} {
		if got := c.source.Has(c.namespace, c.name); got != c.want {
			t.Errorf("%+v has %s/%s = %v", c.source, c.namespace, c.name, got)
		}
	}
}
