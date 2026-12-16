module github.com/gopernicus/gopernicus/examples/cms

go 1.26.10

require (
	github.com/gopernicus/gopernicus/integrations/datastores/turso v0.11.0
	github.com/gopernicus/gopernicus/integrations/tracing/otel v0.3.0
	github.com/gopernicus/gopernicus/pockets/cms v0.7.0
	github.com/gopernicus/gopernicus/pockets/cms/stores/turso v0.4.0
	github.com/gopernicus/gopernicus/pockets/cms/views/base v0.0.0
	github.com/gopernicus/gopernicus/pockets/cms/views/goth v0.3.0
	github.com/gopernicus/gopernicus/sdk v0.25.0
	github.com/gopernicus/gopernicus/ui/goth v0.2.1
	golang.org/x/image v0.46.0
)

require (
	github.com/a-h/templ v0.3.1020 // indirect
	github.com/antlr4-go/antlr/v4 v4.13.0 // indirect
	github.com/cenkalti/backoff/v5 v5.0.3 // indirect
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/coder/websocket v1.8.12 // indirect
	github.com/go-logr/logr v1.4.4 // indirect
	github.com/go-logr/stdr v1.2.2 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/gopernicus/gopernicus/pockets v0.1.0
	github.com/grpc-ecosystem/grpc-gateway/v2 v2.29.0 // indirect
	github.com/tursodatabase/libsql-client-go v0.0.0-20260528064733-9d5d30a29a60 // indirect
	go.opentelemetry.io/auto/sdk v1.2.1 // indirect
	go.opentelemetry.io/otel v1.45.0 // indirect
	go.opentelemetry.io/otel/exporters/otlp/otlptrace v1.45.0 // indirect
	go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc v1.45.0 // indirect
	go.opentelemetry.io/otel/exporters/stdout/stdouttrace v1.44.0 // indirect
	go.opentelemetry.io/otel/metric v1.45.0 // indirect
	go.opentelemetry.io/otel/sdk v1.45.0 // indirect
	go.opentelemetry.io/otel/trace v1.45.0 // indirect
	go.opentelemetry.io/proto/otlp v1.11.0 // indirect
	golang.org/x/exp v0.0.0-20240325151524-a685a6edb6d8 // indirect
	golang.org/x/net v0.64.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.44.0 // indirect
	google.golang.org/genproto/googleapis/api v0.0.0-20260803160001-6ac0973c030d // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20260803160001-6ac0973c030d // indirect
	google.golang.org/grpc v1.83.0 // indirect
	google.golang.org/protobuf v1.36.11 // indirect
)

// Pre-tag: pockets/cms/views/base has no release yet; drop at its first tag.
replace github.com/gopernicus/gopernicus/pockets/cms/views/base => ../../pockets/cms/views/base
