package metrics

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"
)

const (
	podA = "11111111-2222-3333-4444-555555555555"
	podB = "66666666-7777-8888-9999-000000000000"
)

var healthStart = time.UnixMilli(1797889800000).UTC()

type capturedQuery struct {
	Start          int64  `json:"start"`
	End            int64  `json:"end"`
	RequestType    string `json:"requestType"`
	CompositeQuery struct {
		Queries []struct {
			Spec struct {
				Name         string `json:"name"`
				Signal       string `json:"signal"`
				StepInterval int    `json:"stepInterval"`
				Aggregations []struct {
					Expression       string `json:"expression"`
					MetricName       string `json:"metricName"`
					TimeAggregation  string `json:"timeAggregation"`
					SpaceAggregation string `json:"spaceAggregation"`
				} `json:"aggregations"`
				Filter struct {
					Expression string `json:"expression"`
				} `json:"filter"`
				GroupBy []struct {
					Name string `json:"name"`
				} `json:"groupBy"`
			} `json:"spec"`
		} `json:"queries"`
	} `json:"compositeQuery"`
}

func healthBackend(t *testing.T, status int, answer string) (*SigNoz, *capturedQuery) {
	t.Helper()
	got := &capturedQuery{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v5/query_range" || r.Header.Get("SIGNOZ-API-KEY") != "key" || r.Header.Get("CF-Access-Client-Id") != "id" {
			t.Errorf("request %s headers=%v", r.URL.Path, r.Header)
		}
		if err := json.NewDecoder(r.Body).Decode(got); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.WriteHeader(status)
		w.Write([]byte(answer))
	}))
	t.Cleanup(srv.Close)
	return &SigNoz{URL: srv.URL, APIKey: "key", Filter: "k8s.cluster.name = 'home'", Headers: map[string]string{"CF-Access-Client-Id": "id"}}, got
}

func scalar(rows string) string {
	return `{"status":"success","data":{"type":"scalar","meta":{"stepIntervals":{"A":60}},"data":{"results":[{"queryName":"A","columns":[],"data":` + rows + `}]}}}`
}

func TestCountLogsAsksForTheGivenFilterAndWindowOnly(t *testing.T) {
	s, got := healthBackend(t, 200, scalar(`[[108]]`))
	n, err := s.CountLogs(context.Background(), "service.name = 'app'", healthStart, healthStart.Add(15*time.Minute))
	if err != nil || n != 108 {
		t.Fatalf("CountLogs = %d, %v, want 108", n, err)
	}
	if got.RequestType != "scalar" || got.Start != healthStart.UnixMilli() || got.End != healthStart.Add(15*time.Minute).UnixMilli() {
		t.Fatalf("request = %+v", got)
	}
	spec := got.CompositeQuery.Queries[0].Spec
	if spec.Signal != "logs" || spec.Aggregations[0].Expression != "count()" {
		t.Fatalf("spec = %+v", spec)
	}
	if spec.Filter.Expression != "service.name = 'app'" {
		t.Fatalf("filter = %q: the panels' cluster filter must not hide apps outside the cluster", spec.Filter.Expression)
	}
}

func TestCountLogsReadsZeroOnlyFromAnExplicitZero(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		answer string
		want   int64
		fails  bool
	}{
		{"explicit zero", 200, scalar(`[[0]]`), 0, false},
		{"no rows", 200, scalar(`[]`), 0, true},
		{"null rows", 200, scalar(`null`), 0, true},
		{"no results", 200, `{"status":"success","data":{"data":{"results":[]}}}`, 0, true},
		{"cell is not a number", 200, scalar(`[["n/a"]]`), 0, true},
		{"empty row", 200, scalar(`[[]]`), 0, true},
		{"error status in a 200", 200, `{"status":"error"}`, 0, true},
		{"not json", 200, `<html>login</html>`, 0, true},
		{"unauthorised", 401, `{}`, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := healthBackend(t, tc.status, tc.answer)
			n, err := s.CountLogs(context.Background(), "x", healthStart, healthStart.Add(time.Minute))
			if tc.fails != errors.Is(err, ErrNoAnswer) || n != tc.want {
				t.Fatalf("CountLogs = %d, %v, want %d, no answer = %v", n, err, tc.want, tc.fails)
			}
		})
	}
}

func TestCountLogsReportsAnUnreachableBackendAsNoAnswer(t *testing.T) {
	s := &SigNoz{URL: "http://127.0.0.1:1", APIKey: "key"}
	if _, err := s.CountLogs(context.Background(), "x", healthStart, healthStart); !errors.Is(err, ErrNoAnswer) {
		t.Fatalf("err = %v, want ErrNoAnswer", err)
	}
}

