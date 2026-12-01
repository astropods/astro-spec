package spec

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// unquotedAtName matches a top-level `name:` value starting with an unquoted @.
var unquotedAtName = regexp.MustCompile(`(?m)^name:\s+@`)

var validDatatypes = map[string]bool{
	"string": true, "boolean": true, "number": true, "array": true, "object": true,
}

var validDisplayAs = map[string]bool{
	"short-text": true, "long-text": true, "select": true,
}

// ParseFile reads and parses an spec file from the given path
func ParseFile(path string) (*AstroSpec, error) {
	data, err := os.ReadFile(path) //nolint:gosec
	if err != nil {
		return nil, fmt.Errorf("failed to read spec file: %w", err)
	}

	return Parse(data)
}

// Parse parses the spec content from bytes
func Parse(data []byte) (*AstroSpec, error) {
	var spec AstroSpec
	if err := yaml.Unmarshal(data, &spec); err != nil {
		if unquotedAtName.Match(data) {
			return nil, fmt.Errorf("failed to parse spec YAML: the @ character in the name field must be quoted, e.g. name: \"@org/agent\"")
		}
		return nil, fmt.Errorf("failed to parse spec YAML: %w", err)
	}
	if err := normalizeJobsAndServices(&spec); err != nil {
		return nil, err
	}

	return &spec, nil
}

// ParseString parses the spec content from a string
func ParseString(content string) (*AstroSpec, error) {
	return Parse([]byte(content))
}

// ParseSpec reads and parses an spec file with validation
func ParseSpec(path string) (*AstroSpec, error) {
	data, err := os.ReadFile(path) //nolint:gosec
	if err != nil {
		return nil, fmt.Errorf("failed to read spec file: %w", err)
	}

	return ParseSpecBytes(data)
}

