package deploy

import (
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	SchemaV1 = "deploy/v1"

	FileName = "astropods.deploy.yml"

	SizingFixed = "fixed"
	SizingAuto  = "auto"

	OverlapSkip    = "skip"
	OverlapAllow   = "allow"
	OverlapReplace = "replace"

	maxEnvironmentNameLen = 64
	maxDocumentBytes      = 64 * 1024
)

var ErrInvalidDocument = errors.New("invalid deploy document")

var knownAdapters = []string{"web", "slack", "mesh"}

var overlapPolicies = []string{OverlapSkip, OverlapAllow, OverlapReplace}

type Document struct {
	Spec         string
	Environments map[string]Environment
}

type Environment struct {
	Branch     string
	Cluster    string
	Interfaces []string
	Public     *Public
	Variables  map[string]Variable
	Models     map[string]string
	// Schedules is the deprecated form of Ingestion; an environment sets one or the
	// other.
	Schedules map[string]string
	Ingestion map[string]Ingestion
	Knowledge map[string]string
	Resources *Resources
}

// Ingestion configures the runs of one scheduled ingestion. An empty field
// keeps the deployment's current value.
type Ingestion struct {
	Schedule string
	Overlap  string
	Timeout  string
}

type Public struct {
	Web    *bool
	Custom *bool
}

// Variable holds a literal Value, a Ref to an environment or account variable,
// a File that ResolveFiles reads into Value, or Clear.
type Variable struct {
	Value string
	Ref   string
	// File is a cleaned, slash-separated path relative to the folder that holds
	// the deploy file.
	File string
	// Clear drops the deployment's stored value, so the blueprint's default applies.
	Clear bool
}

type Resources struct {
	Agent     *Compute
	Knowledge map[string]Compute
	Ingestion map[string]Compute
}

// Compute sizes a component. The embedded Size applies when Sizing is
// SizingFixed, and Min and Max apply when it is SizingAuto. An empty Sizing
// keeps the component's current sizing and sets only Storage.
type Compute struct {
	Sizing string
	Size
	Min *Size
	Max *Size
	// HighAvailability runs a persistent postgres knowledge entry as a
	// 3-instance database cluster. Only knowledge entries accept it.
	HighAvailability *bool
	// Storage sizes the component's volume. Only the agent and knowledge
	// entries accept it.
	Storage *Storage
}

type Storage struct {
	Size string
}

type Size struct {
	CPU    string
	Memory string
}

type rawDocument struct {
	Spec         string                    `yaml:"spec"`
	Environments map[string]rawEnvironment `yaml:"environments"`
}

type rawEnvironment struct {
	Branch     string                  `yaml:"branch"`
	Cluster    string                  `yaml:"cluster"`
	Interfaces []string                `yaml:"interfaces"`
	Public     *rawPublic              `yaml:"public"`
	Variables  map[string]Variable     `yaml:"variables"`
	Models     map[string]string       `yaml:"models"`
	Schedules  map[string]string       `yaml:"schedules"`
	Ingestion  map[string]rawIngestion `yaml:"ingestion"`
	Knowledge  map[string]string       `yaml:"knowledge"`
	Resources  *rawResources           `yaml:"resources"`
}

type rawIngestion struct {
	Schedule string `yaml:"schedule"`
	Overlap  string `yaml:"overlap"`
	Timeout  string `yaml:"timeout"`
}

type rawPublic struct {
	Web    *bool `yaml:"web"`
	Custom *bool `yaml:"custom"`
}

type rawResources struct {
	Agent        *rawCompute           `yaml:"agent"`
	Models       map[string]rawCompute `yaml:"models"`
	Knowledge    map[string]rawCompute `yaml:"knowledge"`
	Integrations map[string]rawCompute `yaml:"integrations"`
	Ingestion    map[string]rawCompute `yaml:"ingestion"`
}

type rawCompute struct {
	Sizing           string `yaml:"sizing"`
	rawSize          `yaml:",inline"`
	Min              *rawSize    `yaml:"min"`
	Max              *rawSize    `yaml:"max"`
	HighAvailability *bool       `yaml:"high_availability"`
	Storage          *rawStorage `yaml:"storage"`
}

