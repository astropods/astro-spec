package deploy

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

const exampleDocument = `
spec: deploy/v1
environments:
  production:
    branch: main
    cluster: us-east-1
    interfaces: [web, slack]
    public: { web: false, custom: true }
    variables:
      LOG_LEVEL: info
      PORT: 8080
      OPENAI_API_KEY: { ref: OPENAI_API_KEY }
    models: { default: claude-sonnet-5-5 }
    ingestion:
      nightly-sync: { schedule: "0 3 * * *", overlap: replace, timeout: 90m }
      discussion-sweep: { schedule: "*/15 * * * *" }
    knowledge: { docs: kb_docs_prod }
    resources:
      agent: { sizing: fixed, cpu: "1", memory: 2Gi }
      ingestion: { nightly-sync: { sizing: fixed, memory: 1Gi } }
      knowledge:
        docs: { sizing: auto, min: { memory: 512Mi }, max: { cpu: "2", memory: 4Gi } }
  staging:
    branch: develop
`

func TestParseMapsEachEnvironmentOntoATemplateRequest(t *testing.T) {
	doc, err := Parse(exampleDocument)
	if err != nil {
		t.Fatalf("Parse() error = %v, want nil", err)
	}
	if got, want := doc.Names(), []string{"production", "staging"}; !slices.Equal(got, want) {
		t.Fatalf("Names() = %v, want %v in sorted order", got, want)
	}

	cases := map[string]string{
		"production": `{"cluster_id":"us-east-1","interfaces":{"adapters":["web","slack"],"auth":{"web":{"public":false},"custom":{"public":true}}},"variables":{"LOG_LEVEL":{"value":"info"},"OPENAI_API_KEY":{"ref":"OPENAI_API_KEY"},"PORT":{"value":"8080"}},"models":{"default":"claude-sonnet-5-5"},"ingestion":{"discussion-sweep":{"schedule":"*/15 * * * *"},"nightly-sync":{"schedule":"0 3 * * *","overlap":"replace","timeout":"90m"}},"bindings":{"knowledge":{"docs":"kb_docs_prod"}},"provisioning":{"agent":{"compute":{"cpu":"1","memory":"2Gi"},"sizing":{"mode":"fixed"}},"knowledge":{"docs":{"sizing":{"mode":"auto","min":{"memory":"512Mi"},"max":{"cpu":"2","memory":"4Gi"}}}},"ingestion":{"nightly-sync":{"compute":{"memory":"1Gi"},"sizing":{"mode":"fixed"}}}}}`,
		"staging":    `{}`,
	}
	for name, want := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := json.Marshal(doc.Environments[name].TemplateRequest())
			if err != nil {
				t.Fatalf("Marshal() error = %v", err)
			}
			if string(got) != want {
				t.Errorf("TemplateRequest() = %s\nwant %s\n(a field the file leaves out must stay out, so the server keeps its stored value)", got, want)
			}
		})
	}
	if got := doc.Environments["staging"].Branch; got != "develop" {
		t.Errorf("staging Branch = %q, want develop", got)
	}
}

