package spec

import (
	"encoding/json"
	"strings"
	"testing"
)

func abilitiesSpec(t *testing.T, abilities string) (*AstroSpec, error) {
	t.Helper()
	return ParseSpecBytes([]byte(`spec: blueprint/v1
name: probe
agent:
  image: example/agent:1
` + abilities))
}

func TestAnAgentWithoutAbilitiesDeclaresNone(t *testing.T) {
	parsed, err := abilitiesSpec(t, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.Agent.Abilities) != 0 {
		t.Errorf("a spec with no agent.abilities parsed %d abilities", len(parsed.Agent.Abilities))
	}
}

func TestAgentAbilitiesParseInOrderWithTheirDescriptions(t *testing.T) {
	parsed, err := abilitiesSpec(t, `  abilities:
    - name: github.issue.investigate
      description: Investigates a new GitHub issue.
    - name: notes_summarize-v2
`)
	if err != nil {
		t.Fatal(err)
	}
	want := []Ability{
		{Name: "github.issue.investigate", Description: "Investigates a new GitHub issue."},
		{Name: "notes_summarize-v2"},
	}
	if len(parsed.Agent.Abilities) != len(want) {
		t.Fatalf("parsed %+v, want %+v", parsed.Agent.Abilities, want)
	}
	for i := range want {
		if parsed.Agent.Abilities[i] != want[i] {
			t.Errorf("ability %d is %+v, want %+v; order matters because the sidecar keeps the first entry for a name", i, parsed.Agent.Abilities[i], want[i])
		}
	}
}

func TestAgentAbilitiesRejectInvalidEntries(t *testing.T) {
	cases := map[string]struct {
		yaml    string
		wantErr string
	}{
		"missing name": {
			yaml:    "  abilities:\n    - description: No name\n",
			wantErr: "agent.abilities[0].name",
		},
		"uppercase name": {
			yaml:    "  abilities:\n    - name: GitHub.Issue\n",
			wantErr: "agent.abilities[0].name: \"GitHub.Issue\" must be lowercase",
		},
		"name starting with a dot": {
			yaml:    "  abilities:\n    - name: .hidden\n",
			wantErr: "agent.abilities[0].name",
		},
		"name with a space": {
			yaml:    "  abilities:\n    - name: \"issue triage\"\n",
			wantErr: "agent.abilities[0].name",
		},
		"name over 128 characters": {
			yaml:    "  abilities:\n    - name: " + strings.Repeat("a", 129) + "\n",
			wantErr: "agent.abilities[0].name",
		},
		"reserved agent prefix": {
			yaml:    "  abilities:\n    - name: agent.probe\n",
			wantErr: "agent.abilities[0].name: \"agent.probe\" uses the reserved prefix \"agent.\"",
		},
		"duplicate name": {
			yaml:    "  abilities:\n    - name: triage\n    - name: triage\n",
			wantErr: "agent.abilities[1].name: \"triage\" is listed twice",
		},
		"description over 500 characters": {
			yaml:    "  abilities:\n    - name: triage\n      description: " + strings.Repeat("a", 501) + "\n",
			wantErr: "agent.abilities[0].description: must be at most 500 characters",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := abilitiesSpec(t, tc.yaml)
			if err == nil {
				t.Fatalf("spec parsed, want an error containing %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error %q does not contain %q", err, tc.wantErr)
			}
		})
	}
}

func TestAnAbilityAtTheLengthLimitsIsAccepted(t *testing.T) {
	_, err := abilitiesSpec(t, "  abilities:\n    - name: "+strings.Repeat("a", 128)+"\n      description: "+strings.Repeat("é", 500)+"\n")
	if err != nil {
		t.Errorf("a 128-character name and a 500-character description were refused: %v", err)
	}
}

func TestSchema_AgentAbilitiesDeclareTheNamePatternAndAWholeDescription(t *testing.T) {
	var doc map[string]any
	if err := json.Unmarshal(astroSchema, &doc); err != nil {
		t.Fatalf("unmarshal embedded schema: %v", err)
	}
	agent := doc["properties"].(map[string]any)["agent"].(map[string]any)["properties"].(map[string]any)
	abilities, ok := agent["abilities"].(map[string]any)
	if !ok {
		t.Fatal("agent.abilities missing from the generated schema; regenerate it with go run ./cmd/generate-schema")
	}
	name := abilities["items"].(map[string]any)["properties"].(map[string]any)["name"].(map[string]any)
	if got := name["pattern"]; got != validAbilityName.String() {
		t.Errorf("schema pattern is %v, want the parser's %q so editors and the parser agree", got, validAbilityName.String())
	}
	if desc, _ := name["description"].(string); !strings.Contains(desc, "Names starting with agent. are reserved") {
		t.Errorf("agent.abilities[].name description %q is cut short; a comma in the tag truncates it", desc)
	}
}

func TestValidateAbilitiesAppliesTheParseRulesToADecodedSpec(t *testing.T) {
	if err := ValidateAbilities([]Ability{{Name: "github.issue.investigate"}}); err != nil {
		t.Errorf("a valid ability was refused: %v", err)
	}
	err := ValidateAbilities([]Ability{{Name: "agent.probe"}})
	if err == nil || !strings.Contains(err.Error(), `uses the reserved prefix "agent."`) {
		t.Errorf("ValidateAbilities(agent.probe) = %v, want the reserved-prefix error a server gets for a spec it decoded itself", err)
	}
}

func TestAgentJobsIsNoLongerRead(t *testing.T) {
	parsed, err := abilitiesSpec(t, "  jobs:\n    - name: triage\n")
	if err != nil {
		t.Fatalf("ParseSpecBytes() error = %v", err)
	}
	if len(parsed.Agent.Abilities) != 0 {
		t.Errorf("Agent.Abilities = %v, want none because agent.jobs was renamed to agent.abilities with no alias", parsed.Agent.Abilities)
	}
}
