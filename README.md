<div align="center">

# astro-spec

**Parser and type definitions for the Astro AI agent specification (`astropods.yml`).**

[![Go Reference](https://pkg.go.dev/badge/github.com/astropods/astro-spec.svg)](https://pkg.go.dev/github.com/astropods/astro-spec)
[![Go Version](https://img.shields.io/badge/go-1.24-00ADD8?logo=go&logoColor=white)](go.mod)

[Spec Reference](https://docs.astropods.com/astropods-package-spec) · [Installation](#installation) · [Usage](#usage) · [The Spec](#the-spec) · [API](#api-surface)

</div>

---

## Overview

`astro-spec` is the single source of truth for how an agent's declarative
configuration is parsed and validated across the Astro platform. It is consumed
as a shared Go module by both:

- **`astro-cli`** — builds, pushes, and registers agents, and
- **`astro-server`** — deploys them to the cluster,

so the two always agree on the meaning of an `astropods.yml`. The package also
emits a JSON Schema for editor autocomplete and validation.

> 📖 For the complete field-by-field specification, see the
> [**Astro Package Spec reference**](https://docs.astropods.com/astropods-package-spec).

## Installation

```sh
go get github.com/astropods/astro-spec
```

```go
import spec "github.com/astropods/astro-spec"
```

Requires **Go 1.24+**.

## Usage

Parse an `astropods.yml` from disk:

```go
s, err := spec.ParseFile("astropods.yml")
if err != nil {
    log.Fatalf("invalid spec: %v", err)
}
fmt.Println(s.Name, "→", s.Agent.Image)
```

| Function                | Input             | Validation            |
|-------------------------|-------------------|-----------------------|
| `Parse(data []byte)`    | in-memory bytes   | syntax only           |
| `ParseString(s string)` | in-memory string  | syntax only           |
| `ParseFile(path)`       | file on disk      | syntax only           |
| `ParseSpec(path)`       | file on disk      | required-field checks |

## The Spec

An `AstroSpec` describes one agent and its supporting components:

| Field          | Purpose                                            |
|----------------|----------------------------------------------------|
| `spec`         | Spec version — must be `blueprint/v1`              |
| `name`         | Unique agent name                                  |
| `meta`         | **Deprecated — omit.** `description`/`tags` moved to the Agent Card (v1.2); `visibility` to the platform UI/API (v1.5) |
| `agent`        | The main agent container (image or build)          |
| `models`       | Models, each served by a provider                  |
| `knowledge`    | Knowledge store containers                         |
| `integrations` | Integrations, each served by a provider            |
| `providers`    | Custom provider definitions                        |
| `inputs`       | User-supplied inputs injected into every container |
| `ingestion`    | Data ingestion pipelines                           |
| `dev`          | Local development overrides                        |
| `sandbox`      | The agent's sandbox and what it contains           |
| `connections`  | Accounts the agent uses as the chatting user       |

### Example

```yaml
spec: blueprint/v1
name: support-agent

agent:
  image: ghcr.io/acme/support-agent:latest
  interfaces:
    frontend: true
    messaging: true

models:
  primary:
    provider: anthropic
  backup:
    provider: openai

knowledge:
  docs:
    provider: qdrant

integrations:
  github:
    provider: github

ingestion:
  docs-sync:
    container:
      image: acme/docs-ingest:latest
      environment:
        SOURCE_REPO: acme/handbook
    trigger:
      type: schedule
```

Components can reference one another with `${...}` references (for example, an
agent reading a knowledge store's connection URL).

## API Surface

| Area              | Functions                                                                                     |
|-------------------|-----------------------------------------------------------------------------------------------|
| **Parsing**       | `Parse`, `ParseString`, `ParseFile`, `ParseSpec`                                              |
| **Validation**    | `ValidateName`, `ValidateVarName`, `SecretDefaultViolations`, `DeprecationWarnings`           |
| **Env resolution**| `ResolveEnvVars`, `AllCredentialKeys`, `AgentConnectionKeys`, and related credential-key helpers |
| **Providers**     | `LookupBuiltin`, `GetProvider`, `IsCloudModelProvider`, `IsGatewayModelProvider`, `CredentialKeys` |
| **JSON Schema**   | `Schema()` — returns the embedded JSON Schema                                                  |

## Evaluation sets

`eval` (`github.com/astropods/astro-spec/eval`) parses and validates
`EVALUATION.yaml`, the document a builder uses to define a custom
per-agent evaluation set:

```go
import evalspec "github.com/astropods/astro-spec/eval"

result, err := evalspec.Parse(yamlText, promptFiles)
```

`Parse` checks structure and preset-reference names offline; it never
resolves a preset ref to its prompt text.

## Deploy files

`deploy` (`github.com/astropods/astro-spec/deploy`) parses and validates
`astropods.deploy.yml`, which declares a blueprint's environments, and maps
each environment onto a deployment-template request body:

```go
import deployspec "github.com/astropods/astro-spec/deploy"

doc, err := deployspec.Parse(yamlText)
for _, name := range doc.Names() {
	req := doc.Environments[name].TemplateRequest()
}
```

`Parse` checks structure offline. It doesn't check that clusters, variables,
models, or knowledge stores exist.

A variable is a literal, `{ ref: NAME }`, `{ file: PATH }`, or `{ clear: true }`.
A variable the file leaves out keeps the deployment's stored value. `{ clear: true }`
drops that value, so the blueprint's default applies. `Parse` accepts a
`file` path only if it is relative to the deploy file's folder and stays
inside it. `ResolveFiles` reads each file through the caller's reader before
`TemplateRequest`. The CLI reads from disk, and astro-server reads from the
repo at the build's commit:

```go
env, err := doc.Environments[name].ResolveFiles(func(path string) ([]byte, error) {
	return readUpTo(path, deployspec.MaxVariableFileBytes+1) // return ErrFileNotFound if absent
})
req := env.TemplateRequest()
```

`ResolveFiles` refuses a file that is missing, empty, larger than 256 KB, or not
text, with a `*FileError` that names the variable and the path. It drops a
leading byte-order mark.

A `resources` entry names its `sizing`, unless it sets only `storage`. A
`fixed` entry sets `cpu`,
`memory`, or both. An `auto` entry may set `min` and `max` bounds, each with
the same `cpu` and `memory` keys:

```yaml
resources:
  agent: { sizing: fixed, cpu: "1", memory: 2Gi }
  models:
    default: { sizing: auto, min: { memory: 512Mi }, max: { cpu: "2", memory: 4Gi } }
  knowledge:
    docs: { sizing: auto }
```

A knowledge entry may also set `high_availability: true`, with `sizing: fixed`.
astro-server then runs a persistent `postgres` entry as a 3-instance database
cluster. It accepts the setting only on a new deployment:

```yaml
resources:
  knowledge:
    memory: { sizing: fixed, cpu: 500m, memory: 1Gi, high_availability: true }
```

The agent and a knowledge entry may set `storage.size`, the size of the
component's volume. An entry with only `storage` keeps its current sizing. astro-server
accepts `disk` only on a persistent knowledge entry, and refuses a size
smaller than the deployed one:

```yaml
resources:
  agent: { storage: { size: 20Gi } }
  knowledge:
    docs: { sizing: auto, storage: { size: 50Gi } }
```

## JSON Schema

`astropods.schema.json` is generated by reflecting over the Go types.
Regenerate it after changing any spec type:

```sh
go generate ./...
# equivalently:
go run ./cmd/generate-schema
```

## Development

```sh
go test ./...
```

When you change a spec type, keep `astropods.schema.json` in sync by
regenerating it (see [JSON Schema](#json-schema)).

## Contributing

Contributions are welcome. Please open an issue or pull request. Before
submitting, make sure the tests pass (`go test ./...`) and, if you touched any
spec type, that the JSON Schema has been regenerated.

## License

Part of the [Astro AI](https://docs.astropods.com) platform. Licensed under the
[Apache License 2.0](LICENSE) — Copyright 2026 Postman Inc.
