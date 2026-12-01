// Package spec provides shared type definitions for the Astro platform spec (astropods.yml).
// This package is used by both astro-cli and astro-server to ensure consistent parsing.
package spec

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/invopop/jsonschema"
	"gopkg.in/yaml.v3"
)

// AstroSpec represents the complete Astro specification
type AstroSpec struct {
	Spec string `json:"spec" yaml:"spec" jsonschema:"description=Spec version. Current is blueprint/v1"`
	Name string `json:"name" yaml:"name" jsonschema:"description=Unique agent name; may be prefixed with @account/,pattern=^(@[a-z][a-z0-9-]*[a-z0-9]/)?[a-z][a-z0-9-]*[a-z0-9]$"`
	// Meta is DEPRECATED in full: its fields moved elsewhere but stay accepted so
	// existing specs still validate. The platform reads meta.description and
	// meta.tags as a fallback when a spec ships no AGENT.md.
	Meta         Meta                      `json:"meta,omitempty" yaml:"meta,omitempty" jsonschema:"description=DEPRECATED - omit. description/tags moved to the Agent Card (v1.2) but are still accepted and read as a fallback. visibility moved to the platform UI and API (v1.5)"`
	Agent        Container                 `json:"agent" yaml:"agent" jsonschema:"description=Main agent container"`
	Models       map[string]Model          `json:"models,omitempty" yaml:"models,omitempty" jsonschema:"description=Model sidecar containers"`
	Knowledge    map[string]Knowledge      `json:"knowledge,omitempty" yaml:"knowledge,omitempty" jsonschema:"description=Knowledge store containers"`
	Integrations map[string]Integration    `json:"integrations,omitempty" yaml:"integrations,omitempty" jsonschema:"description=Integration sidecar containers"`
	Providers    map[string]CustomProvider `json:"providers,omitempty" yaml:"providers,omitempty" jsonschema:"description=Custom provider definitions"`
	Inputs       map[string]Input          `json:"inputs,omitempty" yaml:"inputs,omitempty" jsonschema:"description=User-supplied inputs injected into every container"`
	Ingestion    map[string]Ingestion      `json:"ingestion,omitempty" yaml:"ingestion,omitempty" jsonschema:"description=Deprecated: use jobs and services. Data ingestion pipelines"`
	Jobs         map[string]JobSpec        `json:"jobs,omitempty" yaml:"jobs,omitempty" jsonschema:"description=Containers that run to completion on a schedule\\, at startup\\, or on demand"`
	Services     map[string]ServiceSpec    `json:"services,omitempty" yaml:"services,omitempty" jsonschema:"description=Always-on containers that serve HTTP on a port\\, such as a webhook receiver"`
	Dev          *Dev                      `json:"dev,omitempty" yaml:"dev,omitempty" jsonschema:"description=Local development overrides"`
	Sandbox      *Sandbox                  `json:"sandbox,omitempty" yaml:"sandbox,omitempty" jsonschema:"description=Declares that the agent uses a sandbox and what that sandbox contains"`
	Connections  []Connection              `json:"connections,omitempty" yaml:"connections,omitempty" jsonschema:"description=Connections the agent uses as the chatting user, after that user allows it"`

	declaredIngestion bool
}

type Connection struct {
	Provider string   `json:"provider" yaml:"provider" jsonschema:"description=Provider slug, e.g. github"`
	Scopes   []string `json:"scopes,omitempty" yaml:"scopes,omitempty" jsonschema:"description=Provider scopes the agent needs"`
	Required *bool    `json:"required,omitempty" yaml:"required,omitempty" jsonschema:"description=Whether the chat is blocked until the user allows this connection. Defaults to true"`
	Reason   string   `json:"reason" yaml:"reason" jsonschema:"description=Why the agent needs this connection, shown to the user,maxLength=120"`
}

func (c Connection) IsRequired() bool {
	return c.Required == nil || *c.Required
}

// Sandbox is RFC-1 section 9. Its presence declares that the agent uses a
// sandbox; an agent without it gets none.
type Sandbox struct {
	Toolchain string            `json:"toolchain" yaml:"toolchain" jsonschema:"description=Compilers and headers: auto or always or never,enum=auto,enum=always,enum=never"`
	Packages  []string          `json:"packages,omitempty" yaml:"packages,omitempty" jsonschema:"description=Package names from the sandbox's system package repository"`
	Python    *SandboxPython    `json:"python,omitempty" yaml:"python,omitempty" jsonschema:"description=Python interpreter and PyPI packages"`
	Node      *SandboxNode      `json:"node,omitempty" yaml:"node,omitempty" jsonschema:"description=Node interpreter and global npm packages"`
	Browser   *SandboxBrowser   `json:"browser,omitempty" yaml:"browser,omitempty" jsonschema:"description=A headless browser already installed in the sandbox"`
	Size      string            `json:"size,omitempty" yaml:"size,omitempty" jsonschema:"description=Memory size of the sandbox. large requires browser,enum=large"`
	Env       map[string]string `json:"env,omitempty" yaml:"env,omitempty" jsonschema:"description=Environment variables set for every command the sandbox runs"`
	Setup     []string          `json:"setup,omitempty" yaml:"setup,omitempty" jsonschema:"description=Shell commands run in order after every field above"`
}