func TestCountLogsByPodGroupsByPodAndDropsLinesWithoutOne(t *testing.T) {
	s, got := healthBackend(t, 200, scalar(`[["`+podA+`",3],[null,9],["",2],["`+podB+`",1]]`))
	pods, err := s.CountLogsByPod(context.Background(), "x", healthStart, healthStart.Add(time.Minute))
	if want := map[string]int64{podA: 3, podB: 1}; err != nil || !reflect.DeepEqual(pods, want) {
		t.Fatalf("CountLogsByPod = %v, %v, want %v", pods, err, want)
	}
	if g := got.CompositeQuery.Queries[0].Spec.GroupBy; len(g) != 1 || g[0].Name != "k8s.pod.uid" {
		t.Fatalf("groupBy = %+v", g)
	}
}

func TestCountLogsByPodWithNoMatchesIsEmptyNotAnError(t *testing.T) {
	s, _ := healthBackend(t, 200, scalar(`[]`))
	pods, err := s.CountLogsByPod(context.Background(), "x", healthStart, healthStart.Add(time.Minute))
	if err != nil || len(pods) != 0 {
		t.Fatalf("CountLogsByPod = %v, %v, want none", pods, err)
	}
}

func TestCountLogsByPodFailsOnAnUnreadableAnswer(t *testing.T) {
	for name, answer := range map[string]string{
		"bad count": scalar(`[["` + podA + `","n/a"]]`), "short row": scalar(`[["` + podA + `"]]`), "error": `{"status":"error"}`,
	} {
		s, _ := healthBackend(t, 200, answer)
		if _, err := s.CountLogsByPod(context.Background(), "x", healthStart, healthStart); !errors.Is(err, ErrNoAnswer) {
			t.Errorf("%s: err = %v, want ErrNoAnswer", name, err)
		}
	}
}

func monitorAnswer(step int, lows, highs string) string {
	series := func(name, v string) string {
		if v == "" {
			return `{"queryName":"` + name + `","aggregations":null}`
		}
		return `{"queryName":"` + name + `","aggregations":[{"index":0,"series":[{"values":` + v + `}]}]}`
	}
	b, _ := json.Marshal(step)
	return `{"status":"success","data":{"meta":{"stepIntervals":{"A":` + string(b) + `,"B":` + string(b) + `}},"data":{"results":[` + series("A", lows) + `,` + series("B", highs) + `]}}}`
}

func TestMonitorStepsAsksForTheLowestAndHighestStatusPerStep(t *testing.T) {
	s, got := healthBackend(t, 200, monitorAnswer(60, `[{"timestamp":1797889800000,"value":1}]`, `[{"timestamp":1797889800000,"value":1}]`))
	if _, err := s.MonitorSteps(context.Background(), `it's-a\test`, "testing", healthStart, healthStart.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got.RequestType != "time_series" || len(got.CompositeQuery.Queries) != 4 {
		t.Fatalf("request = %+v", got)
	}
	for i, agg := range []string{"min", "max"} {
		spec := got.CompositeQuery.Queries[i].Spec
		a := spec.Aggregations[0]
		if a.MetricName != "monitor_status" || a.TimeAggregation != agg || a.SpaceAggregation != agg || spec.StepInterval != 60 {
			t.Errorf("query %d = %+v, want %s of monitor_status", i, spec, agg)
		}
		if want := `monitor_name = 'it\'s-a\\test'`; spec.Filter.Expression != want {
			t.Errorf("filter = %s, want %s", spec.Filter.Expression, want)
		}
	}
}

func TestMonitorStepsKeepTheWorstStatusOfEachStep(t *testing.T) {
	for _, tc := range []struct {
		name      string
		low, high string
		want      MonitorStatus
	}{
		{"up", "1", "1", MonitorUp},
		{"down at some point", "0", "1", MonitorDown},
		{"pending at some point", "1", "2", MonitorPending},
		{"down then pending", "0", "2", MonitorDown},
		{"maintenance", "1", "3", MonitorMaintenance},
		{"pending then maintenance", "2", "3", MonitorPending},
		{"unknown value", "1", "7", MonitorDown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			at := func(v string) string { return `[{"timestamp":1797889800000,"value":` + v + `}]` }
			s, _ := healthBackend(t, 200, monitorAnswer(60, at(tc.low), at(tc.high)))
			steps, err := s.MonitorSteps(context.Background(), "app", "testing", healthStart, healthStart.Add(time.Minute))
			if err != nil || len(steps) != 1 || steps[0].Status != tc.want {
				t.Fatalf("steps = %+v, %v, want status %d", steps, err, tc.want)
			}
		})
	}
}

func TestMonitorStepsAreOrderedAndUseTheStepSigNozChose(t *testing.T) {
	s, _ := healthBackend(t, 200, monitorAnswer(120, `[{"timestamp":1797889920000,"value":0},{"timestamp":1797889800000,"value":1}]`, ""))
	steps, err := s.MonitorSteps(context.Background(), "app", "testing", healthStart, healthStart.Add(4*time.Minute))
	want := []MonitorStep{
		{Start: healthStart, End: healthStart.Add(2 * time.Minute), Status: MonitorUp},
		{Start: healthStart.Add(2 * time.Minute), End: healthStart.Add(4 * time.Minute), Status: MonitorDown},
	}
	if err != nil || !reflect.DeepEqual(steps, want) {
		t.Fatalf("steps = %+v, %v, want %+v", steps, err, want)
	}
}

