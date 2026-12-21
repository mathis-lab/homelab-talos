// Package prom est un client minimal de l'API HTTP de Prometheus (/api/v1/query,
// /api/v1/query_range, /api/v1/alerts). Pas de dépendance au client officiel : trois
// endpoints JSON suffisent, et ça garde le binaire petit.
package prom

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

type Client struct {
	base string
	http *http.Client
}

func New(baseURL string) *Client {
	return &Client{base: baseURL, http: &http.Client{Timeout: 10 * time.Second}}
}

// Sample = une série d'un résultat instantané (vector) : ses labels et sa valeur.
type Sample struct {
	Labels map[string]string
	Value  float64
}

// Series = une série d'un résultat range (matrix) : timestamps (s) et valeurs alignés.
type Series struct {
	Labels map[string]string
	T      []int64
	V      []float64
}

type Alert struct {
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
	State       string            `json:"state"`
	ActiveAt    time.Time         `json:"activeAt"`
}

type envelope struct {
	Status    string          `json:"status"`
	Error     string          `json:"error"`
	ErrorType string          `json:"errorType"`
	Data      json.RawMessage `json:"data"`
}

type rawResult struct {
	Metric map[string]string `json:"metric"`
	Value  [2]any            `json:"value"`
	Values [][2]any          `json:"values"`
}

func (c *Client) get(ctx context.Context, path string, q url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path+"?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var env envelope
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		return fmt.Errorf("%s: HTTP %d, réponse illisible: %w", path, resp.StatusCode, err)
	}
	if env.Status != "success" {
		return fmt.Errorf("%s: %s: %s", path, env.ErrorType, env.Error)
	}
	return json.Unmarshal(env.Data, out)
}

// Query exécute une requête instantanée. Le résultat doit être un vector.
func (c *Client) Query(ctx context.Context, expr string) ([]Sample, error) {
	var data struct {
		ResultType string      `json:"resultType"`
		Result     []rawResult `json:"result"`
	}
	if err := c.get(ctx, "/api/v1/query", url.Values{"query": {expr}}, &data); err != nil {
		return nil, err
	}
	if data.ResultType != "vector" {
		return nil, fmt.Errorf("query %q: résultat %s, vector attendu", expr, data.ResultType)
	}
	out := make([]Sample, 0, len(data.Result))
	for _, r := range data.Result {
		v, err := parseValue(r.Value[1])
		if err != nil {
			return nil, err
		}
		out = append(out, Sample{Labels: r.Metric, Value: v})
	}
	return out, nil
}

// QueryRange exécute une requête sur [start, end] avec un pas donné.
func (c *Client) QueryRange(ctx context.Context, expr string, start, end time.Time, step time.Duration) ([]Series, error) {
	q := url.Values{
		"query": {expr},
		"start": {strconv.FormatInt(start.Unix(), 10)},
		"end":   {strconv.FormatInt(end.Unix(), 10)},
		"step":  {strconv.FormatFloat(step.Seconds(), 'f', -1, 64)},
	}
	var data struct {
		Result []rawResult `json:"result"`
	}
	if err := c.get(ctx, "/api/v1/query_range", q, &data); err != nil {
		return nil, err
	}
	out := make([]Series, 0, len(data.Result))
	for _, r := range data.Result {
		s := Series{Labels: r.Metric, T: make([]int64, 0, len(r.Values)), V: make([]float64, 0, len(r.Values))}
		for _, p := range r.Values {
			ts, ok := p[0].(float64)
			if !ok {
				return nil, fmt.Errorf("query_range %q: timestamp invalide", expr)
			}
			v, err := parseValue(p[1])
			if err != nil {
				return nil, err
			}
			s.T = append(s.T, int64(ts))
			s.V = append(s.V, v)
		}
		out = append(out, s)
	}
	return out, nil
}

// Alerts renvoie les alertes actives (pending + firing) évaluées par Prometheus.
func (c *Client) Alerts(ctx context.Context) ([]Alert, error) {
	var data struct {
		Alerts []Alert `json:"alerts"`
	}
	if err := c.get(ctx, "/api/v1/alerts", url.Values{}, &data); err != nil {
		return nil, err
	}
	return data.Alerts, nil
}

// Prometheus encode les valeurs en chaîne ("1.5", "NaN", "+Inf").
func parseValue(v any) (float64, error) {
	s, ok := v.(string)
	if !ok {
		return 0, fmt.Errorf("valeur Prometheus inattendue: %v", v)
	}
	return strconv.ParseFloat(s, 64)
}