type SandboxBrowser struct {
	Name string `json:"name" yaml:"name" jsonschema:"description=Playwright browser name,enum=chromium"`
}

var sandboxBrowserKeys = map[string]bool{"name": true}

func (b *SandboxBrowser) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("sandbox.browser: must be a mapping, e.g. {name: chromium}")
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if key := node.Content[i].Value; !sandboxBrowserKeys[key] {
			return fmt.Errorf("sandbox.browser.%s: not a key of sandbox.browser", key)
		}
	}

	type plain SandboxBrowser
	var decoded plain
	if err := node.Decode(&decoded); err != nil {
		return err
	}
	*b = SandboxBrowser(decoded)
	return nil
}

type SandboxPython struct {
	Version  string   `json:"version,omitempty" yaml:"version,omitempty" jsonschema:"description=Interpreter version as X.Y"`
	Packages []string `json:"packages,omitempty" yaml:"packages,omitempty" jsonschema:"description=PyPI package names installed into the workspace"`
}

type SandboxNode struct {
	Version  string   `json:"version,omitempty" yaml:"version,omitempty" jsonschema:"description=Major version as X"`
	Packages []string `json:"packages,omitempty" yaml:"packages,omitempty" jsonschema:"description=npm package names installed globally into the workspace"`
}

// reservedSandboxKeys are named in RFC-1 section 9.4. yaml.Unmarshal ignores an
// unknown key, so a spec setting one would otherwise be accepted and silently
// do nothing.
var reservedSandboxKeys = []string{"files", "classes", "tools"}

func (s *Sandbox) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("sandbox: must be a mapping")
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		key := node.Content[i].Value
		for _, reserved := range reservedSandboxKeys {
			if key == reserved {
				return fmt.Errorf("sandbox.%s: reserved, and not part of this spec version", key)
			}
		}
	}

	type plain Sandbox
	var decoded plain
	if err := node.Decode(&decoded); err != nil {
		return err
	}
	*s = Sandbox(decoded)
	return nil
}

// Meta is DEPRECATED in full. See AstroSpec.Meta. Its fields are retained as
// accepted-but-deprecated (RFC-1 §2.1 deprecates them; it does not remove them)
// so existing specs continue to parse and validate.
type Meta struct {
	// Description is DEPRECATED as of RFC-1 v1.2: moved to Agent Card (AGENT.md)
	// frontmatter. Still accepted, and read as a fallback description when no
	// Agent Card is present, so existing specs keep working.
	Description string `json:"description,omitempty" yaml:"description,omitempty" jsonschema:"description=DEPRECATED (v1.2) - moved to Agent Card frontmatter; still accepted and read as a fallback"`
	// Tags is DEPRECATED as of RFC-1 v1.2: moved to Agent Card (AGENT.md)
	// frontmatter. Still accepted, and read as a fallback when no Agent Card is
	// present.
	Tags []string `json:"tags,omitempty" yaml:"tags,omitempty" jsonschema:"description=DEPRECATED (v1.2) - moved to Agent Card frontmatter; still accepted and read as a fallback"`
	// Visibility is DEPRECATED as of RFC-1 v1.5: "Visibility is managed via the
	// platform UI and API, not the spec." Nothing reads this field — `ast push`
	// resolves visibility from --visibility, the blueprint's existing
	// server-side value, and a private default — so setting it here has no
	// effect. Still accepted so existing specs parse.
	Visibility string `json:"visibility,omitempty" yaml:"visibility,omitempty" jsonschema:"description=DEPRECATED (v1.5) and ignored - set visibility with ast push --visibility or the platform UI/API,enum=public,enum=private"`
}

// KnownSpecVersions are the values of the top-level `spec` field that the
// parser understands.
var KnownSpecVersions = []string{"blueprint/v1"}

// IsKnownSpecVersion reports whether version names a spec this parser knows.
func IsKnownSpecVersion(version string) bool {
	return slices.Contains(KnownSpecVersions, strings.TrimSpace(version))
}