func TestParseRejectsInvalidDocuments(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{"wrong spec", "spec: deploy/v2\nenvironments: {a: {}}\n", `spec must be "deploy/v1"`},
		{"no environments", "spec: deploy/v1\nenvironments: {}\n", "at least one environment"},
		{"unknown key", "spec: deploy/v1\nenvironments: {a: {blueprint: x}}\n", "field blueprint not found"},
		{"unknown interface", "spec: deploy/v1\nenvironments: {a: {interfaces: [email]}}\n", `unknown interface "email"`},
		{"public without interfaces", "spec: deploy/v1\nenvironments: {a: {public: {web: true}}}\n", "public needs interfaces"},
		{"variable mapping other than ref", "spec: deploy/v1\nenvironments: {a: {variables: {X: {value: y}}}}\n", "{ ref: NAME }"},
		{"empty ref", "spec: deploy/v1\nenvironments: {a: {variables: {X: {ref: \"\"}}}}\n", "ref must name a variable"},
		{"ref and file together", "spec: deploy/v1\nenvironments: {a: {variables: {X: {ref: Y, file: y.pem}}}}\n", "{ file: PATH }"},
		{"empty file", "spec: deploy/v1\nenvironments: {a: {variables: {X: {file: \"\"}}}}\n", "file must name a path"},
		{"absolute file", "spec: deploy/v1\nenvironments: {a: {variables: {X: {file: /etc/ssl/cert.pem}}}}\n", `file "/etc/ssl/cert.pem" must be relative`},
		{"file with a drive letter", "spec: deploy/v1\nenvironments: {a: {variables: {X: {file: 'C:/certs/tls.crt'}}}}\n", `file "C:/certs/tls.crt" must be relative`},
		{"file outside the folder", "spec: deploy/v1\nenvironments: {a: {variables: {X: {file: ../cert.pem}}}}\n", `file "../cert.pem" is outside the folder`},
		{"file that climbs out after a folder", "spec: deploy/v1\nenvironments: {a: {variables: {X: {file: certs/../../cert.pem}}}}\n", "is outside the folder"},
		{"file with backslashes", "spec: deploy/v1\nenvironments: {a: {variables: {X: {file: 'certs\\tls.crt'}}}}\n", "separate folders with /"},
		{"file naming the folder", "spec: deploy/v1\nenvironments: {a: {variables: {X: {file: ./}}}}\n", "names a folder"},
		{"empty variable", "spec: deploy/v1\nenvironments: {a: {variables: {X: \"\"}}}\n", "X has no value"},
		{"clear set to false", "spec: deploy/v1\nenvironments: {a: {variables: {X: {clear: false}}}}\n", "clear takes true"},
		{"clear given a string", "spec: deploy/v1\nenvironments: {a: {variables: {X: {clear: \"true\"}}}}\n", "clear takes true"},
		{"clear with no value", "spec: deploy/v1\nenvironments: {a: {variables: {X: {clear: }}}}\n", "clear takes true"},
		{"clear and ref together", "spec: deploy/v1\nenvironments: {a: {variables: {X: {clear: true, ref: Y}}}}\n", "{ clear: true }"},
		{"missing sizing", "spec: deploy/v1\nenvironments: {a: {resources: {agent: {cpu: \"1\"}}}}\n", "agent: sizing is required"},
		{"unknown sizing", "spec: deploy/v1\nenvironments: {a: {resources: {agent: {sizing: burst}}}}\n", `sizing must be fixed or auto, got "burst"`},
		{"fixed without size", "spec: deploy/v1\nenvironments: {a: {resources: {agent: {sizing: fixed}}}}\n", "agent: sizing fixed needs cpu or memory"},
		{"cpu with auto", "spec: deploy/v1\nenvironments: {a: {resources: {agent: {sizing: auto, cpu: \"1\"}}}}\n", "cpu and memory need sizing fixed"},
		{"bounds with fixed", "spec: deploy/v1\nenvironments: {a: {resources: {agent: {sizing: fixed, cpu: \"1\", max: {cpu: \"2\"}}}}}\n", "min and max need sizing auto"},
		{"unknown resources key", "spec: deploy/v1\nenvironments: {a: {resources: {agent: {sizing: fixed, cpu: \"1\", replicas: 2}}}}\n", "field replicas not found"},
		{"high availability on an ingestion entry", "spec: deploy/v1\nenvironments: {a: {resources: {ingestion: {sync: {sizing: fixed, cpu: \"1\", high_availability: true}}}}}\n", "ingestion.sync: high_availability is available only for a knowledge entry"},
		{"high availability on the agent", "spec: deploy/v1\nenvironments: {a: {resources: {agent: {sizing: fixed, cpu: \"1\", high_availability: true}}}}\n", "agent: high_availability is available only for a knowledge entry"},
		{"high availability with auto sizing", "spec: deploy/v1\nenvironments: {a: {resources: {knowledge: {docs: {sizing: auto, high_availability: true}}}}}\n", "knowledge.docs: high_availability needs sizing fixed"},
		{"empty auto bound", "spec: deploy/v1\nenvironments: {a: {resources: {ingestion: {sync: {sizing: auto, min: {}}}}}}\n", "ingestion.sync.min sets neither cpu nor memory"},
		{"resources for a model", "spec: deploy/v1\nenvironments: {a: {resources: {models: {default: {sizing: auto}}}}}\n", "resources: models: a model runs on its provider and takes no resources"},
		{"resources for an integration", "spec: deploy/v1\nenvironments: {a: {resources: {integrations: {gh: {sizing: fixed, cpu: \"1\"}}}}}\n", "resources: integrations: an integration runs on its provider and takes no resources"},
		{"unknown overlap policy", "spec: deploy/v1\nenvironments: {a: {ingestion: {sync: {overlap: queue}}}}\n", `ingestion: sync: overlap is "queue", expected one of skip, allow, replace`},
		{"timeout that is not a duration", "spec: deploy/v1\nenvironments: {a: {ingestion: {sync: {timeout: forever}}}}\n", `ingestion: sync: timeout "forever" is not a duration`},
		{"zero timeout", "spec: deploy/v1\nenvironments: {a: {ingestion: {sync: {timeout: 0s}}}}\n", `timeout "0s" must be a positive whole number of seconds`},
		{"sub-second timeout", "spec: deploy/v1\nenvironments: {a: {ingestion: {sync: {timeout: 1500ms}}}}\n", `timeout "1500ms" must be a positive whole number of seconds`},
		{"empty ingestion entry", "spec: deploy/v1\nenvironments: {a: {ingestion: {sync: {}}}}\n", "ingestion: sync sets none of schedule, overlap, or timeout"},
		{"schedules and ingestion together", "spec: deploy/v1\nenvironments: {a: {schedules: {nightly: \"0 3 * * *\"}, ingestion: {sync: {overlap: skip}}}}\n", "set schedules or ingestion, not both"},
		{"unknown ingestion key", "spec: deploy/v1\nenvironments: {a: {ingestion: {sync: {retries: 3}}}}\n", "field retries not found"},
		{"environment name with spaces", "spec: deploy/v1\nenvironments: {\" a\": {}}\n", "no surrounding spaces"},
		{"two documents", "spec: deploy/v1\nenvironments: {a: {}}\n---\nspec: deploy/v1\n", "exactly one YAML document"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(tc.yaml)
			if !errors.Is(err, ErrInvalidDocument) {
				t.Fatalf("Parse() error = %v, want ErrInvalidDocument", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Parse() error = %q, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestParseRejectsAnOversizedDocument(t *testing.T) {
	_, err := Parse("spec: deploy/v1\n" + strings.Repeat("#", maxDocumentBytes))
	if !errors.Is(err, ErrInvalidDocument) {
		t.Fatalf("Parse() error = %v, want ErrInvalidDocument for a document over %d bytes", err, maxDocumentBytes)
	}
}

func TestParseSendsHighAvailabilityForAKnowledgeEntry(t *testing.T) {
	doc, err := Parse("spec: deploy/v1\nenvironments: {prod: {resources: {knowledge: {memory: {sizing: fixed, cpu: 500m, memory: 1Gi, high_availability: true}}}}}\n")
	if err != nil {
		t.Fatalf("Parse() error = %v, want nil", err)
	}
	got, err := json.Marshal(doc.Environments["prod"].TemplateRequest())
	if err != nil {
		t.Fatal(err)
	}
	want := `{"provisioning":{"knowledge":{"memory":{"compute":{"cpu":"500m","memory":"1Gi"},"sizing":{"mode":"fixed"},"high_availability":true}}}}`
	if string(got) != want {
		t.Errorf("TemplateRequest() = %s\nwant %s, the field astro-server reads to run the entry as a database cluster", got, want)
	}
}

func TestParseTimeoutAcceptsWholeSecondDurations(t *testing.T) {
	cases := map[string]time.Duration{"90m": 90 * time.Minute, "6h": 6 * time.Hour, " 45s ": 45 * time.Second, "1h30m": 90 * time.Minute}
	for in, want := range cases {
		got, err := ParseTimeout(in)
		if err != nil {
			t.Fatalf("ParseTimeout(%q) error = %v, want nil", in, err)
		}
		if got != want {
			t.Errorf("ParseTimeout(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestParseStillSendsSchedulesForAnEnvironmentWithoutIngestion(t *testing.T) {
	doc, err := Parse("spec: deploy/v1\nenvironments:\n  a:\n    schedules: { nightly: \"0 3 * * *\" }\n")
	if err != nil {
		t.Fatalf("Parse() error = %v, want nil", err)
	}
	got, err := json.Marshal(doc.Environments["a"].TemplateRequest())
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	if want := `{"schedules":{"nightly":"0 3 * * *"}}`; string(got) != want {
		t.Errorf("TemplateRequest() = %s, want %s so files written before ingestion keep deploying", got, want)
	}
}

func TestParseSendsClearForAClearedVariable(t *testing.T) {
	env := parseEnvironment(t, "{ ONCALL_TEAM: { clear: true }, LOG_LEVEL: info }")
	got, err := json.Marshal(env.TemplateRequest().Variables)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	if want := `{"LOG_LEVEL":{"value":"info"},"ONCALL_TEAM":{"clear":true}}`; string(got) != want {
		t.Errorf("TemplateRequest().Variables = %s\nwant %s\n(the server drops a stored value only when the request names the variable with clear)", got, want)
	}
}
