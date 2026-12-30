GO ?= GO111MODULE=on CGO_ENABLED=0 go
GO_TEST ?= CGO_ENABLED=1 go
GOOS ?= $(shell $(GO) version | cut -d' ' -f4 | cut -d'/' -f1)
GOARCH ?= $(shell $(GO) version | cut -d' ' -f4 | cut -d'/' -f2)

CMD_GO_FILES ?= ./cmd/yafe

export GO111MODULE=on

PNPM ?= pnpm
GRYPE ?= grype

BIN_DIR = $(shell pwd)/bin
TEST_DIR = $(shell pwd)/coverage
WEB_DIR = $(shell pwd)/internal/frontend/app
WEB_BUILD_DIR = $(shell pwd)/internal/frontend/app/dist
WEB_NODE_DIR = $(shell pwd)/internal/frontend/app/node_modules
WEB_COVERAGE_DIR = $(shell pwd)/internal/frontend/app/coverage
WEB_CI_DIR = $(shell pwd)/internal/frontend/app/ci/*.xml
CHART_DIR = $(shell pwd)/chart

clean: clean-server clean-web
clean-server:
	@rm -rf ${BIN_DIR}
	@rm -rf ${TEST_DIR}
	@$(GO) clean -testcache
clean-web:
	@rm -rf ${WEB_BUILD_DIR}
	@rm -rf ${WEB_NODE_DIR}
	@rm -rf ${WEB_COVERAGE_DIR}
	@rm -rf ${WEB_CI_DIR}
	@rm -f ${WEB_DIR}/.eslintcache
	@rm -rf ${WEB_DIR}/test-results ${WEB_DIR}/playwright-report

dependencies: dependencies-web dependencies-server
dependencies-server:
	$(GO) mod download
dependencies-web:
	cd ${WEB_DIR}; $(PNPM) install --frozen-lockfile
playwright-sync:
	version=$$(nix eval --raw --inputs-from . nixpkgs#playwright-driver.version) && cd ${WEB_DIR} && $(PNPM) add -E -D "@playwright/test@$$version"

checkstyle: checkstyle-web checkstyle-server checkstyle-chart
checkstyle-server:
	golangci-lint cache clean
	golangci-lint run
checkstyle-web:
	cd ${WEB_DIR}; $(PNPM) run checkstyle
checkstyle-chart:
	helm lint --strict ${CHART_DIR}/yafe --set secretEnv.YAFE_SECRETS_KEY=lint --set secretEnv.YAFE_AUTH_KEY=lint
	helm template ${CHART_DIR}/yafe -f ${CHART_DIR}/examples/oidc.yaml >/dev/null
	helm template ${CHART_DIR}/yafe -f ${CHART_DIR}/examples/auth-file.yaml >/dev/null
	helm template ${CHART_DIR}/yafe --set existingSecret=lint --set replicaCount=2 2>&1 | grep -q 'replicaCount > 1 is not supported'
	helm template ${CHART_DIR}/yafe --set existingSecret=lint --set authFile.existingSecret=lint 2>&1 | grep -q 'authFile replaces env.YAFE_AUTH_USER'
	helm template ${CHART_DIR}/yafe --set secretEnv.YAFE_SECRETS_KEY=lint --set-json secretEnv.YAFE_AUTH_KEY=12345678 --set-json env.YAFE_HTTP_MAX_BODY_SIZE=1048576 | grep -c -e '"12345678"' -e '"1048576"' | grep -qx 2

checkstyle-fix: checkstyle-web-fix checkstyle-server-fix
checkstyle-server-fix:
	golangci-lint cache clean
	golangci-lint run --fix
checkstyle-web-fix:
	cd ${WEB_DIR} && $(PNPM) run format && $(PNPM) run lint:fix && $(PNPM) run i18n-sync

generate:
	$(GO) generate ./...

# unit tests only: the end-to-end tests skip without the environment that test-web and test-coverage set
test:
	$(GO_TEST) test -race -shuffle on -v ./...
# only the browser tests, against the binary that TestApplication starts
test-web: test-binary
	TEST_DIR=${TEST_DIR} TEST_BINARY=${BIN_DIR}/testapp TEST_WEB_DIR=${WEB_DIR} $(GO_TEST) test -run 'TestApplication/web_interface' -v ./internal/e2e
# every test, with the coverage of the unit tests and of the binary the end-to-end tests drive
test-coverage: test-binary
	TEST_DIR=${TEST_DIR} TEST_BINARY=${BIN_DIR}/testapp TEST_WEB_DIR=${WEB_DIR} $(GO_TEST) test -coverprofile ${TEST_DIR}/coverage.unit.out -race -shuffle on -v ./...
	$(GO_TEST) tool covdata textfmt -i=${TEST_DIR} -o=${TEST_DIR}/coverage.integration.out
	@cat ${TEST_DIR}/coverage.unit.out > ${TEST_DIR}/coverage.out
	@tail -n +2 ${TEST_DIR}/coverage.integration.out >> ${TEST_DIR}/coverage.out
	@grep -v -E "dto.go|enum.go|_generated.go|_test.go|main.go" ${TEST_DIR}/coverage.out > ${TEST_DIR}/coverage.final.out || true
	$(GO_TEST) tool cover -func=${TEST_DIR}/coverage.final.out
# the test binary embeds the web interface, so the browser tests in TestApplication run against it, and is raced
test-binary: clean-server build-web
	@mkdir -p ${TEST_DIR}
	$(GO_TEST) build -cover -race -tags embed -o ${BIN_DIR}/testapp ${CMD_GO_FILES}

scan:
	@NO_COLOR=1 $(GRYPE) -q -o table --file bin/grype.txt --fail-on critical bin/ || true
	@cat ./bin/grype.txt

security: security-server security-web
security-server:
	govulncheck ./... || true
security-web:
	cd ${WEB_DIR}; $(PNPM) audit --audit-level=high || true

build: build-web
	$(GO) build -tags embed -trimpath -ldflags="-s -w" -o ${BIN_DIR}/yafe-${GOOS}-${GOARCH} ${CMD_GO_FILES}
build-web: dependencies-web
	cd ${WEB_DIR}; $(PNPM) run build

build-all: build-freebsd-amd64 build-freebsd-arm64 build-darwin-amd64 build-darwin-arm64 build-linux-amd64 build-linux-arm64
	cd ${BIN_DIR}; sha256sum yafe-* > SHA256SUMS

build-freebsd-amd64: build-web
	GOOS=freebsd GOARCH=amd64 $(GO) build -tags embed -trimpath -ldflags="-s -w" -o ${BIN_DIR}/yafe-freebsd-amd64 ${CMD_GO_FILES}
build-freebsd-arm64: build-web
	GOOS=freebsd GOARCH=arm64 $(GO) build -tags embed -trimpath -ldflags="-s -w" -o ${BIN_DIR}/yafe-freebsd-arm64 ${CMD_GO_FILES}
build-darwin-amd64: build-web
	GOOS=darwin GOARCH=amd64 $(GO) build -tags embed -trimpath -ldflags="-s -w" -o ${BIN_DIR}/yafe-darwin-amd64 ${CMD_GO_FILES}
build-darwin-arm64: build-web
	GOOS=darwin GOARCH=arm64 $(GO) build -tags embed -trimpath -ldflags="-s -w" -o ${BIN_DIR}/yafe-darwin-arm64 ${CMD_GO_FILES}
build-linux-amd64: build-web
	GOOS=linux GOARCH=amd64 $(GO) build -tags embed -trimpath -ldflags="-s -w" -o ${BIN_DIR}/yafe-linux-amd64 ${CMD_GO_FILES}
build-linux-arm64: build-web
	GOOS=linux GOARCH=arm64 $(GO) build -tags embed -trimpath -ldflags="-s -w" -o ${BIN_DIR}/yafe-linux-arm64 ${CMD_GO_FILES}

dev-server:
	$(GO) run ${CMD_GO_FILES} serve
dev-web: dependencies-web
	cd ${WEB_DIR}; $(PNPM) start

.PHONY: clean clean-server clean-web \
	dependencies dependencies-server dependencies-web playwright-sync \
	checkstyle checkstyle-server checkstyle-web checkstyle-chart \
	checkstyle-fix checkstyle-web-fix checkstyle-server-fix \
	generate \
	test test-web test-coverage test-binary \
	scan \
	security security-server security-web \
	build build-web build-all \
	build-freebsd-amd64 build-freebsd-arm64 \
	build-darwin-amd64 build-darwin-arm64 \
	build-linux-amd64 build-linux-arm64 \
	dev-server \
	dev-web