// AgentCoreRuntime is the agent.annotations.runtime value that opts an agent
// into AWS Bedrock AgentCore mode.
const AgentCoreRuntime = "agentcore"

type Container struct {
	Image       string               `json:"image,omitempty" yaml:"image,omitempty"`
	Build       *BuildConfig         `json:"build,omitempty" yaml:"build,omitempty"`
	Distributed bool                 `json:"distributed,omitempty" yaml:"distributed,omitempty" jsonschema:"description=Deprecated: ignored. The replica count is set when the agent is deployed"`
	Interfaces  *Interfaces          `json:"interfaces,omitempty" yaml:"interfaces,omitempty" jsonschema:"description=Agent capabilities: frontend and/or messaging"`
	Ports       map[string]AgentPort `json:"ports,omitempty" yaml:"ports,omitempty" jsonschema:"description=Ports the agent container listens on\\, keyed by name. Each is injected as ASTRO_PORT_<NAME>"`
	Healthcheck *Healthcheck         `json:"healthcheck,omitempty" yaml:"healthcheck,omitempty"`
	Inputs      []Input              `json:"inputs,omitempty" yaml:"inputs,omitempty" jsonschema:"description=User-supplied inputs injected into the agent container"`
	Abilities   []Ability            `json:"abilities,omitempty" yaml:"abilities,omitempty" jsonschema:"description=Kinds of work other agents and room observers can send this agent a task for\\, by name. Advertised only when the agent is deployed with the mesh interface. Every agent also has agent.<name>"`
	// Annotations are agent-scoped key/value hints. Well-known key: "runtime"
	// selects the agent runtime ("agentcore" for AWS Bedrock AgentCore mode;
	// empty/absent = the default runtime).
	Annotations map[string]string `json:"annotations,omitempty" yaml:"annotations,omitempty" jsonschema:"description=Agent-scoped annotations. Well-known: runtime selects the agent runtime (e.g. agentcore)"`
	// AIGateway opts the agent into the Astro AI Gateway. DEPRECATED at the spec
	// level in favor of a model with `provider: gateway` — still honored (injects
	// ASTRO_GATEWAY_URL + ASTRO_GATEWAY_API_KEY, agent picks the model at call
	// time), but a gateway model entry also lets the deployer pick the model at
	// deploy time. The boolean and a gateway model entry are mutually exclusive.
	// (Not marked //Deprecated: so internal backward-compat reads don't trip SA1019.)
	AIGateway bool `json:"astro_ai_gateway,omitempty" yaml:"astro_ai_gateway,omitempty" jsonschema:"description=Deprecated: use a model with provider: gateway. Enables Astro AI Gateway access (injects ASTRO_GATEWAY_URL and ASTRO_GATEWAY_API_KEY)"`
}

// Ability is a kind of work the agent takes on the agent mesh. Another agent,
// or a room observer, sends it a task by naming the ability.
type Ability struct {
	Name        string `json:"name" yaml:"name" jsonschema:"description=Lowercase letters\\, digits\\, dots\\, dashes and underscores. Starts with a letter or digit. At most 128 characters. Names starting with agent. are reserved,pattern=^[a-z0-9][a-z0-9._-]{0\\,127}$"`
	Description string `json:"description,omitempty" yaml:"description,omitempty" jsonschema:"description=What the agent does with a task for this ability"`
}

// Runtime returns the agent's declared runtime annotation, or "" for the default runtime.
func (c Container) Runtime() string {
	return c.Annotations["runtime"]
}

// Interfaces declares agent interface capabilities.
// When nil (omitted), the platform defaults to messaging enabled.
// When present, both fields default to false.
type Interfaces struct {
	Frontend  Frontend `json:"frontend,omitempty,omitzero" yaml:"frontend,omitempty" jsonschema:"description=Agent serves its own web UI. A string names the exposed agent.ports entry Launch opens"`
	Messaging bool     `json:"messaging,omitempty" yaml:"messaging,omitempty" jsonschema:"description=Agent supports the messaging protocol"`
}

// HasFrontend reports whether the agent serves its own web frontend.
func (c Container) HasFrontend() bool {
	return c.Interfaces != nil && c.Interfaces.Frontend.Enabled
}

// HasMessaging reports whether the agent supports the messaging protocol.
// Returns true when interfaces is omitted (backward compat).
func (c Container) HasMessaging() bool {
	if c.Interfaces == nil {
		return true
	}
	return c.Interfaces.Messaging
}

type BuildConfig struct {
	Context    string            `json:"context" yaml:"context"`
	Dockerfile string            `json:"dockerfile" yaml:"dockerfile"`
	Target     string            `json:"target,omitempty" yaml:"target,omitempty"`
	Args       map[string]string `json:"args,omitempty" yaml:"args,omitempty"`
	Secrets    []BuildSecret     `json:"secrets,omitempty" yaml:"secrets,omitempty"`
}

