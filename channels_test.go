package spec

import (
	"encoding/json"
	"strings"
	"testing"
)

func channelsSpec(t *testing.T, channels string) (*AstroSpec, error) {
	t.Helper()
	return ParseSpecBytes([]byte(`spec: blueprint/v1
name: probe
agent:
  image: example/agent:1
` + channels))
}

func TestAnAgentWithoutChannelsDeclaresNone(t *testing.T) {
	parsed, err := channelsSpec(t, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.Agent.Channels) != 0 {
		t.Errorf("a spec with no agent.channels parsed %d channels", len(parsed.Agent.Channels))
	}
}

func TestAgentChannelsParseInOrderWithTheirDescriptions(t *testing.T) {
	parsed, err := channelsSpec(t, `  channels:
    - name: github.issue.investigate
      description: Investigates a new GitHub issue.
    - name: notes_summarize-v2
`)
	if err != nil {
		t.Fatal(err)
	}
	want := []Channel{
		{Name: "github.issue.investigate", Description: "Investigates a new GitHub issue."},
		{Name: "notes_summarize-v2"},
	}
	if len(parsed.Agent.Channels) != len(want) {
		t.Fatalf("parsed %+v, want %+v", parsed.Agent.Channels, want)
	}
	for i := range want {
		if parsed.Agent.Channels[i] != want[i] {
			t.Errorf("channel %d is %+v, want %+v; order matters because the sidecar keeps the first entry for a name", i, parsed.Agent.Channels[i], want[i])
		}
	}
}

func TestAgentChannelsRejectInvalidEntries(t *testing.T) {
	cases := map[string]struct {
		yaml    string
		wantErr string
	}{
		"missing name": {
			yaml:    "  channels:\n    - description: No name\n",
			wantErr: "agent.channels[0].name",
		},
		"uppercase name": {
			yaml:    "  channels:\n    - name: GitHub.Issue\n",
			wantErr: "agent.channels[0].name: \"GitHub.Issue\" must be lowercase",
		},
		"name starting with a dot": {
			yaml:    "  channels:\n    - name: .hidden\n",
			wantErr: "agent.channels[0].name",
		},
		"name with a space": {
			yaml:    "  channels:\n    - name: \"issue triage\"\n",
			wantErr: "agent.channels[0].name",
		},
		"name over 128 characters": {
			yaml:    "  channels:\n    - name: " + strings.Repeat("a", 129) + "\n",
			wantErr: "agent.channels[0].name",
		},
		"reserved agent prefix": {
			yaml:    "  channels:\n    - name: agent.probe\n",
			wantErr: "agent.channels[0].name: \"agent.probe\" uses the reserved prefix \"agent.\"",
		},
		"duplicate name": {
			yaml:    "  channels:\n    - name: triage\n    - name: triage\n",
			wantErr: "agent.channels[1].name: \"triage\" is listed twice",
		},
		"description over 500 characters": {
			yaml:    "  channels:\n    - name: triage\n      description: " + strings.Repeat("a", 501) + "\n",
			wantErr: "agent.channels[0].description: must be at most 500 characters",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := channelsSpec(t, tc.yaml)
			if err == nil {
				t.Fatalf("spec parsed, want an error containing %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error %q does not contain %q", err, tc.wantErr)
			}
		})
	}
}

func TestAChannelAtTheLengthLimitsIsAccepted(t *testing.T) {
	_, err := channelsSpec(t, "  channels:\n    - name: "+strings.Repeat("a", 128)+"\n      description: "+strings.Repeat("é", 500)+"\n")
	if err != nil {
		t.Errorf("a 128-character name and a 500-character description were refused: %v", err)
	}
}

func TestSchema_AgentChannelsDeclareTheNamePatternAndAWholeDescription(t *testing.T) {
	var doc map[string]any
	if err := json.Unmarshal(astroSchema, &doc); err != nil {
		t.Fatalf("unmarshal embedded schema: %v", err)
	}
	agent := doc["properties"].(map[string]any)["agent"].(map[string]any)["properties"].(map[string]any)
	channels, ok := agent["channels"].(map[string]any)
	if !ok {
		t.Fatal("agent.channels missing from the generated schema; regenerate it with go run ./cmd/generate-schema")
	}
	name := channels["items"].(map[string]any)["properties"].(map[string]any)["name"].(map[string]any)
	if got := name["pattern"]; got != validChannelName.String() {
		t.Errorf("schema pattern is %v, want the parser's %q so editors and the parser agree", got, validChannelName.String())
	}
	if desc, _ := name["description"].(string); !strings.Contains(desc, "Names starting with agent. are reserved") {
		t.Errorf("agent.channels[].name description %q is cut short; a comma in the tag truncates it", desc)
	}
}

func TestValidateChannelsAppliesTheParseRulesToADecodedSpec(t *testing.T) {
	if err := ValidateChannels([]Channel{{Name: "github.issue.investigate"}}); err != nil {
		t.Errorf("a valid channel was refused: %v", err)
	}
	err := ValidateChannels([]Channel{{Name: "agent.probe"}})
	if err == nil || !strings.Contains(err.Error(), `uses the reserved prefix "agent."`) {
		t.Errorf("ValidateChannels(agent.probe) = %v, want the reserved-prefix error a server gets for a spec it decoded itself", err)
	}
}

func TestAgentJobsIsNoLongerRead(t *testing.T) {
	parsed, err := channelsSpec(t, "  jobs:\n    - name: triage\n")
	if err != nil {
		t.Fatalf("ParseSpecBytes() error = %v", err)
	}
	if len(parsed.Agent.Channels) != 0 {
		t.Errorf("Agent.Channels = %v, want none because agent.jobs was renamed to agent.channels with no alias", parsed.Agent.Channels)
	}
}
