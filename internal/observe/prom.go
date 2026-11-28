package observe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Metric names exposed to the UI. Queries are fixed server-side; users never
// send PromQL.
var metricQueries = map[string]string{
	// cores
	"cpu": `sum by (pod) (rate(container_cpu_usage_seconds_total{namespace="%[1]s",pod=~"%[2]s",container!="",container!="POD"}[5m]))`,
	// bytes
	"memory": `sum by (pod) (container_memory_working_set_bytes{namespace="%[1]s",pod=~"%[2]s",container!="",container!="POD"})`,
	// restarts within each 5m window
	"restarts": `sum by (pod) (increase(kube_pod_container_status_restarts_total{namespace="%[1]s",pod=~"%[2]s"}[5m]))`,
}

func MetricNames() []string { return []string{"cpu", "memory", "restarts"} }

type Point struct {
	T int64   `json:"t"` // unix seconds
	V float64 `json:"v"`
}

type Series struct {
	Pod    string  `json:"pod"`
	Points []Point `json:"points"`
}

var k8sName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

// podPattern matches pods of a Deployment or Rollout: <app>-<hash>-<suffix>.
func podPattern(app string) string { return regexp.QuoteMeta(app) + `-[a-z0-9]+-[a-z0-9]+` }

var promClient = &http.Client{Timeout: 20 * time.Second}

// QueryRange runs one whitelisted metric over [now-rng, now] against Prometheus.
func QueryRange(ctx context.Context, baseURL, metric, ns, app string, rng time.Duration) ([]Series, error) {
	tpl, ok := metricQueries[metric]
	if !ok {
		return nil, fmt.Errorf("unknown metric %q", metric)
	}
	if !k8sName.MatchString(ns) || !k8sName.MatchString(app) {
		return nil, errors.New("invalid namespace or app name")
	}
	end := time.Now()
	step := max(rng/120, 15*time.Second)
	q := url.Values{
		"query": {fmt.Sprintf(tpl, ns, podPattern(app))},
		"start": {strconv.FormatInt(end.Add(-rng).Unix(), 10)},
		"end":   {strconv.FormatInt(end.Unix(), 10)},
		"step":  {strconv.Itoa(int(step.Seconds()))},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/api/v1/query_range?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := promClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("prometheus: %w", err)
	}
	defer resp.Body.Close()
	var body struct {
		Status string `json:"status"`
		Error  string `json:"error"`
		Data   struct {
			Result []struct {
				Metric map[string]string `json:"metric"`
				Values [][2]any          `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 20<<20)).Decode(&body); err != nil {
		return nil, fmt.Errorf("prometheus: %s: bad response", resp.Status)
	}
	if body.Status != "success" {
		return nil, fmt.Errorf("prometheus: %s", body.Error)
	}
	out := make([]Series, 0, len(body.Data.Result))
	for _, r := range body.Data.Result {
		s := Series{Pod: r.Metric["pod"], Points: make([]Point, 0, len(r.Values))}
		for _, v := range r.Values {
			t, _ := v[0].(float64)
			str, _ := v[1].(string)
			f, err := strconv.ParseFloat(str, 64)
			if err != nil {
				continue
			}
			s.Points = append(s.Points, Point{T: int64(t), V: f})
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Pod < out[j].Pod })
	return out, nil
}
