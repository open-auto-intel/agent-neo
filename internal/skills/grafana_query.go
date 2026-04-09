// GrafanaQuery skill — query Grafana for dashboards, alerts, annotations.
// Datasource UIDs and folder UIDs are auto-discovered via API, not hardcoded.
package skills

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type GrafanaQuerySkill struct {
	baseURL string
	apiKey  string
	client  *http.Client
}

func NewGrafanaQuerySkill(baseURL, apiKey string) *GrafanaQuerySkill {
	return &GrafanaQuerySkill{
		baseURL: baseURL,
		apiKey:  apiKey,
		client:  &http.Client{Timeout: 10 * time.Second},
	}
}

func (s *GrafanaQuerySkill) Name() string        { return "grafana-query" }
func (s *GrafanaQuerySkill) Description() string {
	return "Query and manage Grafana: firing alerts, dashboards, datasources, list-alert-rules, create-alert-rule, update-alert-rule"
}

func (s *GrafanaQuerySkill) Execute(ctx context.Context, input map[string]string) (Result, error) {
	op := input["op"]
	switch op {
	case "alerts":
		return s.firingAlerts(ctx)
	case "dashboards":
		return s.listDashboards(ctx)
	case "datasources":
		return s.listDatasources(ctx)
	case "health":
		return s.health(ctx)
	case "list-alert-rules":
		return s.listAlertRules(ctx, input["folder"], input["group"])
	case "create-alert-rule":
		return s.createAlertRule(ctx, input)
	case "update-alert-rule":
		return s.updateAlertRule(ctx, input)
	default:
		return Result{Success: false, Output: "op must be: alerts, dashboards, datasources, health, list-alert-rules, create-alert-rule, update-alert-rule"}, nil
	}
}