type BuildSecret struct {
	ID  string `json:"id" yaml:"id"`
	Env string `json:"env,omitempty" yaml:"env,omitempty"`
}

type Healthcheck struct {
	Test     []string `json:"test,omitempty" yaml:"test,omitempty"`         // Custom health check command (e.g., ["CMD", "redis-cli", "ping"])
	Path     string   `json:"path,omitempty" yaml:"path,omitempty"`         // HTTP path for health check (auto-generates test command)
	Interval string   `json:"interval,omitempty" yaml:"interval,omitempty"` // How often to check (default: 10s)
	Timeout  string   `json:"timeout,omitempty" yaml:"timeout,omitempty"`   // Time to wait for response (default: 5s)
	Retries  int      `json:"retries,omitempty" yaml:"retries,omitempty"`   // Number of retries before unhealthy (default: 3)
}

// DefaultAgentVolumeMount is the mount path for the disk every agent gets by
// default. Setting agent.volume routes the agent through the StatefulSet + PVC
// path, so this makes persistent disk a guaranteed default. The messaging
// sidecar mounts the same volume under a subPath.
const DefaultAgentVolumeMount = "/data"

// Input declares a user-supplied value prompted at deploy time and injected as an env var.
// The name is used directly as the env var key in the target container.
type Input struct {
	Name        string   `json:"name" yaml:"name" jsonschema:"description=Env var key injected into the target container"`
	Datatype    string   `json:"datatype" yaml:"datatype" jsonschema:"description=Value type,enum=string,enum=boolean,enum=number,enum=array,enum=object"`
	Secret      bool     `json:"secret,omitempty" yaml:"secret,omitempty" jsonschema:"description=If true, stored securely and never logged"`
	Description string   `json:"description,omitempty" yaml:"description,omitempty"`
	DisplayAs   string   `json:"display-as,omitempty" yaml:"display-as,omitempty" jsonschema:"description=UI rendering hint,enum=short-text,enum=long-text,enum=select"`
	Options     []string `json:"options,omitempty" yaml:"options,omitempty" jsonschema:"description=Allowed values; required when display-as is select"`
	Default     string   `json:"default,omitempty" yaml:"default,omitempty"`
	Optional    bool     `json:"optional,omitempty" yaml:"optional,omitempty" jsonschema:"description=If true, may be omitted at deploy time"`
}

// CustomProvider extends the platform's built-in provider registry.
// It declares the variables it requires so the platform can prompt at deploy time.
type CustomProvider struct {
	Scope     []string       `json:"scope" yaml:"scope" jsonschema:"description=Sections that may reference this provider"`
	Variables []Input        `json:"variables" yaml:"variables" jsonschema:"description=Variables this provider requires from the user"`
	Config    map[string]any `json:"config,omitempty" yaml:"config,omitempty" jsonschema:"description=Provider-specific configuration"`
}

type Model struct {
	Provider  string           `json:"provider,omitempty" yaml:"provider,omitempty" jsonschema:"description=Cloud model provider (e.g. anthropic/openai) or custom provider name"`
	Models    []string         `json:"models,omitempty" yaml:"models,omitempty" jsonschema:"description=Model identifiers to make available"`
	Model     string           `json:"model,omitempty" yaml:"model,omitempty" jsonschema:"description=Deprecated: use models instead. Single model identifier."`
	Container *ContainerConfig `json:"container,omitempty" yaml:"container,omitempty" jsonschema:"description=Custom container config (alternative to provider)"`
	Inputs    []Input          `json:"inputs,omitempty" yaml:"inputs,omitempty" jsonschema:"description=User-supplied inputs injected into the model container"`
}

// ResolvedModels returns the effective list of model identifiers,
// merging the deprecated Model field into Models.
func (m Model) ResolvedModels() []string {
	if len(m.Models) > 0 {
		return m.Models
	}
	if m.Model != "" {
		return []string{m.Model}
	}
	return nil
}

// IsProviderMode returns true when the model entry uses a platform-managed provider.
func (m Model) IsProviderMode() bool {
	return m.Provider != ""
}

// IsGateway reports whether this model routes through the Astro AI Gateway.
func (m Model) IsGateway() bool {
	return IsGatewayModelProvider(m.Provider)
}

// UsesGateway reports whether the agent uses the Astro AI Gateway — either via
// the deprecated agent.astro_ai_gateway boolean or a model with provider: gateway.
func (s *AstroSpec) UsesGateway() bool {
	if s.Agent.AIGateway {
		return true
	}
	for _, m := range s.Models {
		if m.IsGateway() {
			return true
		}
	}
	return false
}