// ParseSpecBytes applies ParseSpec's validation to content already in memory,
// for a spec that is generated rather than read from a file.
func ParseSpecBytes(data []byte) (*AstroSpec, error) {
	var spec AstroSpec
	if err := yaml.Unmarshal(data, &spec); err != nil {
		if unquotedAtName.Match(data) {
			return nil, fmt.Errorf("failed to parse spec: the @ character in the name field must be quoted, e.g. name: \"@org/agent\"")
		}
		return nil, fmt.Errorf("failed to parse spec: %w", err)
	}
	if err := validateJobsAndServices(&spec); err != nil {
		return nil, err
	}
	if err := normalizeJobsAndServices(&spec); err != nil {
		return nil, err
	}

	// Validate required fields
	if spec.Spec == "" {
		return nil, fmt.Errorf("spec version is required")
	}
	if spec.Name == "" {
		return nil, fmt.Errorf("agent name is required")
	}
	if _, name := SplitAgentName(spec.Name); ValidateName(name) != nil {
		return nil, fmt.Errorf("name %q is invalid: %w", spec.Name, ValidateName(name))
	}
	if spec.Agent.Build == nil && spec.Agent.Image == "" {
		return nil, fmt.Errorf("agent.build or agent.image is required")
	}
	if spec.Agent.Build != nil && spec.Agent.Image != "" {
		return nil, fmt.Errorf("agent: image and build are mutually exclusive")
	}

	// Validate build configs
	if spec.Agent.Build != nil {
		if err := validateBuildConfig("agent.build", spec.Agent.Build); err != nil {
			return nil, err
		}
	}

	// Validate top-level inputs
	for name, input := range spec.Inputs {
		if err := validateInput(fmt.Sprintf("inputs.%s", name), input); err != nil {
			return nil, err
		}
	}

	// Validate agent inputs
	for i, input := range spec.Agent.Inputs {
		if err := validateInput(fmt.Sprintf("agent.inputs[%d]", i), input); err != nil {
			return nil, err
		}
	}
	if err := ValidateAbilities(spec.Agent.Abilities); err != nil {
		return nil, err
	}
	if err := ValidatePorts(spec.Agent); err != nil {
		return nil, err
	}

	// Validate custom providers
	validScopeValues := map[string]bool{"models": true, "knowledge": true, "integrations": true}
	for name, provider := range spec.Providers {
		if len(provider.Scope) == 0 {
			return nil, fmt.Errorf("providers.%s: scope is required and must contain at least one of: models, knowledge, integrations", name)
		}
		for _, s := range provider.Scope {
			if !validScopeValues[s] {
				return nil, fmt.Errorf("providers.%s: invalid scope value %q (must be one of: models, knowledge, integrations)", name, s)
			}
		}
		if len(provider.Variables) == 0 {
			return nil, fmt.Errorf("providers.%s: variables is required and must contain at least one entry", name)
		}
		for i, v := range provider.Variables {
			if err := validateInput(fmt.Sprintf("providers.%s.variables[%d]", name, i), v); err != nil {
				return nil, err
			}
		}
	}

	// Validate knowledge entries
	for name, k := range spec.Knowledge {
		if k.Provider != "" && k.Container != nil {
			return nil, fmt.Errorf("knowledge %q: provider and container are mutually exclusive", name)
		}
		if k.Provider == "" && k.Container == nil {
			return nil, fmt.Errorf("knowledge %q: either provider or container is required", name)
		}
		// Validate custom provider scope
		if k.Provider != "" {
			if cp, ok := spec.Providers[k.Provider]; ok {
				if !scopeContains(cp.Scope, "knowledge") {
					return nil, fmt.Errorf("knowledge %q: provider %q does not allow scope %q", name, k.Provider, "knowledge")
				}
			}
		}
		if k.Container != nil && k.Container.Build != nil {
			if err := validateBuildConfig(fmt.Sprintf("knowledge.%s.container.build", name), k.Container.Build); err != nil {
				return nil, err
			}
		}
		for i, input := range k.Inputs {
			if err := validateInput(fmt.Sprintf("knowledge.%s.inputs[%d]", name, i), input); err != nil {
				return nil, err
			}
		}
	}

	// Validate model entries
	usesGatewayModel := false
	for name, m := range spec.Models {
		if m.Provider != "" && m.Container != nil {
			return nil, fmt.Errorf("model %q: provider and container are mutually exclusive", name)
		}
		if m.Provider == "" && m.Container == nil {
			return nil, fmt.Errorf("model %q: either provider or container is required", name)
		}
		if len(m.Models) > 0 && m.Model != "" {
			return nil, fmt.Errorf("model %q: models and model are mutually exclusive", name)
		}
		if IsGatewayModelProvider(m.Provider) {
			usesGatewayModel = true
			// Gateway models declare selectable options via `models`; the deployer
			// picks one at deploy time. A single `model` is treated as one option.
		}
		// Validate custom provider scope
		if m.Provider != "" {
			if cp, ok := spec.Providers[m.Provider]; ok {
				if !scopeContains(cp.Scope, "models") {
					return nil, fmt.Errorf("model %q: provider %q does not allow scope %q", name, m.Provider, "models")
				}
			}
		}
		if m.Container != nil && m.Container.Build != nil {
			if err := validateBuildConfig(fmt.Sprintf("models.%s.container.build", name), m.Container.Build); err != nil {
				return nil, err
			}
		}
		for i, input := range m.Inputs {
			if err := validateInput(fmt.Sprintf("models.%s.inputs[%d]", name, i), input); err != nil {
				return nil, err
			}
		}
	}

	// The deprecated agent.astro_ai_gateway boolean and a provider: gateway model
	// both enable the gateway; requiring exactly one keeps enablement unambiguous.
	if spec.Agent.AIGateway && usesGatewayModel {
		return nil, fmt.Errorf("agent.astro_ai_gateway and a model with provider: %q are mutually exclusive; use the gateway model entry", GatewayProviderName)
	}

	// Validate integration entries
	for name, t := range spec.Integrations {
		if t.Provider != "" && t.Container != nil {
			return nil, fmt.Errorf("integration %q: provider and container are mutually exclusive", name)
		}
		if t.Provider == "" && t.Container == nil {
			return nil, fmt.Errorf("integration %q: either provider or container is required", name)
		}
		// Validate custom provider scope
		if t.Provider != "" {
			if cp, ok := spec.Providers[t.Provider]; ok {
				if !scopeContains(cp.Scope, "integrations") {
					return nil, fmt.Errorf("integration %q: provider %q does not allow scope %q", name, t.Provider, "integrations")
				}
			}
		}
		if t.Container != nil && t.Container.Build != nil {
			if err := validateBuildConfig(fmt.Sprintf("integrations.%s.container.build", name), t.Container.Build); err != nil {
				return nil, err
			}
		}
		for i, input := range t.Inputs {
			if err := validateInput(fmt.Sprintf("integrations.%s.inputs[%d]", name, i), input); err != nil {
				return nil, err
			}
		}
	}

	// Validate ingestion entries
	validTriggerTypes := map[string]bool{"schedule": true, "startup": true, "manual": true, "webhook": true}
	for name, ing := range spec.Ingestion {
		if !validTriggerTypes[ing.Trigger.Type] {
			return nil, fmt.Errorf("ingestion.%s.trigger.type: must be one of schedule, startup, manual, webhook", name)
		}
		if ing.Container.Image == "" && ing.Container.Build == nil {
			return nil, fmt.Errorf("ingestion.%s.container: image or build is required", name)
		}
		if ing.Container.Build != nil {
			if err := validateBuildConfig(fmt.Sprintf("ingestion.%s.container.build", name), ing.Container.Build); err != nil {
				return nil, err
			}
		}
		for i, input := range ing.Inputs {
			if err := validateInput(fmt.Sprintf("ingestion.%s.inputs[%d]", name, i), input); err != nil {
				return nil, err
			}
		}
	}

	if spec.Sandbox != nil {
		if err := validateSandbox(spec.Sandbox); err != nil {
			return nil, err
		}
	}

	if err := validateConnections(spec.Connections); err != nil {
		return nil, err
	}

	return &spec, nil
}

