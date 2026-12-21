package stack

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDatasourceUIDs(t *testing.T) {
	ds := readYAML(t, "grafana/provisioning/datasources/datasources.yaml")
	got := map[string]string{}
	for _, d := range asList(ds["datasources"]) {
		m := asMap(t, d, "datasource")
		got[toString(m["uid"])] = toString(m["type"])
	}
	for uid, typ := range map[string]string{"tempo": "tempo", "prometheus": "prometheus", "loki": "loki"} {
		if got[uid] != typ {
			t.Errorf("datasource uid %q has type %q, want %q", uid, got[uid], typ)
		}
	}
}

func TestDashboardProvider(t *testing.T) {
	p := readYAML(t, "grafana/provisioning/dashboards/dashboards.yaml")
	provs := asList(p["providers"])
	if len(provs) == 0 {
		t.Fatal("no dashboard providers")
	}
	opts := asMap(t, asMap(t, provs[0], "provider")["options"], "options")
	if opts["path"] != "/var/lib/grafana/dashboards" {
		t.Errorf("provider path = %v", opts["path"])
	}
}

// dashboard parses a dashboard file and returns it with its raw text.
func dashboard(t *testing.T, rel string) (map[string]any, string) {
	t.Helper()
	raw := readFile(t, rel)
	var d map[string]any
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatalf("%s is not valid JSON: %v", rel, err)
	}
	if len(asList(d["panels"])) == 0 || d["title"] == nil || d["uid"] == nil {
		t.Fatalf("%s lacks title, uid or panels", rel)
	}
	return d, string(raw)
}

func TestServiceREDDashboard(t *testing.T) {
	d, raw := dashboard(t, "grafana/dashboards/service-red.json")
	if !strings.Contains(raw, "http_server_request_duration_seconds") {
		t.Error("service-red.json does not use http_server_request_duration_seconds")
	}
	titles := ""
	for _, p := range asList(d["panels"]) {
		titles += strings.ToLower(toString(asMap(t, p, "panel")["title"])) + "|"
	}
	for _, w := range []string{"rate", "error", "duration"} {
		if !strings.Contains(titles, w) {
			t.Errorf("no %s panel in service-red.json (titles %s)", w, titles)
		}
	}
	if !strings.Contains(raw, `"uid": "prometheus"`) {
		t.Error("service-red.json panels must use the prometheus data source uid")
	}
}

func TestBusinessDashboard(t *testing.T) {
	_, raw := dashboard(t, "grafana/dashboards/business.json")
	for _, m := range []string{"invoiceflow_reminders_sent_total", "invoiceflow_reminders_suppressed_total",
		"invoiceflow_disputes_open", "invoiceflow_outbox_pending"} {
		if !strings.Contains(raw, m) {
			t.Errorf("business.json lacks metric %s", m)
		}
	}
	if !strings.Contains(raw, "by (reason)") {
		t.Error("business.json must break suppressed reminders down by the label reason")
	}
}