type rawStorage struct {
	Size string `yaml:"size"`
}

type rawSize struct {
	CPU    string `yaml:"cpu"`
	Memory string `yaml:"memory"`
}

func (v *Variable) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.ScalarNode:
		*v = Variable{Value: node.Value}
		return nil
	case yaml.MappingNode:
		if len(node.Content) != 2 || node.Content[1].Kind != yaml.ScalarNode {
			return fmt.Errorf("line %d: %s", node.Line, variableForms)
		}
		value := strings.TrimSpace(node.Content[1].Value)
		switch node.Content[0].Value {
		case "ref":
			if value == "" {
				return fmt.Errorf("line %d: ref must name a variable", node.Line)
			}
			*v = Variable{Ref: value}
		case "file":
			file, err := cleanFilePath(value)
			if err != nil {
				return fmt.Errorf("line %d: %w", node.Line, err)
			}
			*v = Variable{File: file}
		case "clear":
			var clear bool
			if err := node.Content[1].Decode(&clear); err != nil || !clear {
				return fmt.Errorf("line %d: clear takes true; leave the variable out to keep its value", node.Line)
			}
			*v = Variable{Clear: true}
		default:
			return fmt.Errorf("line %d: %s", node.Line, variableForms)
		}
		return nil
	default:
		return fmt.Errorf("line %d: %s", node.Line, variableForms)
	}
}

const variableForms = "a variable is a value, { ref: NAME }, { file: PATH }, or { clear: true }"