// DeploysContainer reports whether this model entry deploys a sidecar container.
// Only container-mode models deploy a sidecar; provider-mode models are cloud
// (credentials only) or custom (no container).
func (m Model) DeploysContainer(customProviders map[string]CustomProvider) bool {
	return m.Container != nil
}

// ResolvedContainer returns the effective ContainerConfig for a container-mode
// model. Provider-mode models never deploy a container, so this returns a zero
// value for them.
func (m Model) ResolvedContainer() ContainerConfig {
	if m.Container != nil {
		return *m.Container
	}
	return ContainerConfig{}
}

type Knowledge struct {
	Provider  string           `json:"provider,omitempty" yaml:"provider,omitempty"`
	Container *ContainerConfig `json:"container,omitempty" yaml:"container,omitempty"`
	Inputs    []Input          `json:"inputs,omitempty" yaml:"inputs,omitempty" jsonschema:"description=User-supplied inputs injected into the knowledge container"`
}

// IsProviderMode returns true when the knowledge entry uses a platform-managed provider.
func (k Knowledge) IsProviderMode() bool {
	return k.Provider != ""
}

// DeploysContainer reports whether this knowledge entry deploys a sidecar container.
func (k Knowledge) DeploysContainer(customProviders map[string]CustomProvider) bool {
	if k.Container != nil {
		return true
	}
	if _, isCustom := customProviders[k.Provider]; isCustom {
		return false
	}
	return k.Provider != "" && !IsCloudKnowledgeProvider(k.Provider)
}

// ResolvedContainer returns the effective ContainerConfig — either built from
// the provider registry (provider mode) or passed through from the user's
// container block (container mode). Persistent is derived from Volume so the
// invariant Persistent ⇔ Volume != "" holds in both modes.
func (k Knowledge) ResolvedContainer() ContainerConfig {
	if k.Container != nil {
		c := *k.Container
		c.Persistent = c.Volume != ""
		return c
	}
	prov := GetProvider(k.Provider)
	return ContainerConfig{
		Image:      prov.Image,
		Port:       prov.DefaultPort,
		Volume:     prov.MountPath,
		Persistent: prov.MountPath != "",
	}
}

type Integration struct {
	Provider  string           `json:"provider,omitempty" yaml:"provider,omitempty" jsonschema:"description=Platform provider (e.g. github) or custom provider name"`
	Container *ContainerConfig `json:"container,omitempty" yaml:"container,omitempty"`
	Inputs    []Input          `json:"inputs,omitempty" yaml:"inputs,omitempty" jsonschema:"description=User-supplied inputs injected into the integration container"`
}

// IsProviderMode returns true when the integration entry uses a cloud provider.
func (t Integration) IsProviderMode() bool {
	return t.Provider != ""
}

// DeploysContainer reports whether this tool entry deploys a sidecar container.
func (t Integration) DeploysContainer(customProviders map[string]CustomProvider) bool {
	if t.Container != nil {
		return true
	}
	if _, isCustom := customProviders[t.Provider]; isCustom {
		return false
	}
	return t.Provider != "" && !IsCloudIntegrationProvider(t.Provider)
}

type ContainerConfig struct {
	Image       string            `json:"image,omitempty" yaml:"image,omitempty"`
	Build       *BuildConfig      `json:"build,omitempty" yaml:"build,omitempty"`
	Persistent  bool              `json:"-" yaml:"-"` // derived; set by ResolvedContainer
	Port        int               `json:"port,omitempty" yaml:"port,omitempty"`
	Volume      string            `json:"volume,omitempty" yaml:"volume,omitempty" jsonschema:"description=Mount path for persistent data volume inside the container"`
	Environment map[string]string `json:"environment,omitempty" yaml:"environment,omitempty"`
	Healthcheck *Healthcheck      `json:"healthcheck,omitempty" yaml:"healthcheck,omitempty"`
}

// Dev provides local development overrides read by `astro dev`.
type Dev struct {
	Interfaces *DevInterfaces    `json:"interfaces,omitempty" yaml:"interfaces,omitempty" jsonschema:"description=Local dev configuration for frontend and messaging interfaces"`
	Schedules  map[string]string `json:"schedules,omitempty" yaml:"schedules,omitempty" jsonschema:"description=Cron schedules for scheduled jobs during dev"`
	Command    string            `json:"command,omitempty" yaml:"command,omitempty" jsonschema:"description=Start command for the agent (default: bun --watch run start)"`
	Watch      []string          `json:"watch,omitempty" yaml:"watch,omitempty" jsonschema:"description=Project directories mounted into the agent container for hot reload. Default: [agent]. List every directory your start command imports. Leave out any directory your Dockerfile builds rather than copies (a compiled output directory; a virtual environment; node_modules). Mounting one replaces what the build produced with your host's copy. It is either absent or built for a different platform than the image. A directory you name that does not exist is skipped."`
	Overrides  *DevOverrides     `json:"overrides,omitempty" yaml:"overrides,omitempty" jsonschema:"description=Image overrides for local dev services"`
}