var validAbilityName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,127}$`)

// ReservedAbilityPrefix starts the ability every agent gets from its name.
const ReservedAbilityPrefix = "agent."

const maxAbilityDescriptionLength = 500

// ValidateAbilities applies the agent.abilities rules ParseSpec enforces, for a spec
// that arrives already decoded.
func ValidateAbilities(abilities []Ability) error {
	seen := make(map[string]bool, len(abilities))
	for i, s := range abilities {
		path := fmt.Sprintf("agent.abilities[%d]", i)
		switch {
		case !validAbilityName.MatchString(s.Name):
			return fmt.Errorf("%s.name: %q must be lowercase letters, digits, dots, dashes and underscores, starting with a letter or digit, at most 128 characters", path, s.Name)
		case strings.HasPrefix(s.Name, ReservedAbilityPrefix):
			return fmt.Errorf("%s.name: %q uses the reserved prefix %q; every agent already has %s<name>", path, s.Name, ReservedAbilityPrefix, ReservedAbilityPrefix)
		case seen[s.Name]:
			return fmt.Errorf("%s.name: %q is listed twice", path, s.Name)
		case len([]rune(s.Description)) > maxAbilityDescriptionLength:
			return fmt.Errorf("%s.description: must be at most %d characters", path, maxAbilityDescriptionLength)
		}
		seen[s.Name] = true
	}
	return nil
}

var validConnectionProvider = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)

const maxConnectionReasonLength = 120

func validateConnections(connections []Connection) error {
	seen := make(map[string]bool, len(connections))
	for i, c := range connections {
		path := fmt.Sprintf("connections[%d]", i)
		if !validConnectionProvider.MatchString(c.Provider) {
			return fmt.Errorf("%s.provider: must be a lowercase provider slug, e.g. github (got %q)", path, c.Provider)
		}
		if seen[c.Provider] {
			return fmt.Errorf("%s.provider: %q is declared more than once", path, c.Provider)
		}
		seen[c.Provider] = true
		reason := strings.TrimSpace(c.Reason)
		if reason == "" {
			return fmt.Errorf("%s.reason: required", path)
		}
		if n := len([]rune(reason)); n > maxConnectionReasonLength {
			return fmt.Errorf("%s.reason: must be %d characters or fewer (got %d)", path, maxConnectionReasonLength, n)
		}
		for j, scope := range c.Scopes {
			if strings.TrimSpace(scope) == "" || strings.ContainsAny(scope, " \t\n") {
				return fmt.Errorf("%s.scopes[%d]: must be a single non-empty scope (got %q)", path, j, scope)
			}
		}
	}
	return nil
}

// A package name is passed to a package manager as an argument, never through a
// shell, so the hazard is a name read as a flag rather than as shell syntax.
// An allow-list cannot work here: npm scopes carry @ and /, PyPI extras carry
// brackets and commas, and a version pin carries = < > ~.
var shellSyntaxInPackageName = regexp.MustCompile("[\\s;|&$`()'\"\\\\]")

