package spec

import (
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const jobsAndServicesSpec = `spec: blueprint/v1
name: test-agent
agent:
  image: test:latest
jobs:
  nightly-sync:
    container:
      image: sync:latest
    trigger:
      type: schedule
  reindex:
    container:
      image: reindex:latest
    trigger:
      type: manual
services:
  github-webhook:
    container:
      image: hook:latest
      port: 8080
`

func TestParseSpecBytesMapsJobsAndServicesOntoIngestion(t *testing.T) {
	s, err := ParseSpecBytes([]byte(jobsAndServicesSpec))
	if err != nil {
		t.Fatalf("ParseSpecBytes() error = %v, want nil", err)
	}

	want := map[string]string{"nightly-sync": "schedule", "reindex": "manual", "github-webhook": "webhook"}
	if len(s.Ingestion) != len(want) {
		t.Fatalf("Ingestion = %v, want one entry per job and service", s.Ingestion)
	}
	for name, trigger := range want {
		if got := s.Ingestion[name].Trigger.Type; got != trigger {
			t.Errorf("Ingestion[%s].Trigger.Type = %q, want %q", name, got, trigger)
		}
	}
	if got := s.Ingestion["github-webhook"].Container.Port; got != 8080 {
		t.Errorf("Ingestion[github-webhook].Container.Port = %d, want 8080 from the service", got)
	}
	if s.Jobs != nil || s.Services != nil {
		t.Errorf("Jobs = %v, Services = %v, want both cleared so the platform reads only Ingestion", s.Jobs, s.Services)
	}
	if w := DeprecationWarnings(s); slices.ContainsFunc(w, func(m string) bool { return strings.Contains(m, "ingestion is deprecated") }) {
		t.Errorf("DeprecationWarnings() = %v, want no ingestion warning for a spec that uses jobs and services", w)
	}
}

func TestParseAlsoMapsJobsAndServicesWithoutValidating(t *testing.T) {
	s, err := Parse([]byte(jobsAndServicesSpec))
	if err != nil {
		t.Fatalf("Parse() error = %v, want nil", err)
	}
	if got := s.Ingestion["github-webhook"].Trigger.Type; got != "webhook" {
		t.Errorf("Ingestion[github-webhook].Trigger.Type = %q, want webhook so readers of Parse see services", got)
	}
}

func TestAMarshaledJobsSpecParsesAgain(t *testing.T) {
	s, err := ParseSpecBytes([]byte(jobsAndServicesSpec))
	if err != nil {
		t.Fatalf("ParseSpecBytes() error = %v", err)
	}
	out, err := yaml.Marshal(s)
	if err != nil {
		t.Fatalf("yaml.Marshal() error = %v", err)
	}
	again, err := ParseSpecBytes(out)
	if err != nil {
		t.Fatalf("ParseSpecBytes(marshaled) error = %v, want nil so a rewritten spec still parses", err)
	}
	if len(again.Ingestion) != 3 {
		t.Errorf("re-parsed Ingestion = %v, want the same 3 entries", again.Ingestion)
	}
}

func TestIngestionIsDeprecated(t *testing.T) {
	s, err := ParseSpecBytes([]byte("spec: blueprint/v1\nname: test-agent\nagent:\n  image: test:latest\ningestion:\n  sync:\n    container:\n      image: sync:latest\n    trigger:\n      type: manual\n"))
	if err != nil {
		t.Fatalf("ParseSpecBytes() error = %v, want nil because ingestion still works", err)
	}
	if w := DeprecationWarnings(s); !slices.ContainsFunc(w, func(m string) bool { return strings.Contains(m, "ingestion is deprecated") }) {
		t.Errorf("DeprecationWarnings() = %v, want an ingestion deprecation warning", w)
	}
}

func TestParseSpecBytesRejectsInvalidJobsAndServices(t *testing.T) {
	const head = "spec: blueprint/v1\nname: test-agent\nagent:\n  image: test:latest\n"
	cases := []struct {
		name string
		body string
		want string
	}{
		{"webhook trigger on a job", "jobs:\n  hook:\n    container: { image: h:1 }\n    trigger: { type: webhook }\n", "jobs.hook.trigger.type: must be one of schedule, startup, manual"},
		{"job without image or build", "jobs:\n  sync:\n    container: {}\n    trigger: { type: manual }\n", "jobs.sync.container: image or build is required"},
		{"service without port", "services:\n  hook:\n    container: { image: h:1 }\n", "services.hook.container.port: required"},
		{"service without image or build", "services:\n  hook:\n    container: { port: 8080 }\n", "services.hook.container: image or build is required"},
		{"same name in jobs and services", "jobs:\n  sync:\n    container: { image: s:1 }\n    trigger: { type: manual }\nservices:\n  sync:\n    container: { image: h:1, port: 8080 }\n", "names must be unique across jobs and services"},
		{"ingestion with jobs", "ingestion:\n  old:\n    container: { image: o:1 }\n    trigger: { type: manual }\njobs:\n  sync:\n    container: { image: s:1 }\n    trigger: { type: manual }\n", "set ingestion or jobs and services, not both"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseSpecBytes([]byte(head + tc.body))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("ParseSpecBytes() error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}