// DevInterfaces configures interfaces for local development.
// Supports both the legacy format (string array: [slack, web]) and the
// structured format ({frontend: {port: 3000}, messaging: {adapters: [slack]}}).
// The legacy format is treated as messaging.adapters.
type DevInterfaces struct {
	Frontend  *DevFrontend  `json:"frontend,omitempty" yaml:"frontend,omitempty" jsonschema:"description=Local dev configuration for the agent frontend"`
	Messaging *DevMessaging `json:"messaging,omitempty" yaml:"messaging,omitempty" jsonschema:"description=Local dev configuration for messaging"`
}

// JSONSchema returns a schema that accepts both the legacy string-array format
// (["web", "slack"]) and the structured object format ({frontend: ..., messaging: ...}).
func (DevInterfaces) JSONSchema() *jsonschema.Schema {
	portProps := jsonschema.NewProperties()
	portProps.Set("port", &jsonschema.Schema{
		Type:        "integer",
		Description: "Deprecated: set the port in agent.ports.",
	})

	slackConfigProps := jsonschema.NewProperties()
	slackConfigProps.Set("actionable_reactions", &jsonschema.Schema{
		Type:        "array",
		Items:       &jsonschema.Schema{Type: "string"},
		Description: "Emoji names that trigger agent behavior (e.g. ticket). When omitted no reactions are forwarded.",
	})
	slackConfigProps.Set("allowed_channel_ids", &jsonschema.Schema{
		Type:        "array",
		Items:       &jsonschema.Schema{Type: "string"},
		Description: "Slack channel IDs allowed to interact with the agent. Empty means allow all channels.",
	})
	slackConfigProps.Set("allowed_user_ids", &jsonschema.Schema{
		Type:        "array",
		Items:       &jsonschema.Schema{Type: "string"},
		Description: "Deprecated: ignored. Restrict access with allowed_channel_ids.",
	})
	slackConfigProps.Set("observe_channel_ids", &jsonschema.Schema{
		Type:        "array",
		Items:       &jsonschema.Schema{Type: "string"},
		Description: "Slack channel IDs whose non-mention messages are forwarded to the agent instead of dropped.",
	})
	slackConfigProps.Set("socket_mode", &jsonschema.Schema{
		Type:        "boolean",
		Description: "Use Slack Socket Mode for real-time events. Default: true",
	})
	slackConfigProps.Set("auto_thread", &jsonschema.Schema{
		Type:        "boolean",
		Description: "Automatically thread bot replies. Default: true",
	})

	messagingProps := jsonschema.NewProperties()
	messagingProps.Set("adapters", &jsonschema.Schema{
		Type:        "array",
		Items:       &jsonschema.Schema{Type: "string"},
		Description: "Messaging adapters to enable locally (e.g. slack)",
	})
	messagingProps.Set("slack", &jsonschema.Schema{
		Type:                 "object",
		Properties:           slackConfigProps,
		AdditionalProperties: jsonschema.FalseSchema,
		Description:          "Slack-specific adapter configuration",
	})

	structuredProps := jsonschema.NewProperties()
	structuredProps.Set("frontend", &jsonschema.Schema{
		Type:                 "object",
		Properties:           portProps,
		AdditionalProperties: jsonschema.FalseSchema,
		Description:          "Local dev configuration for the agent frontend",
	})
	structuredProps.Set("messaging", &jsonschema.Schema{
		Type:                 "object",
		Properties:           messagingProps,
		AdditionalProperties: jsonschema.FalseSchema,
		Description:          "Local dev configuration for messaging",
	})

	return &jsonschema.Schema{
		OneOf: []*jsonschema.Schema{
			{
				Type:        "array",
				Items:       &jsonschema.Schema{Type: "string"},
				Description: "Legacy format: list of adapter names (treated as messaging.adapters)",
			},
			{
				Type:                 "object",
				Properties:           structuredProps,
				AdditionalProperties: jsonschema.FalseSchema,
			},
		},
		Description: "Local dev configuration for frontend and messaging interfaces",
	}
}