var (
	validPythonVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+$`)
	validNodeVersion   = regexp.MustCompile(`^[0-9]+$`)
	validEnvKey        = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

var validToolchainModes = map[string]bool{"auto": true, "always": true, "never": true}

var validBrowserNames = map[string]bool{"chromium": true}

var validSandboxSizes = map[string]bool{"large": true}

func validateSandbox(s *Sandbox) error {
	if s.Toolchain == "" {
		return fmt.Errorf("sandbox.toolchain: required, and must be one of auto, always, never")
	}
	if !validToolchainModes[s.Toolchain] {
		return fmt.Errorf("sandbox.toolchain: must be one of auto, always, never (got %q)", s.Toolchain)
	}

	if err := validatePackageNames("sandbox.packages", s.Packages); err != nil {
		return err
	}

	if s.Python != nil {
		if s.Python.Version != "" && !validPythonVersion.MatchString(s.Python.Version) {
			return fmt.Errorf("sandbox.python.version: must be X.Y, e.g. 3.12 (got %q)", s.Python.Version)
		}
		if err := validatePackageNames("sandbox.python.packages", s.Python.Packages); err != nil {
			return err
		}
	}

	if s.Node != nil {
		if s.Node.Version != "" && !validNodeVersion.MatchString(s.Node.Version) {
			return fmt.Errorf("sandbox.node.version: must be a major version, e.g. 22 (got %q)", s.Node.Version)
		}
		if err := validatePackageNames("sandbox.node.packages", s.Node.Packages); err != nil {
			return err
		}
	}

	if s.Browser != nil {
		if s.Browser.Name == "" {
			return fmt.Errorf("sandbox.browser.name: required, and must be chromium")
		}
		if !validBrowserNames[s.Browser.Name] {
			return fmt.Errorf("sandbox.browser.name: must be chromium (got %q)", s.Browser.Name)
		}
	}

	if s.Size != "" {
		if !validSandboxSizes[s.Size] {
			return fmt.Errorf("sandbox.size: must be large (got %q)", s.Size)
		}
		if s.Browser == nil {
			return fmt.Errorf("sandbox.size: large requires sandbox.browser")
		}
	}

	for key := range s.Env {
		if !validEnvKey.MatchString(key) {
			return fmt.Errorf("sandbox.env: %q is not a valid environment variable name", key)
		}
	}

	for i, command := range s.Setup {
		if strings.TrimSpace(command) == "" {
			return fmt.Errorf("sandbox.setup[%d]: must not be empty", i)
		}
	}

	return nil
}

func validatePackageNames(path string, names []string) error {
	for i, name := range names {
		switch {
		case name == "":
			return fmt.Errorf("%s[%d]: must not be empty", path, i)
		case strings.HasPrefix(name, "-"):
			return fmt.Errorf("%s[%d]: %q would be read as a flag, not a package", path, i, name)
		case shellSyntaxInPackageName.MatchString(name):
			return fmt.Errorf("%s[%d]: %q contains whitespace or shell syntax", path, i, name)
		}
	}
	return nil
}

func validateInput(path string, input Input) error {
	if input.Name == "" {
		return fmt.Errorf("%s: name is required", path)
	}
	if !IsValidVarName(input.Name) {
		return fmt.Errorf("%s: name %q is not a valid environment variable name: use only letters, digits, and underscores, and start with a letter or underscore", path, input.Name)
	}
	for _, prefix := range []string{PortEnvPrefix, ExtURLEnvPrefix} {
		if strings.HasPrefix(strings.ToUpper(input.Name), prefix) {
			return fmt.Errorf("%s: name %q starts with %s, which the platform reserves for agent ports", path, input.Name, prefix)
		}
	}
	if !validDatatypes[input.Datatype] {
		return fmt.Errorf("%s: datatype must be one of string, boolean, number, array, object (got %q)", path, input.Datatype)
	}
	if input.DisplayAs != "" && !validDisplayAs[input.DisplayAs] {
		return fmt.Errorf("%s: display-as must be one of short-text, long-text, select (got %q)", path, input.DisplayAs)
	}
	if input.DisplayAs == "select" && len(input.Options) == 0 {
		return fmt.Errorf("%s: options must be present and non-empty when display-as is select", path)
	}
	if input.DisplayAs == "select" && input.Default != "" && !slices.Contains(input.Options, input.Default) {
		return fmt.Errorf("%s: default %q must be one of the declared options", path, input.Default)
	}
	return nil
}

func validateBuildConfig(path string, b *BuildConfig) error {
	if b.Context == "" {
		return fmt.Errorf("%s.context is required", path)
	}
	if b.Dockerfile == "" {
		return fmt.Errorf("%s.dockerfile is required", path)
	}
	return nil
}

// SecretDefaultViolations returns the names of all secret inputs that still
// carry a non-empty default value. These must be stripped before registration
// to avoid storing credentials in the registry.
func SecretDefaultViolations(s *AstroSpec) []string {
	var violations []string

	check := func(location, name, def string, secret bool) {
		if secret && def != "" {
			violations = append(violations, location+"."+name)
		}
	}

	for key, inp := range s.Inputs {
		check("inputs."+key, inp.Name, inp.Default, inp.Secret)
	}
	for _, inp := range s.Agent.Inputs {
		check("agent.inputs", inp.Name, inp.Default, inp.Secret)
	}
	for name, m := range s.Models {
		for _, inp := range m.Inputs {
			check("models."+name+".inputs", inp.Name, inp.Default, inp.Secret)
		}
	}
	for name, k := range s.Knowledge {
		for _, inp := range k.Inputs {
			check("knowledge."+name+".inputs", inp.Name, inp.Default, inp.Secret)
		}
	}
	for name, t := range s.Integrations {
		for _, inp := range t.Inputs {
			check("tools."+name+".inputs", inp.Name, inp.Default, inp.Secret)
		}
	}
	for name, ing := range s.Ingestion {
		for _, inp := range ing.Inputs {
			check("ingestion."+name+".inputs", inp.Name, inp.Default, inp.Secret)
		}
	}
	for name, prov := range s.Providers {
		for _, v := range prov.Variables {
			check("providers."+name+".variables", v.Name, v.Default, v.Secret)
		}
	}

	return violations
}

// DeprecationWarnings returns human-readable notices for deprecated spec usage.
// Callers (CLI validate/create) surface these without failing the parse.
func DeprecationWarnings(s *AstroSpec) []string {
	var warnings []string
	if s.Agent.AIGateway {
		warnings = append(warnings, "agent.astro_ai_gateway is deprecated; declare a model with `provider: gateway` (and list selectable models) instead")
	}
	if s.Dev != nil && s.Dev.Interfaces != nil && s.Dev.Interfaces.Frontend != nil && s.Dev.Interfaces.Frontend.Port != 0 {
		if len(s.Agent.Ports) > 0 {
			warnings = append(warnings, "dev.interfaces.frontend.port is deprecated and ignored because agent.ports is set; delete it")
		} else {
			warnings = append(warnings, "dev.interfaces.frontend.port is deprecated; set the port in agent.ports instead")
		}
	}
	if s.declaredIngestion {
		warnings = append(warnings, "ingestion is deprecated; declare jobs for containers that run to completion and services for webhook receivers")
	}
	if s.Agent.Distributed {
		warnings = append(warnings, "agent.distributed is deprecated and ignored; the replica count is set when the agent is deployed")
	}
	return warnings
}

func scopeContains(scope []string, value string) bool {
	for _, s := range scope {
		if s == value {
			return true
		}
	}
	return false
}

var validJobTriggers = []string{"schedule", "startup", "manual"}

func validateJobsAndServices(s *AstroSpec) error {
	for name, job := range s.Jobs {
		path := "jobs." + name
		if !slices.Contains(validJobTriggers, job.Trigger.Type) {
			return fmt.Errorf("%s.trigger.type: must be one of %s", path, strings.Join(validJobTriggers, ", "))
		}
		if err := validateWorkloadContainer(path, job.Container, job.Inputs); err != nil {
			return err
		}
	}
	for name, svc := range s.Services {
		path := "services." + name
		if svc.Container.Port <= 0 {
			return fmt.Errorf("%s.container.port: required, the port the service serves HTTP on", path)
		}
		if err := validateWorkloadContainer(path, svc.Container, svc.Inputs); err != nil {
			return err
		}
	}
	return nil
}

func validateWorkloadContainer(path string, c ContainerConfig, inputs []Input) error {
	if c.Image == "" && c.Build == nil {
		return fmt.Errorf("%s.container: image or build is required", path)
	}
	if c.Build != nil {
		if err := validateBuildConfig(path+".container.build", c.Build); err != nil {
			return err
		}
	}
	for i, input := range inputs {
		if err := validateInput(fmt.Sprintf("%s.inputs[%d]", path, i), input); err != nil {
			return err
		}
	}
	return nil
}

// normalizeJobsAndServices copies jobs and services into Ingestion, which the
// platform reads, and clears them so a re-marshaled spec parses again.
func normalizeJobsAndServices(s *AstroSpec) error {
	if len(s.Jobs) == 0 && len(s.Services) == 0 {
		s.declaredIngestion = len(s.Ingestion) > 0
		return nil
	}
	if len(s.Ingestion) > 0 {
		return fmt.Errorf("set ingestion or jobs and services, not both; jobs and services replace ingestion")
	}
	s.Ingestion = make(map[string]Ingestion, len(s.Jobs)+len(s.Services))
	for name, job := range s.Jobs {
		s.Ingestion[name] = Ingestion{Container: job.Container, Trigger: IngestionTrigger(job.Trigger), Inputs: job.Inputs}
	}
	for name, svc := range s.Services {
		if _, ok := s.Jobs[name]; ok {
			return fmt.Errorf("services.%s: jobs also has an entry named %s; names must be unique across jobs and services", name, name)
		}
		s.Ingestion[name] = Ingestion{Container: svc.Container, Trigger: IngestionTrigger{Type: "webhook"}, Inputs: svc.Inputs}
	}
	s.Jobs, s.Services = nil, nil
	return nil
}
