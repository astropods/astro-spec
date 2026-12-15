package spec

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		wantErr bool
		check   func(*testing.T, *AstroSpec)
	}{
		{
			name: "minimal valid spec",
			yaml: `
spec: blueprint/v1
name: test-agent
agent:
  image: test:latest
`,
			wantErr: false,
			check: func(t *testing.T, s *AstroSpec) {
				if s.Spec != "blueprint/v1" {
					t.Errorf("Spec = %q, want %q", s.Spec, "blueprint/v1")
				}
				if s.Name != "test-agent" {
					t.Errorf("Name = %q, want %q", s.Name, "test-agent")
				}
				if s.Agent.Image != "test:latest" {
					t.Errorf("Agent.Image = %q, want %q", s.Agent.Image, "test:latest")
				}
			},
		},
		{
			name: "spec with build config",
			yaml: `
spec: blueprint/v1
name: my-agent
agent:
  build:
    context: .
    dockerfile: Dockerfile
`,
			wantErr: false,
			check: func(t *testing.T, s *AstroSpec) {
				if s.Agent.Build == nil {
					t.Fatal("Agent.Build is nil")
				}
				if s.Agent.Build.Context != "." {
					t.Errorf("Agent.Build.Context = %q, want %q", s.Agent.Build.Context, ".")
				}
				if s.Agent.Build.Dockerfile != "Dockerfile" {
					t.Errorf("Agent.Build.Dockerfile = %q, want %q", s.Agent.Build.Dockerfile, "Dockerfile")
				}
			},
		},
		{
			name: "spec with cloud providers in models and tools",
			yaml: `
spec: blueprint/v1
name: test-agent
agent:
  image: test:latest
models:
  primary:
    provider: anthropic
  backup:
    provider: openai
integrations:
  github:
    provider: github
`,
			wantErr: false,
			check: func(t *testing.T, s *AstroSpec) {
				if len(s.Models) != 2 {
					t.Fatalf("len(Models) = %d, want 2", len(s.Models))
				}
				primary, ok := s.Models["primary"]
				if !ok {
					t.Fatal("Models[primary] not found")
				}
				if primary.Provider != "anthropic" {
					t.Errorf("Models[primary].Provider = %q, want %q", primary.Provider, "anthropic")
				}
				backup, ok := s.Models["backup"]
				if !ok {
					t.Fatal("Models[backup] not found")
				}
				if backup.Provider != "openai" {
					t.Errorf("Models[backup].Provider = %q, want %q", backup.Provider, "openai")
				}
				gh, ok := s.Integrations["github"]
				if !ok {
					t.Fatal("Tools[github] not found")
				}
				if gh.Provider != "github" {
					t.Errorf("Tools[github].Provider = %q, want %q", gh.Provider, "github")
				}
			},
		},
		{
			name: "spec with knowledge stores - provider mode",
			yaml: `
spec: blueprint/v1
name: test-agent
agent:
  image: test:latest
knowledge:
  cache:
    provider: redis
  docs:
    provider: qdrant
`,
			wantErr: false,
			check: func(t *testing.T, s *AstroSpec) {
				if len(s.Knowledge) != 2 {
					t.Fatalf("len(Knowledge) = %d, want 2", len(s.Knowledge))
				}
				cache, ok := s.Knowledge["cache"]
				if !ok {
					t.Fatal("Knowledge[cache] not found")
				}
				if cache.Provider != "redis" {
					t.Errorf("Knowledge[cache].Provider = %q, want %q", cache.Provider, "redis")
				}
				// Provider mode: container should be nil
				if cache.Container != nil {
					t.Error("Knowledge[cache].Container should be nil in provider mode")
				}
				// ResolvedContainer should fill in image from registry
				rc := cache.ResolvedContainer()
				if rc.Image != "redis:7-alpine" {
					t.Errorf("Knowledge[cache].ResolvedContainer().Image = %q, want %q", rc.Image, "redis:7-alpine")
				}
				docs, ok := s.Knowledge["docs"]
				if !ok {
					t.Fatal("Knowledge[docs] not found")
				}
				// qdrant provider has a MountPath, so ResolvedContainer derives Persistent=true.
				dc := docs.ResolvedContainer()
				if !dc.Persistent {
					t.Error("Knowledge[docs].ResolvedContainer().Persistent = false, want true (qdrant has MountPath)")
				}
			},
		},
		{
			name: "spec with knowledge stores - container mode",
			yaml: `
spec: blueprint/v1
name: test-agent
agent:
  image: test:latest
knowledge:
  custom_store:
    container:
      image: my-store:latest
      port: 5000
      environment:
        STORE_PASSWORD: secret
`,
			wantErr: false,
			check: func(t *testing.T, s *AstroSpec) {
				store, ok := s.Knowledge["custom_store"]
				if !ok {
					t.Fatal("Knowledge[custom_store] not found")
				}
				if store.Provider != "" {
					t.Errorf("Knowledge[custom_store].Provider = %q, want empty", store.Provider)
				}
				if store.Container == nil {
					t.Fatal("Knowledge[custom_store].Container is nil")
				}
				if store.Container.Image != "my-store:latest" {
					t.Errorf("Container.Image = %q, want %q", store.Container.Image, "my-store:latest")
				}
				rc := store.ResolvedContainer()
				if rc.Port != 5000 {
					t.Errorf("ResolvedContainer().Port = %d, want 5000", rc.Port)
				}
			},
		},
		{
			name: "spec with models - provider mode",
			yaml: `
spec: blueprint/v1
name: test-agent
agent:
  image: test:latest
models:
  llm:
    provider: anthropic
`,
			wantErr: false,
			check: func(t *testing.T, s *AstroSpec) {
				if len(s.Models) != 1 {
					t.Fatalf("len(Models) = %d, want 1", len(s.Models))
				}
				llm, ok := s.Models["llm"]
				if !ok {
					t.Fatal("Models[llm] not found")
				}
				if llm.Provider != "anthropic" {
					t.Errorf("Models[llm].Provider = %q, want %q", llm.Provider, "anthropic")
				}
			},
		},
		{
			name: "spec with ingestion",
			yaml: `
spec: blueprint/v1
name: test-agent
agent:
  image: test:latest
ingestion:
  docs-sync:
    container:
      image: my-ingest-worker:latest
      environment:
        SOURCE_REPO: owner/repo
    trigger:
      type: schedule
`,
			wantErr: false,
			check: func(t *testing.T, s *AstroSpec) {
				if len(s.Ingestion) != 1 {
					t.Fatalf("len(Ingestion) = %d, want 1", len(s.Ingestion))
				}
				ing, ok := s.Ingestion["docs-sync"]
				if !ok {
					t.Fatal("Ingestion[docs-sync] not found")
				}
				if ing.Container.Image != "my-ingest-worker:latest" {
					t.Errorf("Ingestion[docs-sync].Container.Image = %q, want %q", ing.Container.Image, "my-ingest-worker:latest")
				}
				if ing.Container.Environment["SOURCE_REPO"] != "owner/repo" {
					t.Errorf("Ingestion[docs-sync].Container.Environment[SOURCE_REPO] = %q, want %q", ing.Container.Environment["SOURCE_REPO"], "owner/repo")
				}
				if ing.Trigger.Type != "schedule" {
					t.Errorf("Ingestion[docs-sync].Trigger.Type = %q, want %q", ing.Trigger.Type, "schedule")
				}
			},
		},
		{
			name: "spec with dev section",
			yaml: `
spec: blueprint/v1
name: test-agent
agent:
  image: test:latest
dev:
  interfaces:
    frontend:
      port: 3000
    messaging:
      adapters: [slack, web]
  schedules:
    docs-sync: "0 */4 * * *"
`,
			wantErr: false,
			check: func(t *testing.T, s *AstroSpec) {
				if s.Dev == nil {
					t.Fatal("Dev is nil")
				}
				if s.Dev.Interfaces == nil {
					t.Fatal("Dev.Interfaces is nil")
				}
				if s.Dev.Interfaces.Frontend == nil {
					t.Fatal("Dev.Interfaces.Frontend is nil")
				}
				if s.Dev.Interfaces.Frontend.Port != 3000 {
					t.Errorf("Dev.Interfaces.Frontend.Port = %d, want 3000", s.Dev.Interfaces.Frontend.Port)
				}
				if s.Dev.Interfaces.Messaging == nil {
					t.Fatal("Dev.Interfaces.Messaging is nil")
				}
				if len(s.Dev.Interfaces.Messaging.Adapters) != 2 {
					t.Fatalf("len(Dev.Interfaces.Messaging.Adapters) = %d, want 2", len(s.Dev.Interfaces.Messaging.Adapters))
				}
				if s.Dev.Interfaces.Messaging.Adapters[0] != "slack" {
					t.Errorf("Dev.Interfaces.Messaging.Adapters[0] = %q, want %q", s.Dev.Interfaces.Messaging.Adapters[0], "slack")
				}
				if len(s.Dev.Schedules) != 1 {
					t.Fatalf("len(Dev.Schedules) = %d, want 1", len(s.Dev.Schedules))
				}
				if s.Dev.Schedules["docs-sync"] != "0 */4 * * *" {
					t.Errorf("Dev.Schedules[docs-sync] = %q, want %q", s.Dev.Schedules["docs-sync"], "0 */4 * * *")
				}
			},
		},
		{
			name: "spec with legacy dev interfaces (string array)",
			yaml: `
spec: blueprint/v1
name: test-agent
agent:
  image: test:latest
dev:
  interfaces: [slack, web]
`,
			wantErr: false,
			check: func(t *testing.T, s *AstroSpec) {
				if s.Dev == nil {
					t.Fatal("Dev is nil")
				}
				if s.Dev.Interfaces == nil {
					t.Fatal("Dev.Interfaces is nil")
				}
				if s.Dev.Interfaces.Frontend != nil {
					t.Error("Dev.Interfaces.Frontend should be nil for legacy format")
				}
				if s.Dev.Interfaces.Messaging == nil {
					t.Fatal("Dev.Interfaces.Messaging is nil")
				}
				if len(s.Dev.Interfaces.Messaging.Adapters) != 2 {
					t.Fatalf("len(Dev.Interfaces.Messaging.Adapters) = %d, want 2", len(s.Dev.Interfaces.Messaging.Adapters))
				}
				if s.Dev.Interfaces.Messaging.Adapters[0] != "slack" {
					t.Errorf("Adapters[0] = %q, want %q", s.Dev.Interfaces.Messaging.Adapters[0], "slack")
				}
				if s.Dev.Interfaces.Messaging.Adapters[1] != "web" {
					t.Errorf("Adapters[1] = %q, want %q", s.Dev.Interfaces.Messaging.Adapters[1], "web")
				}
			},
		},
		{
			name: "spec with custom provider",
			yaml: `
spec: blueprint/v1
name: test-agent
meta:
  description: test
agent:
  image: test:latest
providers:
  my-service:
    scope: [integrations]
    variables:
      - name: MY_SERVICE_API_KEY
        datatype: string
        secret: true
        description: API key for my-service
      - name: MY_SERVICE_SECRET
        datatype: string
        secret: true
        description: Shared secret
        optional: true
`,
			wantErr: false,
			check: func(t *testing.T, s *AstroSpec) {
				if len(s.Providers) != 1 {
					t.Fatalf("len(Providers) = %d, want 1", len(s.Providers))
				}
				prov, ok := s.Providers["my-service"]
				if !ok {
					t.Fatal("Providers[my-service] not found")
				}
				if len(prov.Scope) != 1 || prov.Scope[0] != "integrations" {
					t.Errorf("Scope = %v, want [integrations]", prov.Scope)
				}
				if len(prov.Variables) != 2 {
					t.Fatalf("len(Variables) = %d, want 2", len(prov.Variables))
				}
				if prov.Variables[0].Name != "MY_SERVICE_API_KEY" {
					t.Errorf("Variables[0].Name = %q, want MY_SERVICE_API_KEY", prov.Variables[0].Name)
				}
				if prov.Variables[0].Description != "API key for my-service" {
					t.Errorf("Variables[0].Description = %q", prov.Variables[0].Description)
				}
				if !prov.Variables[1].Optional {
					t.Error("Variables[1].Optional = false, want true")
				}
			},
		},
		{
			name:    "invalid yaml",
			yaml:    `invalid: [yaml`,
			wantErr: true,
		},
		{
			name: "unquoted @ in name gives helpful error",
			yaml: `
spec: blueprint/v1
name: @pirates/my-agent
agent:
  image: test:latest
`,
			wantErr: true,
			check: func(t *testing.T, _ *AstroSpec) {
				t.Error("should not reach check on error case")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec, err := Parse([]byte(tt.yaml))
			if (err != nil) != tt.wantErr {
				t.Errorf("Parse() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if tt.wantErr && err != nil {
				// Check for helpful error on unquoted @ case
				if tt.name == "unquoted @ in name gives helpful error" {
					if !strings.Contains(err.Error(), "must be quoted") {
						t.Errorf("expected helpful error about quoting @, got: %v", err)
					}
				}
			}
			if !tt.wantErr && tt.check != nil {
				tt.check(t, spec)
			}
		})
	}
}