// UnmarshalYAML supports the legacy string-array format for backward compatibility.
func (d *DevInterfaces) UnmarshalYAML(unmarshal func(interface{}) error) error {
	// Try legacy format first: [slack, web]
	var legacy []string
	if err := unmarshal(&legacy); err == nil {
		d.Messaging = &DevMessaging{Adapters: legacy}
		return nil
	}
	// Structured format
	type devInterfacesAlias DevInterfaces
	var alias devInterfacesAlias
	if err := unmarshal(&alias); err != nil {
		return err
	}
	*d = DevInterfaces(alias)
	return nil
}

// UnmarshalJSON supports the legacy string-array format for backward compatibility.
// This mirrors UnmarshalYAML so that specs stored as JSON (e.g. in the agent index)
// can be deserialized back into AstroSpec correctly.
func (d *DevInterfaces) UnmarshalJSON(data []byte) error {
	// Try legacy format first: ["slack", "web"]
	var legacy []string
	if err := json.Unmarshal(data, &legacy); err == nil {
		d.Messaging = &DevMessaging{Adapters: legacy}
		return nil
	}
	// Structured format
	type devInterfacesAlias DevInterfaces
	var alias devInterfacesAlias
	if err := json.Unmarshal(data, &alias); err != nil {
		return err
	}
	*d = DevInterfaces(alias)
	return nil
}

// DevFrontend configures the agent's frontend for local development.
type DevFrontend struct {
	Port int `json:"port,omitempty" yaml:"port,omitempty" jsonschema:"description=Deprecated: set the port in agent.ports."`
}

// DevMessaging configures the messaging sidecar for local development.
type DevMessaging struct {
	Adapters []string            `json:"adapters,omitempty" yaml:"adapters,omitempty" jsonschema:"description=Messaging adapters to enable locally (e.g. slack)"`
	Slack    *SlackAdapterConfig `json:"slack,omitempty" yaml:"slack,omitempty" jsonschema:"description=Slack-specific adapter configuration"`
	LogLevel string              `json:"log_level,omitempty" yaml:"log_level,omitempty" jsonschema:"description=Log level for the messaging sidecar. One of debug|info|warn|error. Default: info"`
}

// SlackAdapterConfig holds behavioral settings for the Slack messaging adapter.
// Shared between the dev (compose builder) and deployment (template generator) paths.
// Serialized as JSON into the SLACK_CONFIG env var for the messaging sidecar.
//
// Extra captures any keys present under dev.interfaces.messaging.slack that
// aren't named fields above, so new messaging-sidecar options can be passed
// through without changes here.
type SlackAdapterConfig struct {
	ActionableReactions []string       `json:"actionable_reactions,omitempty" yaml:"actionable_reactions,omitempty" jsonschema:"description=Emoji names that trigger agent behavior (e.g. ticket). When omitted no reactions are forwarded."`
	AllowedChannelIDs   []string       `json:"allowed_channel_ids,omitempty" yaml:"allowed_channel_ids,omitempty" jsonschema:"description=Slack channel IDs allowed to interact with the agent. Empty means allow all channels."`
	AllowedUserIDs      []string       `json:"allowed_user_ids,omitempty" yaml:"allowed_user_ids,omitempty" jsonschema:"description=Deprecated: ignored. Restrict access with allowed_channel_ids."`
	ObserveChannelIDs   []string       `json:"observe_channel_ids,omitempty" yaml:"observe_channel_ids,omitempty" jsonschema:"description=Slack channel IDs whose non-mention messages are forwarded to the agent instead of dropped."`
	SocketMode          *bool          `json:"socket_mode,omitempty" yaml:"socket_mode,omitempty" jsonschema:"description=Use Slack Socket Mode for real-time events. Default: true"`
	AutoThread          *bool          `json:"auto_thread,omitempty" yaml:"auto_thread,omitempty" jsonschema:"description=Automatically thread bot replies. Default: true"`
	Extra               map[string]any `json:"-" yaml:",inline" jsonschema:"-"`
}

var slackAdapterKnownKeys = map[string]struct{}{
	"actionable_reactions": {},
	"allowed_channel_ids":  {},
	"allowed_user_ids":     {},
	"observe_channel_ids":  {},
	"socket_mode":          {},
	"auto_thread":          {},
}

// MarshalJSON flattens Extra into the top-level JSON object alongside the
// named fields. Named fields win on key conflict.
func (s SlackAdapterConfig) MarshalJSON() ([]byte, error) {
	type alias SlackAdapterConfig
	known, err := json.Marshal(alias(s))
	if err != nil {
		return nil, err
	}
	if len(s.Extra) == 0 {
		return known, nil
	}
	var merged map[string]json.RawMessage
	if err := json.Unmarshal(known, &merged); err != nil {
		return nil, err
	}
	if merged == nil {
		merged = make(map[string]json.RawMessage, len(s.Extra))
	}
	for k, v := range s.Extra {
		if _, exists := merged[k]; exists {
			continue
		}
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		merged[k] = raw
	}
	return json.Marshal(merged)
}