// cleanFilePath accepts only a slash-separated path inside the deploy file's folder.
func cleanFilePath(raw string) (string, error) {
	first, _, _ := strings.Cut(raw, "/")
	switch {
	case raw == "":
		return "", errors.New("file must name a path")
	case strings.Contains(raw, `\`):
		return "", fmt.Errorf("file %q: separate folders with /", raw)
	case path.IsAbs(raw), strings.Contains(first, ":"):
		return "", fmt.Errorf("file %q must be relative to the folder that holds %s", raw, FileName)
	}
	cleaned := path.Clean(raw)
	if cleaned == "." {
		return "", fmt.Errorf("file %q names a folder, not a file", raw)
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("file %q is outside the folder that holds %s", raw, FileName)
	}
	return cleaned, nil
}

// Parse validates an astropods.deploy.yml document offline. It does not check
// that clusters, variables, models, or knowledge stores exist.
func Parse(yamlText string) (Document, error) {
	if len(yamlText) > maxDocumentBytes {
		return Document{}, invalidDocument("document is %d bytes, exceeding %d", len(yamlText), maxDocumentBytes)
	}

	raw, err := decodeStrict(yamlText)
	if err != nil {
		return Document{}, err
	}
	if raw.Spec != SchemaV1 {
		return Document{}, invalidDocument("spec must be %q, got %q", SchemaV1, raw.Spec)
	}
	if len(raw.Environments) == 0 {
		return Document{}, invalidDocument("environments must name at least one environment")
	}

	envs := make(map[string]Environment, len(raw.Environments))
	for name, r := range raw.Environments {
		if trimmed := strings.TrimSpace(name); trimmed == "" || trimmed != name || len([]rune(name)) > maxEnvironmentNameLen {
			return Document{}, invalidDocument("environment %q: name must be 1 to %d characters with no surrounding spaces", name, maxEnvironmentNameLen)
		}
		env, err := normalizeEnvironment(r)
		if err != nil {
			return Document{}, invalidDocument("environment %q: %v", name, err)
		}
		envs[name] = env
	}
	return Document{Spec: raw.Spec, Environments: envs}, nil
}

// Names returns the environment names in sorted order.
func (d Document) Names() []string {
	names := make([]string, 0, len(d.Environments))
	for name := range d.Environments {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func decodeStrict(yamlText string) (rawDocument, error) {
	var raw rawDocument
	dec := yaml.NewDecoder(strings.NewReader(yamlText))
	dec.KnownFields(true)
	if err := dec.Decode(&raw); err != nil && !errors.Is(err, io.EOF) {
		return rawDocument{}, invalidDocument("%v", err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return rawDocument{}, invalidDocument("document must contain exactly one YAML document")
	}
	return raw, nil
}

func normalizeEnvironment(r rawEnvironment) (Environment, error) {
	if r.Branch != "" && strings.TrimSpace(r.Branch) != r.Branch {
		return Environment{}, fmt.Errorf("branch %q has surrounding spaces", r.Branch)
	}
	for _, a := range r.Interfaces {
		if !slices.Contains(knownAdapters, a) {
			return Environment{}, fmt.Errorf("interfaces: unknown interface %q, expected one of %s", a, strings.Join(knownAdapters, ", "))
		}
	}
	if r.Public != nil && r.Interfaces == nil {
		return Environment{}, errors.New("public needs interfaces in the same environment")
	}
	for name, v := range r.Variables {
		if name == "" {
			return Environment{}, errors.New("variables: a variable needs a name")
		}
		if v.Ref == "" && v.Value == "" && v.File == "" && !v.Clear {
			return Environment{}, fmt.Errorf("variables: %s has no value", name)
		}
	}
	if len(r.Schedules) > 0 && len(r.Ingestion) > 0 {
		return Environment{}, errors.New("set schedules or ingestion, not both; ingestion replaces schedules")
	}
	ingestion, err := normalizeIngestion(r.Ingestion)
	if err != nil {
		return Environment{}, fmt.Errorf("ingestion: %w", err)
	}

	env := Environment{
		Branch:     r.Branch,
		Cluster:    strings.TrimSpace(r.Cluster),
		Interfaces: r.Interfaces,
		Variables:  r.Variables,
		Models:     r.Models,
		Schedules:  r.Schedules,
		Ingestion:  ingestion,
		Knowledge:  r.Knowledge,
	}
	if r.Public != nil {
		env.Public = &Public{Web: r.Public.Web, Custom: r.Public.Custom}
	}
	if r.Resources != nil {
		res, err := normalizeResources(*r.Resources)
		if err != nil {
			return Environment{}, fmt.Errorf("resources: %w", err)
		}
		env.Resources = res
	}
	return env, nil
}

func normalizeResources(r rawResources) (*Resources, error) {
	if len(r.Models) > 0 {
		return nil, fmt.Errorf("models: a model runs on its provider and takes no resources")
	}
	if len(r.Integrations) > 0 {
		return nil, fmt.Errorf("integrations: an integration runs on its provider and takes no resources")
	}
	res := &Resources{}
	if r.Agent != nil {
		c, err := normalizeCompute("agent", *r.Agent, computeOptions{storage: true})
		if err != nil {
			return nil, err
		}
		res.Agent = &c
	}
	groups := []struct {
		label string
		in    map[string]rawCompute
		out   *map[string]Compute
		opts  computeOptions
	}{
		{"knowledge", r.Knowledge, &res.Knowledge, computeOptions{ha: true, storage: true}},
		{"ingestion", r.Ingestion, &res.Ingestion, computeOptions{}},
	}
	for _, g := range groups {
		if len(g.in) == 0 {
			continue
		}
		*g.out = make(map[string]Compute, len(g.in))
		for name, rc := range g.in {
			c, err := normalizeCompute(g.label+"."+name, rc, g.opts)
			if err != nil {
				return nil, err
			}
			(*g.out)[name] = c
		}
	}
	return res, nil
}

type computeOptions struct {
	ha      bool
	storage bool
}

func normalizeCompute(label string, r rawCompute, opts computeOptions) (Compute, error) {
	c := Compute{
		Sizing:           strings.TrimSpace(r.Sizing),
		Size:             normalizeSize(r.rawSize),
		HighAvailability: r.HighAvailability,
	}
	if r.Storage != nil {
		if !opts.storage {
			return Compute{}, fmt.Errorf("%s: storage is available only for the agent and knowledge entries", label)
		}
		size := strings.TrimSpace(r.Storage.Size)
		if size == "" {
			return Compute{}, fmt.Errorf("%s: storage needs a size", label)
		}
		c.Storage = &Storage{Size: size}
	}
	if r.HighAvailability != nil && !opts.ha {
		return Compute{}, fmt.Errorf("%s: high_availability is available only for a knowledge entry", label)
	}
	if r.HighAvailability != nil && *r.HighAvailability && c.Sizing == SizingAuto {
		return Compute{}, fmt.Errorf("%s: high_availability needs sizing %s", label, SizingFixed)
	}
	switch c.Sizing {
	case SizingFixed:
		if r.Min != nil || r.Max != nil {
			return Compute{}, fmt.Errorf("%s: min and max need sizing auto", label)
		}
		if c.CPU == "" && c.Memory == "" {
			return Compute{}, fmt.Errorf("%s: sizing fixed needs cpu or memory", label)
		}
	case SizingAuto:
		if c.CPU != "" || c.Memory != "" {
			return Compute{}, fmt.Errorf("%s: cpu and memory need sizing fixed, use min and max for sizing auto", label)
		}
		var err error
		if c.Min, err = normalizeBound(label+".min", r.Min); err != nil {
			return Compute{}, err
		}
		if c.Max, err = normalizeBound(label+".max", r.Max); err != nil {
			return Compute{}, err
		}
	case "":
		if c.Storage == nil || c.CPU != "" || c.Memory != "" || r.Min != nil || r.Max != nil || r.HighAvailability != nil {
			return Compute{}, fmt.Errorf("%s: sizing is required, set %s or %s", label, SizingFixed, SizingAuto)
		}
	default:
		return Compute{}, fmt.Errorf("%s: sizing must be %s or %s, got %q", label, SizingFixed, SizingAuto, c.Sizing)
	}
	return c, nil
}

func normalizeSize(r rawSize) Size {
	return Size{CPU: strings.TrimSpace(r.CPU), Memory: strings.TrimSpace(r.Memory)}
}

func normalizeBound(label string, r *rawSize) (*Size, error) {
	if r == nil {
		return nil, nil
	}
	b := normalizeSize(*r)
	if b.CPU == "" && b.Memory == "" {
		return nil, fmt.Errorf("%s sets neither cpu nor memory", label)
	}
	return &b, nil
}

func normalizeIngestion(in map[string]rawIngestion) (map[string]Ingestion, error) {
	if len(in) == 0 {
		return nil, nil
	}
	out := make(map[string]Ingestion, len(in))
	for name, r := range in {
		ing := Ingestion{
			Schedule: strings.TrimSpace(r.Schedule),
			Overlap:  strings.TrimSpace(r.Overlap),
			Timeout:  strings.TrimSpace(r.Timeout),
		}
		if ing == (Ingestion{}) {
			return nil, fmt.Errorf("%s sets none of schedule, overlap, or timeout", name)
		}
		if ing.Overlap != "" && !slices.Contains(overlapPolicies, ing.Overlap) {
			return nil, fmt.Errorf("%s: overlap is %q, expected one of %s", name, ing.Overlap, strings.Join(overlapPolicies, ", "))
		}
		if ing.Timeout != "" {
			if _, err := ParseTimeout(ing.Timeout); err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
		}
		out[name] = ing
	}
	return out, nil
}

// ParseTimeout parses an ingestion run timeout such as "90m" or "6h". It
// must be a positive whole number of seconds.
func ParseTimeout(s string) (time.Duration, error) {
	d, err := time.ParseDuration(strings.TrimSpace(s))
	if err != nil {
		return 0, fmt.Errorf("timeout %q is not a duration such as 90m or 6h", s)
	}
	if d < time.Second || d%time.Second != 0 {
		return 0, fmt.Errorf("timeout %q must be a positive whole number of seconds", s)
	}
	return d, nil
}

func invalidDocument(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidDocument, fmt.Sprintf(format, args...))
}
