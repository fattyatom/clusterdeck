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

var (
	usageStart = time.Unix(1700000000, 0)
	usageEnd   = usageStart.Add(time.Hour)
	mixed      = []LogSource{{Namespace: "shop", Workloads: []string{"web", "a.b"}}, {Namespace: "jobs", Pod: "import-1"}, {Service: "blog", Env: "testing", Containers: []string{"testing-blog-web-1"}}}
)

func TestSigNozUsageAsksForThePodsAndContainersOfTheSources(t *testing.T) {
	filters := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			CompositeQuery struct {
				Queries []struct {
					Spec struct {
						Filter       struct{ Expression string }
						GroupBy      []struct{ Name string }
						Aggregations []struct{ MetricName string }
					}
				}
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Error(err)
		}
		spec := q.CompositeQuery.Queries[0].Spec
		by := spec.GroupBy[0].Name
		filters[spec.Aggregations[0].MetricName] = spec.Filter.Expression
		io.WriteString(w, `{"status":"success","data":{"data":{"results":[{"aggregations":[{"series":[{"labels":[{"key":{"name":"x"},"value":"`+by+`"}],"values":[{"timestamp":1,"value":50}]}]}]}]}}}`)
	}))
	defer srv.Close()
	s := &SigNoz{URL: srv.URL, Filter: "k8s.cluster.name = 'home'"}
	got, err := s.Usage(context.Background(), mixed, usageStart, usageEnd)
	if err != nil {
		t.Fatal(err)
	}
	pods := "(k8s.cluster.name = 'home') AND ((k8s.namespace.name = 'shop' AND k8s.pod.name REGEXP " + Quote(`^(?:web|a\.b)-`) + ") OR (k8s.namespace.name = 'jobs' AND k8s.pod.name = 'import-1'))"
	for metric, want := range map[string]string{
		"k8s.pod.cpu.usage": pods, "k8s.pod.memory.working_set": pods,
		"container.cpu.utilization": "container.name IN ('testing-blog-web-1')", "container.memory.usage.total": "container.name IN ('testing-blog-web-1')",
	} {
		if filters[metric] != want {
			t.Errorf("%s asked for %s, want %s", metric, filters[metric], want)
		}
	}
	if len(got.CPU) != 2 || got.CPU[0].Label != "container.name" || got.CPU[0].Points[0].V != 0.5 || got.CPU[1].Points[0].V != 50 {
		t.Errorf("cpu = %+v, want percent of a core as cores for Docker only", got.CPU)
	}
	if len(got.Memory) != 2 || got.Memory[0].Points[0].V != 50 {
		t.Errorf("memory = %+v", got.Memory)
	}
}

func TestSigNozUsageAsksNothingForNothing(t *testing.T) {
	s := &SigNoz{URL: "http://127.0.0.1:1"}
	got, err := s.Usage(context.Background(), []LogSource{{Service: "blog"}}, usageStart, usageEnd)
	if err != nil || got.CPU == nil || got.Memory == nil {
		t.Errorf("an app without containers = %+v (%v), want empty lists", got, err)
	}
	if _, err := s.Usage(context.Background(), mixed, usageStart, usageEnd); err == nil {
		t.Error("a backend that does not answer must not read as no usage")
	}
}

func TestPrometheusUsage(t *testing.T) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Query().Get("query"))
		io.WriteString(w, `{"status":"success","data":{"result":[{"metric":{"pod":"web-1"},"values":[[1700000000,"2"]]}]}}`)
	}))
	defer srv.Close()
	p := &Prometheus{URL: srv.URL}
	got, err := p.Usage(context.Background(), append(mixed, LogSource{Namespace: "all"}), usageStart, usageEnd)
	if err != nil || len(got.CPU) != 1 || got.CPU[0].Label != "web-1" || len(got.Memory) != 1 {
		t.Fatalf("usage = %+v (%v)", got, err)
	}
	want := `topk(20, sum by (pod) (rate(container_cpu_usage_seconds_total{container!="",namespace="shop",pod=~"(?:web|a\\.b)-.*"}[5m]) or rate(container_cpu_usage_seconds_total{container!="",namespace="jobs",pod="import-1"}[5m]) or rate(container_cpu_usage_seconds_total{container!="",namespace="all"}[5m])))`
	if len(asked) != 2 || asked[0] != want {
		t.Errorf("asked for\n%s\nwant\n%s", strings.Join(asked, "\n"), want)
	}
	if !strings.HasPrefix(asked[1], `topk(20, sum by (pod) (container_memory_working_set_bytes{container!="",namespace="shop"`) {
		t.Errorf("memory asked for %s", asked[1])
	}
	asked = nil
	if got, err := p.Usage(context.Background(), []LogSource{{Service: "blog", Containers: []string{"x"}}}, usageStart, usageEnd); err != nil || len(asked) != 0 || got.CPU == nil {
		t.Errorf("a Docker app = %+v (%v), asked %v, want nothing", got, err, asked)
	}
}
