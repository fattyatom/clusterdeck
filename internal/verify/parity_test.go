package verify

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/fattyatom/clusterdeck/internal/metrics"
)

// The "promoter" column is what pin-promoter says
// for the same answers. clusterdeck splits its "fail" into failed (a fault was
// seen) and unverifiable (nothing answered), and never turns either into good.
type parityFile struct {
	Cases []struct {
		Name        string    `json:"name"`
		Total       int64     `json:"total"`
		Errors      int64     `json:"errors"`
		Low         []float64 `json:"low"`
		High        []float64 `json:"high"`
		Best        []float64 `json:"best"`
		Others      []float64 `json:"others"`
		Promoter    string    `json:"promoter"`
		Clusterdeck State     `json:"clusterdeck"`
	} `json:"cases"`
	Names []struct {
		App        string    `json:"app"`
		Monitor    string    `json:"monitor"`
		Argo       string    `json:"argo"`
		Testing    [2]string `json:"testing"`
		Production [2]string `json:"production"`
	} `json:"names"`
}

func parity(t *testing.T) parityFile {
	t.Helper()
	raw, err := os.ReadFile("testdata/pin-promoter-parity.json")
	if err != nil {
		t.Fatal(err)
	}
	var f parityFile
	if err := json.Unmarshal(raw, &f); err != nil || len(f.Cases) == 0 || len(f.Names) == 0 {
		t.Fatalf("fixture: %v, %d cases, %d names", err, len(f.Cases), len(f.Names))
	}
	return f
}

func samples(name string, values []float64) string {
	if len(values) == 0 {
		return `{"queryName":"` + name + `","aggregations":null}`
	}
	var points []string
	for i, v := range values {
		points = append(points, fmt.Sprintf(`{"timestamp":%d,"value":%g}`, rolled.Add(MonitorSettle+time.Duration(i)*time.Minute).UnixMilli(), v))
	}
	return `{"queryName":"` + name + `","aggregations":[{"series":[{"values":[` + strings.Join(points, ",") + `]}]}]}`
}

func TestVerdictsAgreeWithPinPromoterThroughRealSigNozQueries(t *testing.T) {
	for _, tc := range parity(t).Cases {
		t.Run(tc.Name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var q struct {
					RequestType    string          `json:"requestType"`
					CompositeQuery json.RawMessage `json:"compositeQuery"`
				}
				json.NewDecoder(r.Body).Decode(&q)
				results := samples("A", tc.Low) + "," + samples("B", tc.High) + "," + samples("C", tc.Best) + "," + samples("D", tc.Others)
				if q.RequestType == "scalar" {
					n := tc.Total
					if strings.Contains(string(q.CompositeQuery), "severity_text") {
						n = tc.Errors
					}
					results = fmt.Sprintf(`{"queryName":"A","data":[[%d]]}`, n)
				}
				fmt.Fprintf(w, `{"status":"success","data":{"meta":{"stepIntervals":{"A":60}},"data":{"results":[%s]}}}`, results)
			}))
			defer srv.Close()
			got := checker(&metrics.SigNoz{URL: srv.URL}, mapped).Check(context.Background(), soaking(), overdue)
			if got.State != tc.Clusterdeck {
				t.Fatalf("state = %s %q, want %s", got.State, got.Reasons, tc.Clusterdeck)
			}
			if (tc.Promoter == "pass") != (got.State == Good) {
				t.Fatalf("pin-promoter says %s, clusterdeck says %s", tc.Promoter, got.State)
			}
		})
	}
}

func TestNamesAgreeWithPinPromoter(t *testing.T) {
	for _, n := range parity(t).Names {
		c := Contract{App: "apps/" + n.App, Monitor: n.Monitor, Argo: n.Argo}
		for env, want := range map[string][2]string{"testing": n.Testing, "production": n.Production} {
			monitor, errM := c.MonitorName(env)
			argo, errA := c.ArgoApplication(env)
			if got := [2]string{monitor, argo}; got != want || errM != nil || errA != nil {
				t.Errorf("%s in %s = %v (%v, %v), want %v", n.App, env, got, errM, errA, want)
			}
		}
	}
}
