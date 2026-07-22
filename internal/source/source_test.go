package source

import "testing"

func TestDetect(t *testing.T) {
	cases := []struct {
		name     string
		args     []string
		explicit string
		want     string
	}{
		{"explicit wins over detection", []string{"railway", "logs"}, "prod-api", "prod-api"},
		{"explicit trims whitespace", nil, "  vercel  ", "vercel"},
		{"bare stdin pipe", nil, "", "stdin"},
		{"railway child", []string{"railway", "logs", "--service", "worker"}, "", "railway"},
		{"vercel child", []string{"vercel", "logs", "--since", "1h"}, "", "vercel"},
		{"kubectl child", []string{"kubectl", "logs", "my-pod", "-n", "prod"}, "", "kubectl"},
		{"absolute path basename", []string{"/usr/local/bin/railway", "logs"}, "", "railway"},
		{"windows .exe stripped", []string{"kubectl.exe", "logs"}, "", "kubectl"},
		{"sudo wrapper skipped", []string{"sudo", "journalctl", "-u", "api"}, "", "journalctl"},
		{"nohup wrapper skipped", []string{"nohup", "docker", "logs", "web"}, "", "docker"},
		{"flyctl normalized to fly", []string{"flyctl", "logs"}, "", "fly"},
		{"docker-compose normalized", []string{"docker-compose", "logs", "-f"}, "", "docker"},
		{"datadog-ci normalized to datadog", []string{"datadog-ci", "logs"}, "", "datadog"},
		{"axiom kept verbatim", []string{"axiom", "query", "['prod-logs']"}, "", "axiom"},
		{"cat normalized to file", []string{"cat", "/var/log/app.log"}, "", "file"},
		{"tail normalized to file", []string{"tail", "-f", "/var/log/syslog"}, "", "file"},
		{"unknown command kept verbatim", []string{"myapp", "--logs"}, "", "myapp"},
		{"lone wrapper still resolves", []string{"sudo"}, "", "sudo"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Detect(tc.args, tc.explicit); got != tc.want {
				t.Fatalf("Detect(%v, %q) = %q, want %q", tc.args, tc.explicit, got, tc.want)
			}
		})
	}
}

func TestMetadataOmitsEmpty(t *testing.T) {
	if m := Metadata("", ""); m != nil {
		t.Fatalf("expected nil metadata when both empty, got %v", m)
	}
	m := Metadata("", "railway")
	if m["source"] != "railway" {
		t.Fatalf("expected source=railway, got %v", m)
	}
	if _, ok := m["incident_type"]; ok {
		t.Fatalf("did not expect incident_type key, got %v", m)
	}
	m2 := Metadata("latency", "vercel")
	if m2["incident_type"] != "latency" || m2["source"] != "vercel" {
		t.Fatalf("unexpected metadata %v", m2)
	}
}
