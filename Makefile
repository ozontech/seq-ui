IMAGE ?= ghcr.io/ozontech/seq-ui
VERSION ?= $(shell git describe --abbrev=4 --dirty --always --tags)
TIME := $(shell date '+%Y-%m-%d_%H:%M:%S')

MIGRATION_DSN ?= postgresql://localhost/postgres?sslmode=disable&user=postgres&password=postgres
MIGRATION_DSN_CLICKHOUSE ?= tcp://default@localhost:9000/seq_ui_server
SOURCE_CONFIG ?= config/config.local.yaml

LOCAL_BIN := $(CURDIR)/bin

GOLANGCI_LINT_VER=2.14.0
GCI_VER=0.14.0
PROTOC_GEN_GO_VER=1.36.12
PROTOC_GEN_GO_GRPC_VER=1.6.2
MOCKGEN_VER=0.6.0
SWAG_VER=1.16.6

export GOBIN=$(LOCAL_BIN)

.PHONY: build-bin
build-bin:
	$(info Building binaries)
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
		-trimpath \
		-ldflags "-X github.com/ozontech/seq-ui/buildinfo.Version=${VERSION} \
				  -X github.com/ozontech/seq-ui/buildinfo.BuildTime=${TIME}" \
		-o ${LOCAL_BIN}/seq-ui \
		./cmd/seq-ui

.PHONY: build-image
build-image:
	$(info Building image)
	docker buildx build --platform linux/amd64 \
		--build-arg VERSION=${VERSION} \
		--build-arg BUILD_TIME=${TIME} \
		--file build/package/Dockerfile \
		-t ${IMAGE}:${VERSION} \
		.

.PHONY: push-image
push-image: build-image
	docker push ${IMAGE}:${VERSION}

.PHONY: build-migration-image
build-migration-image:
	$(info Building pg-migration image)
	docker buildx build --platform linux/amd64 \
		--build-arg VERSION=${VERSION} \
		--build-arg BUILD_TIME=${TIME} \
		--file migration/Dockerfile \
		-t ${IMAGE}-pg-migration:${VERSION} \
		.

.PHONY: push-migration-image
push-migration-image: build-migration-image
	docker push ${IMAGE}-pg-migration:${VERSION}

.PHONY: run
run: .check-config
	go run ./cmd/seq-ui -config=config/config.local.yaml

.PHONY: config-migrate
config-migrate:
	go run ./cmd/config-migrate -source=${SOURCE_CONFIG}

.PHONY: .check-config
.check-config:
	@if [ ! -f config/config.local.yaml ]; then\
		cp config/config.example.yaml config/config.local.yaml;\
	fi

.PHONY: clean
clean:
	rm -rf bin

.PHONY: test
test:
	CGO_ENABLED=1 go test -count=1 -v -race ./...

.PHONY: lint
lint:
	go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v$(GOLANGCI_LINT_VER) run \
		--new-from-rev=origin/main --config=.golangci.yaml --timeout=5m

.PHONY: lint-full
lint-full:
	go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v$(GOLANGCI_LINT_VER) run \
		--config=.golangci.yaml --timeout=5m

.PHONY: gci
gci:
	go run github.com/daixiang0/gci@v$(GCI_VER) write . \
		-s standard -s default -s localmodule --skip-generated

.PHONY: deps
deps: .protoc-plugins .install-tools

SEQPROXY_MOCK_INTERFACES = SeqProxyApiClient,SeqProxyApiServer,UnsafeSeqProxyApiServer
SEQPROXY_MOCK_CLIENT_STREAMS = SeqProxyApi_FetchClient,SeqProxyApi_ExportClient,SeqProxyApi_ExportAsyncSearchClient
SEQPROXY_MOCK_SERVER_STREAMS = SeqProxyApi_FetchServer,SeqProxyApi_ExportServer,SeqProxyApi_ExportAsyncSearchServer
PDP_MOCK_INTERFACES = AccessPolicyServiceClient,AccessPolicyServiceServer,UnsafeAccessPolicyServiceServer