func TestMonitorStepsWithNoSamplesIsNoAnswer(t *testing.T) {
	for name, answer := range map[string]string{
		"unknown monitor": monitorAnswer(60, "", ""), "error": `{"status":"error"}`, "no step": monitorAnswer(0, `[{"timestamp":1797889800000,"value":1}]`, ""),
	} {
		s, _ := healthBackend(t, 200, answer)
		if steps, err := s.MonitorSteps(context.Background(), "ghost", "testing", healthStart, healthStart); !errors.Is(err, ErrNoAnswer) {
			t.Errorf("%s: steps = %v, err = %v, want ErrNoAnswer", name, steps, err)
		}
	}
}

func TestMonitorStepsAskHowTheOtherMonitorsOfTheEnvironmentWere(t *testing.T) {
	s, got := healthBackend(t, 200, monitorAnswer(60, `[{"timestamp":1797889800000,"value":1}]`, ""))
	if _, err := s.MonitorSteps(context.Background(), "it's", "testing", healthStart, healthStart.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(got.CompositeQuery.Queries) != 4 {
		t.Fatalf("%d queries, want the monitor's own 2 and 2 about the others", len(got.CompositeQuery.Queries))
	}
	for i, want := range [][2]string{{"min", "max"}, {"min", "count"}} {
		spec := got.CompositeQuery.Queries[i+2].Spec
		a := spec.Aggregations[0]
		if a.MetricName != "monitor_status" || a.TimeAggregation != want[0] || a.SpaceAggregation != want[1] || spec.StepInterval != 60 {
			t.Errorf("query %d = %+v, want %v of monitor_status", i+2, spec, want)
		}
		if want := `deployment.environment = 'testing' AND monitor_name != 'it\'s'`; spec.Filter.Expression != want {
			t.Errorf("filter = %s, want %s", spec.Filter.Expression, want)
		}
	}
}

func TestAStepIsSharedOnlyWhenEveryOtherMonitorWasDown(t *testing.T) {
	for _, tc := range []struct {
		name            string
		own, best, many string
		status          MonitorStatus
		want            bool
	}{
		{"every monitor down", "0", "0", "21", MonitorDown, true},
		{"just enough others to tell", "0", "0", "3", MonitorDown, true},
		{"too few others to tell", "0", "0", "2", MonitorDown, false},
		{"another monitor stayed up", "0", "1", "21", MonitorDown, false},
		{"another monitor was only pending", "0", "2", "21", MonitorDown, false},
		{"another monitor was in maintenance", "0", "3", "21", MonitorDown, false},
		{"no other monitors", "0", "", "", MonitorDown, false},
		{"no status of the others", "0", "", "21", MonitorDown, false},
		{"no count of the others", "0", "0", "", MonitorDown, false},
		{"up while the others were down", "1", "0", "21", MonitorUp, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := func(name, v string) string {
				if v == "" {
					return `{"queryName":"` + name + `","aggregations":null}`
				}
				return `{"queryName":"` + name + `","aggregations":[{"series":[{"values":[{"timestamp":1797889800000,"value":` + v + `}]}]}]}`
			}
			answer := `{"status":"success","data":{"meta":{"stepIntervals":{"A":60}},"data":{"results":[` +
				result("A", tc.own) + "," + result("B", "1") + "," + result("C", tc.best) + "," + result("D", tc.many) + `]}}}`
			s, _ := healthBackend(t, 200, answer)
			steps, err := s.MonitorSteps(context.Background(), "app", "testing", healthStart, healthStart.Add(time.Minute))
			if err != nil || len(steps) != 1 || steps[0].Status != tc.status || steps[0].Shared != tc.want {
				t.Fatalf("steps = %+v, %v, want status %d, shared %v", steps, err, tc.status, tc.want)
			}
		})
	}
}

func TestOtherMonitorsAloneAreNoAnswer(t *testing.T) {
	s, _ := healthBackend(t, 200, `{"status":"success","data":{"meta":{"stepIntervals":{"A":60}},"data":{"results":[
		{"queryName":"C","aggregations":[{"series":[{"values":[{"timestamp":1797889800000,"value":1}]}]}]},
		{"queryName":"D","aggregations":[{"series":[{"values":[{"timestamp":1797889800000,"value":21}]}]}]}]}}}`)
	if steps, err := s.MonitorSteps(context.Background(), "ghost", "testing", healthStart, healthStart.Add(time.Minute)); !errors.Is(err, ErrNoAnswer) {
		t.Fatalf("steps = %v, err = %v, want ErrNoAnswer", steps, err)
	}
}
