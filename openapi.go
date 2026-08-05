package adapter

import _ "embed"

// OpenAPISpec is the embedded OpenAPI document served at GET /openapi.yaml.
// Keeping it embedded means the served spec can never drift from the binary.
//
//go:embed docs/openapi.yaml
var OpenAPISpec []byte