// UnmarshalJSON pulls out the named fields and routes any remaining keys into
// Extra so they round-trip back through MarshalJSON unchanged.
func (s *SlackAdapterConfig) UnmarshalJSON(data []byte) error {
	type alias SlackAdapterConfig
	var aux alias
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	*s = SlackAdapterConfig(aux)
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	for k, v := range raw {
		if _, known := slackAdapterKnownKeys[k]; known {
			continue
		}
		if s.Extra == nil {
			s.Extra = make(map[string]any, len(raw))
		}
		var val any
		if err := json.Unmarshal(v, &val); err != nil {
			return err
		}
		s.Extra[k] = val
	}
	return nil
}

// HasMessagingAdapters reports whether dev messaging adapters are configured.
func (d *Dev) HasMessagingAdapters() bool {
	return d != nil && d.Interfaces != nil && d.Interfaces.Messaging != nil && len(d.Interfaces.Messaging.Adapters) > 0
}

// DefaultWatchDir is the only directory every agent is known to have, so it is
// what hot reload covers when a spec names nothing.
const DefaultWatchDir = "agent"

// WatchDirs returns the project directories to mount for hot reload, and
// DefaultWatchDir when a spec names none.
//
// A directory a Dockerfile builds rather than copies must not be listed. The
// mount replaces what the build produced with the host's copy, which is either
// absent or built for a different platform than the image.
func (d *Dev) WatchDirs() []string {
	if d == nil || len(d.Watch) == 0 {
		return []string{DefaultWatchDir}
	}
	return d.Watch
}

// MessagingAdapters returns the dev messaging adapter names, or nil.
func (d *Dev) MessagingAdapters() []string {
	if d == nil || d.Interfaces == nil || d.Interfaces.Messaging == nil {
		return nil
	}
	return d.Interfaces.Messaging.Adapters
}

// SlackConfig returns the Slack adapter configuration, or nil when not configured.
func (d *Dev) SlackConfig() *SlackAdapterConfig {
	if d == nil || d.Interfaces == nil || d.Interfaces.Messaging == nil {
		return nil
	}
	return d.Interfaces.Messaging.Slack
}

// MessagingLogLevel returns the dev messaging sidecar log level, or empty when unset.
func (d *Dev) MessagingLogLevel() string {
	if d == nil || d.Interfaces == nil || d.Interfaces.Messaging == nil {
		return ""
	}
	return d.Interfaces.Messaging.LogLevel
}

// DevOverrides allows overriding default images for local dev services.
type DevOverrides struct {
	MessagingImage string `json:"messagingImage,omitempty" yaml:"messagingImage,omitempty" jsonschema:"description=Custom image for the messaging sidecar"`
}

// Ingestion represents a data ingestion job — a container that runs on a trigger.
type Ingestion struct {
	Container ContainerConfig  `json:"container" yaml:"container"`
	Trigger   IngestionTrigger `json:"trigger" yaml:"trigger"`
	Inputs    []Input          `json:"inputs,omitempty" yaml:"inputs,omitempty" jsonschema:"description=User-supplied inputs injected into the ingestion container"`
}

type IngestionTrigger struct {
	Type string `json:"type" yaml:"type" jsonschema:"description=When the ingestion runs,enum=schedule,enum=manual,enum=startup,enum=webhook"`
}

// JobSpec is a container that runs to completion. Parsing copies it into
// AstroSpec.Ingestion with its trigger.
type JobSpec struct {
	Container ContainerConfig `json:"container" yaml:"container"`
	Trigger   JobTrigger      `json:"trigger" yaml:"trigger"`
	Inputs    []Input         `json:"inputs,omitempty" yaml:"inputs,omitempty" jsonschema:"description=User-supplied inputs injected into the job container"`
}

type JobTrigger struct {
	Type string `json:"type" yaml:"type" jsonschema:"description=When the job runs,enum=schedule,enum=startup,enum=manual"`
}

// ServiceSpec is an always-on container that serves HTTP on container.port.
// Parsing copies it into AstroSpec.Ingestion with a webhook trigger.
type ServiceSpec struct {
	Container ContainerConfig `json:"container" yaml:"container"`
	Inputs    []Input         `json:"inputs,omitempty" yaml:"inputs,omitempty" jsonschema:"description=User-supplied inputs injected into the service container"`
}