func TestContainer_HasMessaging(t *testing.T) {
	tests := []struct {
		name       string
		interfaces *Interfaces
		want       bool
	}{
		{"nil interfaces (backward compat)", nil, true},
		{"messaging true", &Interfaces{Messaging: true}, true},
		{"messaging false", &Interfaces{Messaging: false}, false},
		{"frontend only", &Interfaces{Frontend: Frontend{Enabled: true}}, false},
		{"both enabled", &Interfaces{Frontend: Frontend{Enabled: true}, Messaging: true}, true},
		{"empty interfaces", &Interfaces{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := Container{Interfaces: tt.interfaces}
			if got := c.HasMessaging(); got != tt.want {
				t.Errorf("HasMessaging() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestContainer_HasFrontend(t *testing.T) {
	tests := []struct {
		name       string
		interfaces *Interfaces
		want       bool
	}{
		{"nil interfaces", nil, false},
		{"frontend true", &Interfaces{Frontend: Frontend{Enabled: true}}, true},
		{"frontend false", &Interfaces{}, false},
		{"messaging only", &Interfaces{Messaging: true}, false},
		{"both enabled", &Interfaces{Frontend: Frontend{Enabled: true}, Messaging: true}, true},
		{"empty interfaces", &Interfaces{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := Container{Interfaces: tt.interfaces}
			if got := c.HasFrontend(); got != tt.want {
				t.Errorf("HasFrontend() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestParseSpec_Validation(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name: "missing spec version",
			yaml: `
name: test-agent
agent:
  image: test:latest
`,
			wantErr: "spec version is required",
		},
		{
			name: "missing agent name",
			yaml: `
spec: blueprint/v1
agent:
  image: test:latest
`,
			wantErr: "agent name is required",
		},
		{
			name: "missing container config",
			yaml: `
spec: blueprint/v1
name: test-agent
`,
			wantErr: "agent.build or agent.image is required",
		},
		{
			name: "valid spec passes validation",
			yaml: `
spec: blueprint/v1
name: test-agent
agent:
  image: test:latest
`,
			wantErr: "",
		},
		{
			name: "knowledge with both provider and container",
			yaml: `
spec: blueprint/v1
name: test-agent
agent:
  image: test:latest
knowledge:
  docs:
    provider: qdrant
    container:
      image: qdrant/qdrant:latest
`,
			wantErr: "provider and container are mutually exclusive",
		},
		{
			name: "knowledge with neither provider nor container",
			yaml: `
spec: blueprint/v1
name: test-agent
agent:
  image: test:latest
knowledge:
  docs: {}
`,
			wantErr: "either provider or container is required",
		},
		{
			name: "model with both provider and container",
			yaml: `
spec: blueprint/v1
name: test-agent
agent:
  image: test:latest
models:
  llm:
    provider: anthropic
    container:
      image: my-model:latest
`,
			wantErr: `model "llm": container is not supported`,
		},
		{
			name: "model without provider",
			yaml: `
spec: blueprint/v1
name: test-agent
agent:
  image: test:latest
models:
  llm: {}
`,
			wantErr: `model "llm": provider is required`,
		},
		{
			name: "valid model with provider",
			yaml: `
spec: blueprint/v1
name: test-agent
agent:
  image: test:latest
models:
  llm:
    provider: anthropic
`,
			wantErr: "",
		},
		{
			name: "integration with both provider and container",
			yaml: `
spec: blueprint/v1
name: test-agent
agent:
  image: test:latest
integrations:
  gh:
    provider: github
    container:
      image: tool:latest
`,
			wantErr: `integration "gh": container is not supported`,
		},
		{
			name: "integration without provider",
			yaml: `
spec: blueprint/v1
name: test-agent
agent:
  image: test:latest
integrations:
  empty: {}
`,
			wantErr: `integration "empty": provider is required`,
		},
		{
			name: "custom provider without variables rejected",
			yaml: `
spec: blueprint/v1
name: test-agent
meta:
  description: test
agent:
  image: test:latest
providers:
  my-service:
    scope: [integrations]
    variables: []
`,
			wantErr: "variables is required and must contain at least one entry",
		},
		{
			name: "valid cloud model provider",
			yaml: `
spec: blueprint/v1
name: test-agent
agent:
  image: test:latest
models:
  anthropic:
    provider: anthropic
`,
			wantErr: "",
		},
		{
			name: "valid cloud integration provider",
			yaml: `
spec: blueprint/v1
name: test-agent
agent:
  image: test:latest
integrations:
  github:
    provider: github
`,
			wantErr: "",
		},
		// Fix 1: agent.image and agent.build are mutually exclusive
		{
			name: "agent with both image and build rejected",
			yaml: `
spec: blueprint/v1
name: test-agent
agent:
  image: test:latest
  build:
    context: .
    dockerfile: Dockerfile
`,
			wantErr: "image and build are mutually exclusive",
		},
		{
			name: "integration with only a container build rejected",
			yaml: `
spec: blueprint/v1
name: test-agent
agent:
  image: test:latest
integrations:
  mytool:
    container:
      build:
        context: .
        dockerfile: Dockerfile
`,
			wantErr: `integration "mytool": container is not supported`,
		},
		{
			name: "model with only a container image rejected",
			yaml: `
spec: blueprint/v1
name: test-agent
agent:
  image: test:latest
models:
  embedder:
    container:
      image: my-model:latest
      port: 8000
`,
			wantErr: `model "embedder": container is not supported`,
		},
		{
			name: "model with both models and model rejected",
			yaml: `
spec: blueprint/v1
name: test-agent
agent:
  image: test:latest
models:
  llm:
    provider: anthropic
    model: claude-sonnet-4-6
    models:
      - claude-sonnet-4-6
      - claude-haiku-4-5
`,
			wantErr: "models and model are mutually exclusive",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Write yaml to temp file
			tmpDir := t.TempDir()
			tmpFile := filepath.Join(tmpDir, "astropods.yml")
			if err := os.WriteFile(tmpFile, []byte(tt.yaml), 0644); err != nil {
				t.Fatalf("failed to write temp file: %v", err)
			}

			_, err := ParseSpec(tmpFile)
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("ParseSpec() unexpected error = %v", err)
				}
			} else {
				if err == nil {
					t.Errorf("ParseSpec() expected error containing %q, got nil", tt.wantErr)
				} else if !contains(err.Error(), tt.wantErr) {
					t.Errorf("ParseSpec() error = %q, want error containing %q", err.Error(), tt.wantErr)
				}
			}
		})
	}
}

func TestParseFile(t *testing.T) {
	yaml := `
spec: blueprint/v1
name: file-test
agent:
  image: test:latest
`
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "astropods.yml")
	if err := os.WriteFile(tmpFile, []byte(yaml), 0644); err != nil {
		t.Fatalf("failed to write temp file: %v", err)
	}

	spec, err := ParseFile(tmpFile)
	if err != nil {
		t.Fatalf("ParseFile() error = %v", err)
	}
	if spec.Name != "file-test" {
		t.Errorf("Name = %q, want %q", spec.Name, "file-test")
	}
}

func TestParseFile_NotFound(t *testing.T) {
	_, err := ParseFile("/nonexistent/path/astropods.yml")
	if err == nil {
		t.Error("ParseFile() expected error for nonexistent file, got nil")
	}
}

func TestParseString(t *testing.T) {
	yaml := `
spec: blueprint/v1
name: string-test
agent:
  image: test:latest
`
	spec, err := ParseString(yaml)
	if err != nil {
		t.Fatalf("ParseString() error = %v", err)
	}
	if spec.Name != "string-test" {
		t.Errorf("Name = %q, want %q", spec.Name, "string-test")
	}
}

func TestSlackConfig(t *testing.T) {
	boolPtr := func(v bool) *bool { return &v }

	tests := []struct {
		name string
		dev  *Dev
		want *SlackAdapterConfig
	}{
		{"nil dev", nil, nil},
		{"no interfaces", &Dev{}, nil},
		{"no messaging", &Dev{Interfaces: &DevInterfaces{}}, nil},
		{"no slack config", &Dev{Interfaces: &DevInterfaces{Messaging: &DevMessaging{Adapters: []string{"slack"}}}}, nil},
		{"empty reactions", &Dev{Interfaces: &DevInterfaces{Messaging: &DevMessaging{
			Slack: &SlackAdapterConfig{ActionableReactions: []string{}},
		}}}, &SlackAdapterConfig{ActionableReactions: []string{}}},
		{"configured reactions", &Dev{Interfaces: &DevInterfaces{Messaging: &DevMessaging{
			Slack: &SlackAdapterConfig{ActionableReactions: []string{"ticket", "bug"}},
		}}}, &SlackAdapterConfig{ActionableReactions: []string{"ticket", "bug"}}},
		{"full config", &Dev{Interfaces: &DevInterfaces{Messaging: &DevMessaging{
			Slack: &SlackAdapterConfig{
				ActionableReactions: []string{"ticket"},
				AllowedChannelIDs:   []string{"C123", "C999"},
				AllowedUserIDs:      []string{"U123", "U999"},
				ObserveChannelIDs:   []string{"C500", "C600"},
				SocketMode:          boolPtr(false),
				AutoThread:          boolPtr(true),
			},
		}}}, &SlackAdapterConfig{
			ActionableReactions: []string{"ticket"},
			AllowedChannelIDs:   []string{"C123", "C999"},
			AllowedUserIDs:      []string{"U123", "U999"},
			ObserveChannelIDs:   []string{"C500", "C600"},
			SocketMode:          boolPtr(false),
			AutoThread:          boolPtr(true),
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.dev.SlackConfig()
			if tt.want == nil {
				if got != nil {
					t.Errorf("SlackConfig() = %v, want nil", got)
				}
				return
			}
			if got == nil {
				t.Fatal("SlackConfig() = nil, want non-nil")
			}
			if len(got.ActionableReactions) != len(tt.want.ActionableReactions) {
				t.Fatalf("ActionableReactions len = %d, want %d", len(got.ActionableReactions), len(tt.want.ActionableReactions))
			}
			for i := range tt.want.ActionableReactions {
				if got.ActionableReactions[i] != tt.want.ActionableReactions[i] {
					t.Errorf("ActionableReactions[%d] = %q, want %q", i, got.ActionableReactions[i], tt.want.ActionableReactions[i])
				}
			}
			if len(got.AllowedChannelIDs) != len(tt.want.AllowedChannelIDs) {
				t.Fatalf("AllowedChannelIDs len = %d, want %d", len(got.AllowedChannelIDs), len(tt.want.AllowedChannelIDs))
			}
			for i := range tt.want.AllowedChannelIDs {
				if got.AllowedChannelIDs[i] != tt.want.AllowedChannelIDs[i] {
					t.Errorf("AllowedChannelIDs[%d] = %q, want %q", i, got.AllowedChannelIDs[i], tt.want.AllowedChannelIDs[i])
				}
			}
			if len(got.AllowedUserIDs) != len(tt.want.AllowedUserIDs) {
				t.Fatalf("AllowedUserIDs len = %d, want %d", len(got.AllowedUserIDs), len(tt.want.AllowedUserIDs))
			}
			for i := range tt.want.AllowedUserIDs {
				if got.AllowedUserIDs[i] != tt.want.AllowedUserIDs[i] {
					t.Errorf("AllowedUserIDs[%d] = %q, want %q", i, got.AllowedUserIDs[i], tt.want.AllowedUserIDs[i])
				}
			}
			if len(got.ObserveChannelIDs) != len(tt.want.ObserveChannelIDs) {
				t.Fatalf("ObserveChannelIDs len = %d, want %d", len(got.ObserveChannelIDs), len(tt.want.ObserveChannelIDs))
			}
			for i := range tt.want.ObserveChannelIDs {
				if got.ObserveChannelIDs[i] != tt.want.ObserveChannelIDs[i] {
					t.Errorf("ObserveChannelIDs[%d] = %q, want %q", i, got.ObserveChannelIDs[i], tt.want.ObserveChannelIDs[i])
				}
			}
			if tt.want.SocketMode != nil {
				if got.SocketMode == nil || *got.SocketMode != *tt.want.SocketMode {
					t.Errorf("SocketMode = %v, want %v", got.SocketMode, *tt.want.SocketMode)
				}
			}
			if tt.want.AutoThread != nil {
				if got.AutoThread == nil || *got.AutoThread != *tt.want.AutoThread {
					t.Errorf("AutoThread = %v, want %v", got.AutoThread, *tt.want.AutoThread)
				}
			}
		})
	}
}

func TestParseSpec_StructuredSlackConfig(t *testing.T) {
	yaml := `
spec: blueprint/v1
name: test-agent
agent:
  image: test:latest
dev:
  interfaces:
    messaging:
      adapters: [slack, web]
      slack:
        actionable_reactions: [ticket, bug]
        allowed_channel_ids: [C123, C999]
        allowed_user_ids: [U123, U999]
        observe_channel_ids: [C500, C600]
        socket_mode: false
        auto_thread: true
`
	spec, err := ParseString(yaml)
	if err != nil {
		t.Fatalf("ParseString() error = %v", err)
	}
	cfg := spec.Dev.SlackConfig()
	if cfg == nil {
		t.Fatal("SlackConfig() = nil, want non-nil")
	}
	if len(cfg.ActionableReactions) != 2 || cfg.ActionableReactions[0] != "ticket" || cfg.ActionableReactions[1] != "bug" {
		t.Errorf("ActionableReactions = %v, want [ticket bug]", cfg.ActionableReactions)
	}
	if len(cfg.AllowedChannelIDs) != 2 || cfg.AllowedChannelIDs[0] != "C123" || cfg.AllowedChannelIDs[1] != "C999" {
		t.Errorf("AllowedChannelIDs = %v, want [C123 C999]", cfg.AllowedChannelIDs)
	}
	if len(cfg.AllowedUserIDs) != 2 || cfg.AllowedUserIDs[0] != "U123" || cfg.AllowedUserIDs[1] != "U999" {
		t.Errorf("AllowedUserIDs = %v, want [U123 U999]", cfg.AllowedUserIDs)
	}
	if len(cfg.ObserveChannelIDs) != 2 || cfg.ObserveChannelIDs[0] != "C500" || cfg.ObserveChannelIDs[1] != "C600" {
		t.Errorf("ObserveChannelIDs = %v, want [C500 C600]", cfg.ObserveChannelIDs)
	}
	if cfg.SocketMode == nil || *cfg.SocketMode != false {
		t.Errorf("SocketMode = %v, want false", cfg.SocketMode)
	}
	if cfg.AutoThread == nil || *cfg.AutoThread != true {
		t.Errorf("AutoThread = %v, want true", cfg.AutoThread)
	}
	adapters := spec.Dev.MessagingAdapters()
	if len(adapters) != 2 || adapters[0] != "slack" || adapters[1] != "web" {
		t.Errorf("MessagingAdapters() = %v, want [slack web]", adapters)
	}
}

func TestParseSpec_LegacyInterfacesNoSlackConfig(t *testing.T) {
	yaml := `
spec: blueprint/v1
name: test-agent
agent:
  image: test:latest
dev:
  interfaces: [slack, web]
`
	spec, err := ParseString(yaml)
	if err != nil {
		t.Fatalf("ParseString() error = %v", err)
	}
	if spec.Dev.SlackConfig() != nil {
		t.Error("legacy format should have nil SlackConfig")
	}
	adapters := spec.Dev.MessagingAdapters()
	if len(adapters) != 2 {
		t.Fatalf("MessagingAdapters() len = %d, want 2", len(adapters))
	}
}

func TestParseSpec_StructuredNoSlackBlock(t *testing.T) {
	yaml := `
spec: blueprint/v1
name: test-agent
agent:
  image: test:latest
dev:
  interfaces:
    messaging:
      adapters: [slack]
`
	spec, err := ParseString(yaml)
	if err != nil {
		t.Fatalf("ParseString() error = %v", err)
	}
	if spec.Dev.SlackConfig() != nil {
		t.Error("structured format without slack block should have nil SlackConfig")
	}
}

func TestParseSpec_StructuredSlackConfigDefaults(t *testing.T) {
	yaml := `
spec: blueprint/v1
name: test-agent
agent:
  image: test:latest
dev:
  interfaces:
    messaging:
      adapters: [slack]
      slack:
        actionable_reactions: [ticket]
`
	spec, err := ParseString(yaml)
	if err != nil {
		t.Fatalf("ParseString() error = %v", err)
	}
	cfg := spec.Dev.SlackConfig()
	if cfg == nil {
		t.Fatal("SlackConfig() = nil, want non-nil")
	}
	if len(cfg.ActionableReactions) != 1 || cfg.ActionableReactions[0] != "ticket" {
		t.Errorf("ActionableReactions = %v, want [ticket]", cfg.ActionableReactions)
	}
	if cfg.SocketMode != nil {
		t.Errorf("SocketMode should be nil (not specified), got %v", *cfg.SocketMode)
	}
	if cfg.AutoThread != nil {
		t.Errorf("AutoThread should be nil (not specified), got %v", *cfg.AutoThread)
	}
}

// Unknown keys under dev.interfaces.messaging.slack must be captured into Extra
// and round-trip through JSON unchanged so the messaging sidecar receives them
// verbatim via SLACK_CONFIG.
func TestParseSpec_SlackConfigUnknownKeysPassthrough(t *testing.T) {
	yaml := `
spec: blueprint/v1
name: test-agent
agent:
  image: test:latest
dev:
  interfaces:
    messaging:
      adapters: [slack]
      slack:
        actionable_reactions: [ticket]
        rate_limit:
          requests_per_second: 5
          burst_size: 20
        webhook_url: https://hooks.slack.com/services/abc
        custom_flag: true
`
	spec, err := ParseString(yaml)
	if err != nil {
		t.Fatalf("ParseString() error = %v", err)
	}
	cfg := spec.Dev.SlackConfig()
	if cfg == nil {
		t.Fatal("SlackConfig() = nil, want non-nil")
	}
	if len(cfg.Extra) != 3 {
		t.Fatalf("Extra len = %d, want 3 (rate_limit, webhook_url, custom_flag); got keys: %v", len(cfg.Extra), cfg.Extra)
	}
	if _, ok := cfg.Extra["rate_limit"]; !ok {
		t.Errorf("Extra missing rate_limit; got %v", cfg.Extra)
	}
	if cfg.Extra["webhook_url"] != "https://hooks.slack.com/services/abc" {
		t.Errorf("Extra[webhook_url] = %v", cfg.Extra["webhook_url"])
	}
	if cfg.Extra["custom_flag"] != true {
		t.Errorf("Extra[custom_flag] = %v", cfg.Extra["custom_flag"])
	}

	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("Marshal error = %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("Unmarshal error = %v", err)
	}
	if got["webhook_url"] != "https://hooks.slack.com/services/abc" {
		t.Errorf("marshalled webhook_url = %v", got["webhook_url"])
	}
	if got["custom_flag"] != true {
		t.Errorf("marshalled custom_flag = %v", got["custom_flag"])
	}
	rl, ok := got["rate_limit"].(map[string]any)
	if !ok {
		t.Fatalf("marshalled rate_limit type = %T, want map", got["rate_limit"])
	}
	if rl["requests_per_second"] != float64(5) || rl["burst_size"] != float64(20) {
		t.Errorf("marshalled rate_limit = %v", rl)
	}
	// Known field still present.
	reactions, ok := got["actionable_reactions"].([]any)
	if !ok || len(reactions) != 1 || reactions[0] != "ticket" {
		t.Errorf("marshalled actionable_reactions = %v", got["actionable_reactions"])
	}
}

func TestSecretDefaultViolations(t *testing.T) {
	s := &AstroSpec{
		Name:  "agent",
		Agent: Container{Image: "a:1"},
		Inputs: map[string]Input{
			"api_key":   {Name: "API_KEY", Secret: true, Default: "sk-secret"},
			"log_level": {Name: "LOG_LEVEL", Default: "debug"},
		},
		Providers: map[string]CustomProvider{
			"jira": {Scope: []string{"integrations"}, Variables: []Input{
				{Name: "JIRA_TOKEN", Secret: true, Default: "jira-secret"},
				{Name: "JIRA_URL", Default: "https://jira.example.com"},
			}},
		},
	}

	violations := SecretDefaultViolations(s)
	if len(violations) != 2 {
		t.Fatalf("expected 2 violations, got %d: %v", len(violations), violations)
	}

	// Clean spec should have zero violations
	clean := &AstroSpec{
		Name:  "agent",
		Agent: Container{Image: "a:1"},
		Inputs: map[string]Input{
			"api_key": {Name: "API_KEY", Secret: true}, // no default
		},
	}
	if v := SecretDefaultViolations(clean); len(v) != 0 {
		t.Errorf("expected 0 violations for clean spec, got %d: %v", len(v), v)
	}
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(substr) == 0 ||
		(len(s) > 0 && len(substr) > 0 && findSubstring(s, substr)))
}

func findSubstring(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

func TestParseSpec_GatewayModelAndBooleanConflict(t *testing.T) {
	yaml := `
spec: blueprint/v1
name: test-agent
agent:
  image: test:latest
  astro_ai_gateway: true
models:
  default:
    provider: gateway
    models: [claude-sonnet-4-6]
`
	tmp := filepath.Join(t.TempDir(), "astropods.yml")
	if err := os.WriteFile(tmp, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := ParseSpec(tmp)
	if err == nil || !strings.Contains(err.Error(), "mutually exclusive") {
		t.Fatalf("expected mutual-exclusion error, got %v", err)
	}
}

func TestParseSpec_GatewayModelValid(t *testing.T) {
	yaml := `
spec: blueprint/v1
name: test-agent
agent:
  image: test:latest
models:
  default:
    provider: gateway
    models: [claude-sonnet-4-6, gpt-4o]
`
	tmp := filepath.Join(t.TempDir(), "astropods.yml")
	if err := os.WriteFile(tmp, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := ParseSpec(tmp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !IsGatewayModelProvider(s.Models["default"].Provider) {
		t.Error("expected gateway provider on models.default")
	}
}

func TestParseAndParseSpecBytes_RejectAContainerOnAModelOrIntegration(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		wantErr string
	}{
		{
			name: "model",
			body: `
models:
  embedder:
    container:
      image: my-model:latest
      port: 8000`,
			wantErr: `model "embedder": container is not supported`,
		},
		{
			name: "integration",
			body: `
integrations:
  search:
    container:
      image: search:latest
      port: 3000`,
			wantErr: `integration "search": container is not supported`,
		},
	}
	for _, tt := range tests {
		data := []byte("spec: blueprint/v1\nname: test-agent\nagent:\n  image: test:latest\n" + tt.body + "\n")
		t.Run(tt.name+"/Parse", func(t *testing.T) {
			_, err := Parse(data)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Parse() = %v, want an error containing %q so a container entry is not dropped silently", err, tt.wantErr)
			}
		})
		t.Run(tt.name+"/ParseSpecBytes", func(t *testing.T) {
			_, err := ParseSpecBytes(data)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("ParseSpecBytes() = %v, want an error containing %q so a container entry is not dropped silently", err, tt.wantErr)
			}
		})
	}
}

func TestParseSpecBytes_RequiresAProviderOnAModelOrIntegration(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		wantErr string
	}{
		{
			name: "model",
			body: `
models:
  llm:
    models: [claude-sonnet-4-6]`,
			wantErr: `model "llm": provider is required`,
		},
		{
			name: "integration",
			body: `
integrations:
  gh: {}`,
			wantErr: `integration "gh": provider is required`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := []byte("spec: blueprint/v1\nname: test-agent\nagent:\n  image: test:latest\n" + tt.body + "\n")
			_, err := ParseSpecBytes(data)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("ParseSpecBytes() = %v, want an error containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestValidateInput_SelectDefaultMustBeOption(t *testing.T) {
	err := validateInput("x", Input{Name: "M", Datatype: "string", DisplayAs: "select", Options: []string{"a", "b"}, Default: "c"})
	if err == nil || !strings.Contains(err.Error(), "one of the declared options") {
		t.Fatalf("expected default-not-in-options error, got %v", err)
	}
	if err := validateInput("x", Input{Name: "M", Datatype: "string", DisplayAs: "select", Options: []string{"a", "b"}, Default: "a"}); err != nil {
		t.Fatalf("valid default should pass, got %v", err)
	}
}

func TestValidateInput_NameMustBeEnvVarName(t *testing.T) {
	tests := []struct {
		name    string
		wantErr bool
	}{
		{name: "SLACK_BOT_TOKEN"},
		{name: "_private"},
		{name: "apiKey2"},
		{name: "RADAR-SLACK-BOT-TOKEN", wantErr: true},
		{name: "2FA_CODE", wantErr: true},
		{name: "api.key", wantErr: true},
		{name: "API KEY", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateInput("agent.inputs[0]", Input{Name: tt.name, Datatype: "string"})
			if tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), "not a valid environment variable name") {
					t.Fatalf("validateInput(%q) = %v, want an invalid env var name error", tt.name, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("validateInput(%q) = %v, want nil", tt.name, err)
			}
		})
	}
}

func TestParseSpecBytes_IngestionRequiresContainerImageOrBuild(t *testing.T) {
	tests := []struct {
		name      string
		container string
		wantErr   bool
	}{
		{name: "image", container: "\n    container:\n      image: worker:latest"},
		{name: "build", container: "\n    container:\n      build:\n        context: .\n        dockerfile: Dockerfile"},
		{name: "empty container", container: "\n    container: {}", wantErr: true},
		{name: "no container", container: "", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			yaml := "spec: blueprint/v1\nname: test-agent\nagent:\n  image: test:latest\ningestion:\n  reindex:" +
				tt.container + "\n    trigger:\n      type: manual\n"
			_, err := ParseSpecBytes([]byte(yaml))
			if tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), "ingestion.reindex.container: image or build is required") {
					t.Fatalf("ParseSpecBytes with %s = %v, want a missing image or build error", tt.name, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseSpecBytes with %s = %v, want nil", tt.name, err)
			}
		})
	}
}

func TestParseSpecBytes_IngestionCompanionFlag(t *testing.T) {
	tests := []struct {
		name string
		line string
		want bool
	}{
		{name: "set true", line: "\n    companion: true", want: true},
		{name: "set false", line: "\n    companion: false", want: false},
		{name: "absent", line: "", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			yaml := "spec: blueprint/v1\nname: test-agent\nagent:\n  image: test:latest\ningestion:\n  reindex:" +
				tt.line + "\n    container:\n      image: worker:latest\n    trigger:\n      type: manual\n"
			s, err := ParseSpecBytes([]byte(yaml))
			if err != nil {
				t.Fatalf("ParseSpecBytes = %v, want nil", err)
			}
			if got := s.Ingestion["reindex"].Companion; got != tt.want {
				t.Errorf("Ingestion[reindex].Companion = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestParseSpecBytes_RejectsInvalidInputNameInEverySection(t *testing.T) {
	sections := map[string]string{
		"inputs": `
inputs:
  token:
    name: BAD-NAME
    datatype: string`,
		"agent.inputs": `
agent:
  image: test:latest
  inputs:
    - name: BAD-NAME
      datatype: string`,
		"providers.variables": `
providers:
  acme:
    scope: [integrations]
    variables:
      - name: BAD-NAME
        datatype: string
integrations:
  acme:
    provider: acme`,
	}
	for section, body := range sections {
		t.Run(section, func(t *testing.T) {
			yaml := "spec: blueprint/v1\nname: test-agent\n" + body + "\n"
			if !strings.Contains(body, "agent:") {
				yaml += "agent:\n  image: test:latest\n"
			}
			_, err := ParseSpecBytes([]byte(yaml))
			if err == nil || !strings.Contains(err.Error(), `name "BAD-NAME" is not a valid environment variable name`) {
				t.Fatalf("ParseSpecBytes with a bad name in %s = %v, want an invalid env var name error", section, err)
			}
		})
	}
}

func TestDeprecationWarnings_AIGatewayBoolean(t *testing.T) {
	if got := DeprecationWarnings(&AstroSpec{}); len(got) != 0 {
		t.Errorf("no deprecations expected, got %v", got)
	}
	w := DeprecationWarnings(&AstroSpec{Agent: Container{AIGateway: true}})
	if len(w) != 1 || !strings.Contains(w[0], "provider: gateway") {
		t.Errorf("expected astro_ai_gateway deprecation warning, got %v", w)
	}
}

func TestUnsupportedSpecVersionParsesAndWarns(t *testing.T) {
	for _, tt := range []struct {
		version string
		warn    bool
	}{
		{version: "blueprint/v1"},
		{version: "package/v1", warn: true},
		{version: "astro/v1", warn: true},
	} {
		t.Run(tt.version, func(t *testing.T) {
			s, err := ParseSpecBytes([]byte("spec: " + tt.version + "\nname: weekly-digest\nagent:\n  image: test:latest\n"))
			if err != nil {
				t.Fatalf("spec: %s must still parse until a future release rejects it, got %v", tt.version, err)
			}
			w := DeprecationWarnings(s)
			if !tt.warn {
				if len(w) != 0 {
					t.Errorf("spec: %s is supported, want no warnings, got %v", tt.version, w)
				}
				return
			}
			want := "spec: " + tt.version + " is not a supported version and will stop working in a future release of ast; change it to spec: blueprint/v1"
			if len(w) != 1 || w[0] != want {
				t.Errorf("want the one warning %q, got %v", want, w)
			}
		})
	}
}

func TestDistributedStillParsesAndWarnsAsDeprecated(t *testing.T) {
	s, err := Parse([]byte("spec: blueprint/v1\nname: multi\nagent:\n  image: agent:latest\n  distributed: true\n"))
	if err != nil {
		t.Fatalf("a blueprint that still sets agent.distributed must parse, got %v", err)
	}
	w := DeprecationWarnings(s)
	if len(w) != 1 || !strings.Contains(w[0], "agent.distributed") {
		t.Errorf("want one agent.distributed deprecation warning, got %v", w)
	}
}

func TestSchemaStillAcceptsDistributed(t *testing.T) {
	var doc struct {
		Properties map[string]struct {
			Properties map[string]struct {
				Description string `json:"description"`
			} `json:"properties"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(Schema(), &doc); err != nil {
		t.Fatalf("parse embedded schema: %v", err)
	}
	prop, ok := doc.Properties["agent"].Properties["distributed"]
	if !ok {
		t.Fatal("agent rejects unknown keys, so dropping distributed from the schema fails every push of an older blueprint")
	}
	if !strings.HasPrefix(prop.Description, "Deprecated") {
		t.Errorf("distributed description should mark it deprecated, got %q", prop.Description)
	}
}

func TestParseSpec_RejectsAnInvalidName(t *testing.T) {
	body := func(name string) string {
		return "spec: blueprint/v1\nname: " + name + "\nagent:\n  image: agent:latest\n"
	}
	tests := []struct {
		name     string
		specName string
		wantErr  string
	}{
		{name: "plain name", specName: "hackernews-sleuth"},
		{name: "account prefix", specName: `"@matt/hackernews-sleuth"`},
		// A slash with no @ is not a prefix, so it stays part of the name. Left
		// unchecked it reached the registry as part of an ECR repository path.
		{name: "slash without the at sign", specName: "matt/hackernews-sleuth", wantErr: "is invalid"},
		{name: "uppercase", specName: "Hackernews", wantErr: "is invalid"},
		{name: "reserved", specName: "astro", wantErr: "reserved"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "astropods.yml")
			if err := os.WriteFile(path, []byte(body(tt.specName)), 0o600); err != nil {
				t.Fatal(err)
			}

			_, err := ParseSpec(path)

			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("ParseSpec() error = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("ParseSpec() = nil error, want one containing %q", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("ParseSpec() error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestIsKnownSpecVersion(t *testing.T) {
	tests := []struct {
		version string
		want    bool
	}{
		{version: "blueprint/v1", want: true},
		{version: "package/v1"},
		{version: " blueprint/v1 ", want: true},
		{version: "banana/v9"},
		{version: ""},
	}
	for _, tt := range tests {
		t.Run(tt.version, func(t *testing.T) {
			if got := IsKnownSpecVersion(tt.version); got != tt.want {
				t.Errorf("IsKnownSpecVersion(%q) = %v, want %v", tt.version, got, tt.want)
			}
		})
	}
}

func TestParseSpecBytes(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name: "valid generated spec",
			yaml: `
spec: blueprint/v1
name: weekly-digest
agent:
  build:
    context: .
    dockerfile: Dockerfile
  interfaces:
    messaging: true
models:
  default:
    provider: gateway
    models: [claude-sonnet-4-6]
`,
		},
		{
			name: "missing spec version",
			yaml: `
name: weekly-digest
agent:
  image: test:latest
`,
			wantErr: "spec version is required",
		},
		{
			name: "missing name",
			yaml: `
spec: blueprint/v1
agent:
  image: test:latest
`,
			wantErr: "agent name is required",
		},
		{
			name: "invalid name",
			yaml: `
spec: blueprint/v1
name: -bad-name-
agent:
  image: test:latest
`,
			wantErr: "is invalid",
		},
		{
			name: "neither build nor image",
			yaml: `
spec: blueprint/v1
name: weekly-digest
agent:
  interfaces:
    messaging: true
`,
			wantErr: "agent.build or agent.image is required",
		},
		{
			name: "unparseable yaml",
			yaml: `
spec: blueprint/v1
name: weekly-digest
agent:
  build:
   context: .
    dockerfile: Dockerfile
`,
			wantErr: "failed to parse spec",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseSpecBytes([]byte(tt.yaml))
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("ParseSpecBytes() error = %v, want a parsed spec", err)
				}
				if got == nil {
					t.Fatal("ParseSpecBytes() returned no spec and no error")
				}
				return
			}
			if err == nil {
				t.Fatalf("ParseSpecBytes() accepted an invalid spec, want error containing %q", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("ParseSpecBytes() error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

// ParseSpec is the same validation over a file, so the two must agree.
func TestParseSpecBytes_MatchesParseSpec(t *testing.T) {
	const yaml = `
spec: blueprint/v1
name: weekly-digest
agent:
  image: test:latest
`
	dir := t.TempDir()
	path := filepath.Join(dir, "astropods.yml")
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}

	fromFile, fileErr := ParseSpec(path)
	fromBytes, bytesErr := ParseSpecBytes([]byte(yaml))
	if fileErr != nil || bytesErr != nil {
		t.Fatalf("ParseSpec err = %v, ParseSpecBytes err = %v, want both nil", fileErr, bytesErr)
	}
	if fromFile.Name != fromBytes.Name || fromFile.Spec != fromBytes.Spec {
		t.Errorf("ParseSpec = %+v, ParseSpecBytes = %+v, want the same spec", fromFile, fromBytes)
	}
}

func TestDevWatchDirsDefaultsToAgent(t *testing.T) {
	for name, dev := range map[string]*Dev{
		"nil dev":           nil,
		"dev with no watch": {Command: "bun --watch agent/index.ts"},
		"empty watch":       {Watch: []string{}},
	} {
		got := dev.WatchDirs()
		if len(got) != 1 || got[0] != DefaultWatchDir {
			t.Errorf("%s: WatchDirs() = %v, want [%s] so an existing agent keeps reloading", name, got, DefaultWatchDir)
		}
	}
}

func TestDevWatchDirsReturnsWhatTheSpecNames(t *testing.T) {
	dev := &Dev{Watch: []string{"agent", "src"}}

	got := dev.WatchDirs()
	if len(got) != 2 || got[0] != "agent" || got[1] != "src" {
		t.Errorf("WatchDirs() = %v, want [agent src]", got)
	}
}

func TestParseDevWatchFromYAML(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "astropods.yml")
	body := "spec: blueprint/v1\nname: probe\nagent:\n  image: alpine:3\ndev:\n  watch: [agent, src, lib]\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	s, err := ParseSpec(path)
	if err != nil {
		t.Fatalf("ParseSpec: %v", err)
	}

	got := s.Dev.WatchDirs()
	if len(got) != 3 || got[2] != "lib" {
		t.Errorf("WatchDirs() = %v, want the three directories the spec named", got)
	}
}
