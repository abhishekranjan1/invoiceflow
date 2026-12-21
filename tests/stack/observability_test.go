package stack

import (
	"strings"
	"testing"
)

func TestObservabilityPortsLoopbackOnly(t *testing.T) {
	assertLoopbackPorts(t, "docker-compose.observability.yml")
}

func TestObservabilityServices(t *testing.T) {
	doc := readYAML(t, "docker-compose.observability.yml")
	svcs := asMap(t, doc["services"], "services")
	for _, n := range []string{"otel-collector", "tempo", "prometheus", "loki", "grafana"} {
		s := asMap(t, svcs[n], n)
		img, _ := s["image"].(string)
		if img == "" || strings.HasSuffix(img, ":latest") || !strings.Contains(img, ":") {
			t.Errorf("%s: image %q must be pinned to a specific tag", n, img)
		}
	}
	if n, ok := doc["name"]; ok && n != "invoiceflow" {
		t.Errorf("project name = %v, want invoiceflow", n)
	}
	graf := toStrings(asMap(t, svcs["grafana"], "grafana")["ports"])
	if len(graf) == 0 || !strings.HasSuffix(graf[0], ":3000") {
		t.Errorf("grafana ports = %v, want to publish container port 3000", graf)
	}
	var prov, dash bool
	for _, v := range toStrings(asMap(t, svcs["grafana"], "grafana")["volumes"]) {
		prov = prov || strings.HasPrefix(v, "./grafana/provisioning:")
		dash = dash || strings.HasPrefix(v, "./grafana/dashboards:")
	}
	if !prov || !dash {
		t.Error("grafana must mount ./grafana/provisioning and ./grafana/dashboards")
	}
}

func TestCollectorReceiversAndExporters(t *testing.T) {
	c := readYAML(t, "otel/collector.yaml")
	otlp := asMap(t, asMap(t, asMap(t, c["receivers"], "receivers")["otlp"], "otlp")["protocols"], "protocols")
	if got := asMap(t, otlp["grpc"], "grpc")["endpoint"]; got != "0.0.0.0:4317" {
		t.Errorf("grpc endpoint = %v", got)
	}
	if got := asMap(t, otlp["http"], "http")["endpoint"]; got != "0.0.0.0:4318" {
		t.Errorf("http endpoint = %v", got)
	}
	exp := asMap(t, c["exporters"], "exporters")
	if got := asMap(t, exp["otlp/tempo"], "otlp/tempo")["endpoint"]; got != "tempo:4317" {
		t.Errorf("tempo exporter endpoint = %v, want tempo:4317", got)
	}
	if _, ok := exp["prometheus"]; !ok {
		t.Error("no prometheus exporter")
	}
	if _, ok := exp["otlphttp/loki"]; !ok {
		t.Error("no loki exporter")
	}
}

func TestCollectorPipelines(t *testing.T) {
	c := readYAML(t, "otel/collector.yaml")
	pipes := asMap(t, asMap(t, c["service"], "service")["pipelines"], "pipelines")
	want := map[string]string{"traces": "otlp/tempo", "metrics": "prometheus", "logs": "otlphttp/loki"}
	for name, exporter := range want {
		p := asMap(t, pipes[name], "pipeline "+name)
		if !contains(toStrings(p["receivers"]), "otlp") {
			t.Errorf("%s pipeline lacks the otlp receiver", name)
		}
		if !contains(toStrings(p["processors"]), "batch") {
			t.Errorf("%s pipeline lacks the batch processor", name)
		}
		if !contains(toStrings(p["exporters"]), exporter) {
			t.Errorf("%s pipeline lacks exporter %s", name, exporter)
		}
	}
	if _, ok := asMap(t, c["processors"], "processors")["batch"]; !ok {
		t.Error("batch processor not defined")
	}
}

func TestPrometheusScrapesCollector(t *testing.T) {
	p := readYAML(t, "otel/prometheus.yml")
	var found bool
	for _, sc := range asList(p["scrape_configs"]) {
		for _, tg := range asList(asMap(t, sc, "scrape config")["static_configs"]) {
			for _, target := range toStrings(asMap(t, tg, "static config")["targets"]) {
				found = found || strings.HasPrefix(target, "otel-collector:")
			}
		}
	}
	if !found {
		t.Error("prometheus does not scrape otel-collector")
	}
}

func TestTempoAndLokiParse(t *testing.T) {
	readYAML(t, "otel/tempo.yaml")
	readYAML(t, "otel/loki.yaml")
}

func contains(l []string, s string) bool {
	for _, e := range l {
		if e == s {
			return true
		}
	}
	return false
}