func (s *GrafanaQuerySkill) firingAlerts(ctx context.Context) (Result, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", s.baseURL+"/api/alertmanager/grafana/api/v2/alerts?active=true", nil)
	s.setAuth(req)
	resp, err := s.client.Do(req)
	if err != nil {
		return Result{Success: false, Output: err.Error()}, nil
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var alerts []struct {
		Labels      map[string]string `json:"labels"`
		Annotations map[string]string `json:"annotations"`
		Status      struct {
			State string `json:"state"`
		} `json:"status"`
	}
	json.Unmarshal(body, &alerts)

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Firing alerts: %d\n", len(alerts)))
	for _, a := range alerts {
		sb.WriteString(fmt.Sprintf("  [%s] %s: %s\n", a.Labels["severity"], a.Labels["alertname"], a.Annotations["summary"]))
	}

	return Result{Success: true, Output: sb.String(), Data: map[string]string{"count": fmt.Sprintf("%d", len(alerts))}}, nil
}

func (s *GrafanaQuerySkill) listDashboards(ctx context.Context) (Result, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", s.baseURL+"/api/search?type=dash-db", nil)
	s.setAuth(req)
	resp, err := s.client.Do(req)
	if err != nil {
		return Result{Success: false, Output: err.Error()}, nil
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var dashboards []struct {
		Title       string `json:"title"`
		URI         string `json:"uri"`
		FolderTitle string `json:"folderTitle"`
	}
	json.Unmarshal(body, &dashboards)

	var sb strings.Builder
	for _, d := range dashboards {
		sb.WriteString(fmt.Sprintf("  [%s] %s (%s)\n", d.FolderTitle, d.Title, d.URI))
	}

	return Result{Success: true, Output: sb.String()}, nil
}

func (s *GrafanaQuerySkill) listDatasources(ctx context.Context) (Result, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", s.baseURL+"/api/datasources", nil)
	s.setAuth(req)
	resp, err := s.client.Do(req)
	if err != nil {
		return Result{Success: false, Output: err.Error()}, nil
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var datasources []struct {
		Name string `json:"name"`
		Type string `json:"type"`
		URL  string `json:"url"`
		UID  string `json:"uid"`
	}
	json.Unmarshal(body, &datasources)

	var sb strings.Builder
	for _, d := range datasources {
		sb.WriteString(fmt.Sprintf("  %s (%s, uid=%s) → %s\n", d.Name, d.Type, d.UID, d.URL))
	}

	return Result{Success: true, Output: sb.String()}, nil
}

func (s *GrafanaQuerySkill) health(ctx context.Context) (Result, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", s.baseURL+"/api/health", nil)
	resp, err := s.client.Do(req)
	if err != nil {
		return Result{Success: false, Output: "Grafana unreachable: " + err.Error()}, nil
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	return Result{Success: resp.StatusCode == 200, Output: string(body)}, nil
}

func (s *GrafanaQuerySkill) listAlertRules(ctx context.Context, folder, group string) (Result, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", s.baseURL+"/api/v1/provisioning/alert-rules", nil)
	s.setAuth(req)

	resp, err := s.client.Do(req)
	if err != nil {
		return Result{Success: false, Output: err.Error()}, nil
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return Result{Success: false, Output: fmt.Sprintf("HTTP %d: %s", resp.StatusCode, string(body))}, nil
	}

	var rules []struct {
		UID       string `json:"uid"`
		Title     string `json:"title"`
		FolderUID string `json:"folderUID"`
		RuleGroup string `json:"ruleGroup"`
		IsPaused  bool   `json:"isPaused"`
	}
	json.Unmarshal(body, &rules)

	var filtered []struct {
		UID       string `json:"uid"`
		Title     string `json:"title"`
		FolderUID string `json:"folderUID"`
		RuleGroup string `json:"ruleGroup"`
		IsPaused  bool   `json:"isPaused"`
	}
	for _, r := range rules {
		if folder != "" && r.FolderUID != folder {
			continue
		}
		if group != "" && r.RuleGroup != group {
			continue
		}
		filtered = append(filtered, r)
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Alert rules: %d (total: %d)\n", len(filtered), len(rules)))
	for _, r := range filtered {
		paused := ""
		if r.IsPaused {
			paused = " [PAUSED]"
		}
		sb.WriteString(fmt.Sprintf("  %s (uid=%s, group=%s)%s\n", r.Title, r.UID, r.RuleGroup, paused))
	}

	return Result{Success: true, Output: sb.String(), Data: map[string]string{
		"total":    fmt.Sprintf("%d", len(rules)),
		"filtered": fmt.Sprintf("%d", len(filtered)),
	}}, nil
}

// discoverPromDatasource finds the first Prometheus datasource UID in Grafana.
func (s *GrafanaQuerySkill) discoverPromDatasource(ctx context.Context) (string, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", s.baseURL+"/api/datasources", nil)
	s.setAuth(req)
	resp, err := s.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var datasources []struct {
		Type string `json:"type"`
		UID  string `json:"uid"`
	}
	json.Unmarshal(body, &datasources)

	for _, d := range datasources {
		if d.Type == "prometheus" {
			return d.UID, nil
		}
	}
	return "", fmt.Errorf("no prometheus datasource found in Grafana")
}

// discoverFolderUID looks up a folder UID by title.
func (s *GrafanaQuerySkill) discoverFolderUID(ctx context.Context, title string) (string, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", s.baseURL+"/api/folders", nil)
	s.setAuth(req)
	resp, err := s.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var folders []struct {
		Title string `json:"title"`
		UID   string `json:"uid"`
	}
	json.Unmarshal(body, &folders)

	for _, f := range folders {
		if strings.EqualFold(f.Title, title) {
			return f.UID, nil
		}
	}
	return "", fmt.Errorf("folder %q not found — available: %s", title, folderNames(folders))
}

func folderNames(folders []struct {
	Title string `json:"title"`
	UID   string `json:"uid"`
}) string {
	names := make([]string, len(folders))
	for i, f := range folders {
		names[i] = f.Title
	}
	return strings.Join(names, ", ")
}

// createAlertRule creates a new Grafana alert rule via the provisioning API.
// Required inputs: title, expr (PromQL), folder (folder title), group, severity, service
// Optional: for (evaluation duration, default "5m"), summary, description, datasource_uid
func (s *GrafanaQuerySkill) createAlertRule(ctx context.Context, input map[string]string) (Result, error) {
	title := input["title"]
	expr := input["expr"]
	folder := input["folder"]
	group := input["group"]
	severity := input["severity"]
	service := input["service"]

	if title == "" || expr == "" || folder == "" || group == "" {
		return Result{Success: false, Output: "required: title, expr (PromQL), folder (folder title), group"}, nil
	}
	if severity == "" {
		severity = "warning"
	}
	if service == "" {
		service = "unknown"
	}

	// Auto-discover folder UID from title
	folderUID, err := s.discoverFolderUID(ctx, folder)
	if err != nil {
		return Result{Success: false, Output: err.Error()}, nil
	}

	// Auto-discover Prometheus datasource UID (or use explicit one)
	dsUID := input["datasource_uid"]
	if dsUID == "" {
		dsUID, err = s.discoverPromDatasource(ctx)
		if err != nil {
			return Result{Success: false, Output: err.Error()}, nil
		}
	}

	forDuration := input["for"]
	if forDuration == "" {
		forDuration = "5m"
	}

	summary := input["summary"]
	if summary == "" {
		summary = title
	}
	description := input["description"]
	if description == "" {
		description = "Auto-created by Neo agent"
	}

	rule := map[string]interface{}{
		"folderUID":    folderUID,
		"ruleGroup":    group,
		"title":        title,
		"condition":    "C",
		"for":          forDuration,
		"noDataState":  "NoData",
		"execErrState": "Alerting",
		"data": []map[string]interface{}{
			{
				"refId":             "A",
				"queryType":         "",
				"relativeTimeRange": map[string]int{"from": 600, "to": 0},
				"datasourceUid":     dsUID,
				"model": map[string]interface{}{
					"expr":          expr,
					"instant":       true,
					"intervalMs":    1000,
					"maxDataPoints": 43200,
					"refId":         "A",
				},
			},
			{
				"refId":             "C",
				"queryType":         "",
				"relativeTimeRange": map[string]int{"from": 0, "to": 0},
				"datasourceUid":     "__expr__",
				"model": map[string]interface{}{
					"conditions": []map[string]interface{}{
						{
							"evaluator": map[string]interface{}{
								"params": []int{0},
								"type":   "gt",
							},
							"operator": map[string]interface{}{"type": "and"},
							"reducer":  map[string]interface{}{"type": "last"},
						},
					},
					"expression":    "A",
					"intervalMs":    1000,
					"maxDataPoints": 43200,
					"refId":         "C",
					"type":          "threshold",
				},
			},
		},
		"labels": map[string]string{
			"severity": severity,
			"service":  service,
		},
		"annotations": map[string]string{
			"summary":     summary,
			"description": description,
		},
	}

	data, _ := json.Marshal(rule)

	req, _ := http.NewRequestWithContext(ctx, "POST",
		s.baseURL+"/api/v1/provisioning/alert-rules", strings.NewReader(string(data)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Disable-Provenance", "true")
	s.setAuth(req)

	resp, err := s.client.Do(req)
	if err != nil {
		return Result{Success: false, Output: fmt.Sprintf("create alert rule: %v", err)}, nil
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 201 {
		return Result{Success: false, Output: fmt.Sprintf("HTTP %d: %s", resp.StatusCode, string(respBody))}, nil
	}

	var created struct {
		UID   string `json:"uid"`
		Title string `json:"title"`
	}
	json.Unmarshal(respBody, &created)

	return Result{
		Success: true,
		Output:  fmt.Sprintf("Created alert rule: %s (uid=%s) in folder=%s group=%s", created.Title, created.UID, folder, group),
		Data:    map[string]string{"uid": created.UID, "title": created.Title},
	}, nil
}

func (s *GrafanaQuerySkill) updateAlertRule(ctx context.Context, input map[string]string) (Result, error) {
	uid := input["uid"]
	if uid == "" {
		return Result{Success: false, Output: "uid required — use list-alert-rules to find it"}, nil
	}

	req, _ := http.NewRequestWithContext(ctx, "GET",
		fmt.Sprintf("%s/api/v1/provisioning/alert-rules/%s", s.baseURL, uid), nil)
	s.setAuth(req)

	resp, err := s.client.Do(req)
	if err != nil {
		return Result{Success: false, Output: fmt.Sprintf("fetch rule: %v", err)}, nil
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return Result{Success: false, Output: fmt.Sprintf("HTTP %d: %s", resp.StatusCode, string(body))}, nil
	}

	var rule map[string]interface{}
	json.Unmarshal(body, &rule)

	changes := []string{}

	if expr := input["expr"]; expr != "" {
		if data, ok := rule["data"].([]interface{}); ok && len(data) > 0 {
			if q, ok := data[0].(map[string]interface{}); ok {
				if model, ok := q["model"].(map[string]interface{}); ok {
					model["expr"] = expr
					changes = append(changes, "expr="+expr)
				}
			}
		}
	}

	if forDur := input["for"]; forDur != "" {
		rule["for"] = forDur
		changes = append(changes, "for="+forDur)
	}

	if severity := input["severity"]; severity != "" {
		if labels, ok := rule["labels"].(map[string]interface{}); ok {
			labels["severity"] = severity
			changes = append(changes, "severity="+severity)
		}
	}

	if summary := input["summary"]; summary != "" {
		if ann, ok := rule["annotations"].(map[string]interface{}); ok {
			ann["summary"] = summary
			changes = append(changes, "summary updated")
		}
	}

	if description := input["description"]; description != "" {
		if ann, ok := rule["annotations"].(map[string]interface{}); ok {
			ann["description"] = description
			changes = append(changes, "description updated")
		}
	}

	if len(changes) == 0 {
		return Result{Success: false, Output: "no changes specified — provide expr, for, severity, summary, or description"}, nil
	}

	data, _ := json.Marshal(rule)
	putReq, _ := http.NewRequestWithContext(ctx, "PUT",
		fmt.Sprintf("%s/api/v1/provisioning/alert-rules/%s", s.baseURL, uid),
		strings.NewReader(string(data)))
	putReq.Header.Set("Content-Type", "application/json")
	putReq.Header.Set("X-Disable-Provenance", "true")
	s.setAuth(putReq)

	putResp, err := s.client.Do(putReq)
	if err != nil {
		return Result{Success: false, Output: fmt.Sprintf("update rule: %v", err)}, nil
	}
	defer putResp.Body.Close()

	respBody, _ := io.ReadAll(putResp.Body)
	if putResp.StatusCode != 200 {
		return Result{Success: false, Output: fmt.Sprintf("HTTP %d: %s", putResp.StatusCode, string(respBody))}, nil
	}

	return Result{
		Success: true,
		Output:  fmt.Sprintf("Updated alert rule %s: %s", uid, strings.Join(changes, ", ")),
		Data:    map[string]string{"uid": uid, "changes": strings.Join(changes, ", ")},
	}, nil
}

func (s *GrafanaQuerySkill) setAuth(req *http.Request) {
	if s.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+s.apiKey)
	}
}