.PHONY: mock
mock:
	PATH="$(LOCAL_BIN):$(PATH)" mockgen \
		-destination=internal/pkg/service/errorgroups/mock/service.go \
		github.com/ozontech/seq-ui/internal/pkg/service/errorgroups \
		Service
	PATH="$(LOCAL_BIN):$(PATH)" mockgen \
		-source=internal/pkg/repository/repository.go \
		-destination=internal/pkg/repository/mock/repository.go
	PATH="$(LOCAL_BIN):$(PATH)" mockgen \
		-destination=internal/pkg/repository_ch/mock/repository_ch.go \
		-package=mock_repositorych \
		github.com/ozontech/seq-ui/internal/pkg/repository_ch \
		Repository
	PATH="$(LOCAL_BIN):$(PATH)" mockgen \
		-destination=internal/pkg/repository_ch/mock/ch_driver.go \
		-package=mock_repositorych \
		github.com/ClickHouse/clickhouse-go/v2/lib/driver \
		Conn,Rows,Row
	PATH="$(LOCAL_BIN):$(PATH)" mockgen \
		-source=internal/pkg/client/seqdb/client.go \
		-destination=internal/pkg/client/seqdb/mock/client.go
	PATH="$(LOCAL_BIN):$(PATH)" mockgen \
		-source=internal/pkg/client/pdp/client.go \
		-destination=internal/pkg/client/pdp/mock/client.go
	PATH="$(LOCAL_BIN):$(PATH)" mockgen \
        -destination=internal/pkg/client/seqdb/seqproxyapi/v1/mock/seq_proxy_api_grpc.pb.go \
        -package=mock_seqproxyapi \
        github.com/ozontech/seq-ui/internal/pkg/client/seqdb/seqproxyapi/v1 \
        $(SEQPROXY_MOCK_INTERFACES),$(SEQPROXY_MOCK_SERVER_STREAMS),$(SEQPROXY_MOCK_CLIENT_STREAMS)
	PATH="$(LOCAL_BIN):$(PATH)" mockgen \
		-destination=internal/pkg/client/pdp/pdpapi/v1/mock/access_policy_api_grpc.pb.go \
		-package=mock_pdpapi \
		github.com/ozontech/seq-ui/internal/pkg/client/pdp/pdpapi/v1 \
		$(PDP_MOCK_INTERFACES)
	PATH="$(LOCAL_BIN):$(PATH)" mockgen \
		-source=internal/pkg/cache/cache.go \
		-destination=internal/pkg/cache/mock/cache.go
	PATH="$(LOCAL_BIN):$(PATH)" mockgen \
		-destination=internal/app/auth/mock/auth.go \
		github.com/ozontech/seq-ui/internal/app/auth \
		OIDCProvider,JWTProvider
	PATH="$(LOCAL_BIN):$(PATH)" mockgen \
		-destination=internal/pkg/service/dashboards/mock/service.go \
		github.com/ozontech/seq-ui/internal/pkg/service/dashboards \
		Service
	PATH="$(LOCAL_BIN):$(PATH)" mockgen \
		-destination=internal/pkg/service/async_searches/mock/service.go \
		github.com/ozontech/seq-ui/internal/pkg/service/async_searches \
		Service
	PATH="$(LOCAL_BIN):$(PATH)" mockgen \
		-destination=internal/pkg/service/userprofile/mock/service.go \
		github.com/ozontech/seq-ui/internal/pkg/service/userprofile \
		Service
	PATH="$(LOCAL_BIN):$(PATH)" mockgen \
		-destination=internal/pkg/service/massexport/mock/service.go \
		github.com/ozontech/seq-ui/internal/pkg/service/massexport \
		Service
	PATH="$(LOCAL_BIN):$(PATH)" mockgen \
		-destination=internal/pkg/service/admin/mock/service.go \
		github.com/ozontech/seq-ui/internal/pkg/service/admin \
		Service

.PHONY: protoc
protoc:
	PATH="$(LOCAL_BIN):$(PATH)" protoc \
		-I api \
		--go_out=pkg --go_opt=paths=source_relative \
		--go-grpc_out=pkg --go-grpc_opt=paths=source_relative,require_unimplemented_servers=false \
		$(shell find api -name '*.proto' | grep -v vendor)
	PATH="$(LOCAL_BIN):$(PATH)" protoc \
		-I internal/pkg/client/seqdb/seqproxyapi \
    	--go_out=internal/pkg/client/seqdb/seqproxyapi --go_opt=paths=source_relative \
    	--go-grpc_out=internal/pkg/client/seqdb/seqproxyapi --go-grpc_opt=paths=source_relative,require_unimplemented_servers=false \
    	$(shell find internal/pkg/client/seqdb/seqproxyapi -name '*.proto')
	PATH="$(LOCAL_BIN):$(PATH)" protoc \
		-I internal/pkg/client/pdp/pdpapi \
		--go_out=internal/pkg/client/pdp/pdpapi --go_opt=paths=source_relative \
		--go-grpc_out=internal/pkg/client/pdp/pdpapi --go-grpc_opt=paths=source_relative,require_unimplemented_servers=false \
		$(shell find internal/pkg/client/pdp/pdpapi -name '*.proto')

.PHONY: swagger
swagger:
	PATH="$(LOCAL_BIN):$(PATH)" swag fmt \
		-g registrar.go \
		-d internal/api
	PATH="$(LOCAL_BIN):$(PATH)" swag init \
		-q \
		-g registrar.go \
		-d internal/api \
		-o swagger \
		-ot json

.PHONY: generate
generate: protoc mock swagger

.PHONY: .protoc-plugins
.protoc-plugins:
	$(info Downloading protoc plugins)
	go install google.golang.org/protobuf/cmd/protoc-gen-go@v$(PROTOC_GEN_GO_VER)
	go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v$(PROTOC_GEN_GO_GRPC_VER)

.PHONY: .install-tools
.install-tools:
	$(info Downloading tools)
	go install go.uber.org/mock/mockgen@v$(MOCKGEN_VER)
	go install github.com/swaggo/swag/cmd/swag@v$(SWAG_VER)

.PHONY: cover
cover:
	go test -v -race -count=1 -coverprofile=coverage.out ./...
	go tool cover -html=coverage.out
	rm coverage.out

.PHONY: migrate
migrate:
	goose -dir='migration' postgres "$(MIGRATION_DSN)" up

.PHONY: undo-last-migration
undo-last-migration:
	goose -dir='migration' postgres "$(MIGRATION_DSN)" down

.PHONY: migrate-ch
migrate-ch:
	goose -dir='migration_ch' clickhouse "$(MIGRATION_DSN_CLICKHOUSE)" up

.PHONY: undo-last-migration-ch
undo-last-migration-ch:
	goose -dir='migration_ch' clickhouse "$(MIGRATION_DSN_CLICKHOUSE)" down
