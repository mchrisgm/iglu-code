# Iglu build entry points. CI runs exactly `make lint test audit`, in parts side by side.

# Pinned tool versions (docs/DECISIONS.md, D-003).
GOLANGCI_LINT_VERSION := 2.16.0
GOVULNCHECK_VERSION   := v1.11.0

export CGO_ENABLED := 0
GOFLAGS_BUILD := -trimpath

COMPOSE := docker compose -f deploy/docker-compose.yml
# Tests create and drop their own databases on this server. Point it elsewhere
# to use a Postgres you already run; the default is the compose service.
TEST_DB_DEFAULT := postgres://iglu:iglu@127.0.0.1:5432/iglu?sslmode=disable
export IGLU_TEST_DATABASE_URL ?= $(TEST_DB_DEFAULT)

.PHONY: build programs lint test test-go test-web test-web-desktop test-web-phone test-idp test-proxmox test-proxmox-home audit generate db-up db-down web-deps web-build demo demo-fresh demo-oidc demo-home demo-first-start clients-deps clients

build: web-build programs ## Static binaries in ./bin, with the web app embedded

# RELEASE_KEY=<file> puts the key's public half into the programs and signs the
# agents and iglu-hostd into bin/release, for Iglu to update them by itself.
# IGLU_VERSION=<tag> names the version where Go cannot read it from Git.
# docs/admin/upgrading.md has both.
RELEASE_PACKAGE := github.com/mchrisgm/iglu-code/internal/release
ifdef RELEASE_KEY
RELEASE_LDFLAGS += -X $(RELEASE_PACKAGE).Key=$(shell openssl pkey -in '$(RELEASE_KEY)' -pubout -outform DER | tail -c 32 | base64)
endif
ifdef IGLU_VERSION
RELEASE_LDFLAGS += -X $(RELEASE_PACKAGE).version=$(IGLU_VERSION)
endif

programs: ## The Go programs alone, around the web app that web-build made
	go build $(GOFLAGS_BUILD) $(if $(RELEASE_LDFLAGS),-ldflags '$(strip $(RELEASE_LDFLAGS))') -o bin/ ./cmd/...
	@# What Windows igloos have of Iglu (spec §12.18).
	GOOS=windows GOARCH=amd64 go build $(GOFLAGS_BUILD) $(if $(RELEASE_LDFLAGS),-ldflags '$(strip $(RELEASE_LDFLAGS))') -o bin/ ./cmd/iglu-agent ./cmd/iglu-data
	mkdir -p bin/release
ifdef RELEASE_KEY
	cp bin/iglu-agent bin/iglu-hostd bin/iglu-agent.exe bin/release/
	scripts/sign-release.sh '$(RELEASE_KEY)' "$$(bin/iglu-agent -version)" windows/amd64 bin/release/iglu-agent.exe
	scripts/sign-release.sh '$(RELEASE_KEY)' "$$(bin/iglu-agent -version)" "$$(go env GOOS)/$$(go env GOARCH)" bin/release/iglu-agent bin/release/iglu-hostd
	@# After make clients, the editor extensions go to running igloos too (spec §12.20).
	@if [ -r bin/clients/iglu.vsix ]; then \
		set -e; wheel=$$(find bin/clients -name 'jupyterlab_iglu-*-py3-none-any.whl' | sort -V | tail -n 1); \
		cp bin/clients/iglu.vsix bin/clients/igluaddin.tar.gz "$$wheel" bin/release/; \
		scripts/sign-release.sh '$(RELEASE_KEY)' "$$(bin/iglu-agent -version)" any bin/release/iglu.vsix bin/release/igluaddin.tar.gz "bin/release/$${wheel##*/}"; \
	fi
endif

generate: web/apitypes/node_modules/.package-lock.json ## Regenerate code (sqlc, API server and web API types); the result is committed
	GOTOOLCHAIN=$$(go env GOVERSION) go generate ./...
	npm --prefix web/apitypes run --silent generate

# The API type generator lives apart from web/ (docs/DECISIONS.md, D-026).
web/apitypes/node_modules/.package-lock.json: web/apitypes/package-lock.json
	npm --prefix web/apitypes ci

web-deps: web/node_modules/.package-lock.json

# Installs exactly what the lockfile names, and again whenever it changes.
web/node_modules/.package-lock.json: web/package-lock.json
	npm --prefix web ci

# The Go code embeds this build, so anything that compiles Go needs it first.
# The editor extensions (spec §12.20) live in clients/.
VSCODE_IGLU := clients/vscode-iglu
JUPYTERLAB_IGLU := clients/jupyterlab-iglu
clients-deps: $(VSCODE_IGLU)/node_modules/.package-lock.json
$(VSCODE_IGLU)/node_modules/.package-lock.json: $(VSCODE_IGLU)/package-lock.json
	npm --prefix $(VSCODE_IGLU) ci

web-build: web-deps ## Compile web/ into internal/webui/dist
	npm --prefix web run build

lint: generate web-build ## golangci-lint (with gosec and gofmt); generated code must be current
	@git diff --exit-code -- '*.gen.go' '*.sql.go' internal/store/db.go internal/store/models.go README.md docs/settings-reference.md docs/policy-reference.md docs/roles-and-permissions.md docs/tutorial-authoring.md docs/privacy.md web/src/api/schema.d.ts || \
		{ echo "generated code is out of date: commit the result of 'make generate'"; exit 1; }
	@golangci-lint version 2>/dev/null | grep -q "version $(GOLANGCI_LINT_VERSION) " || \
		{ echo "golangci-lint $(GOLANGCI_LINT_VERSION) is required: https://golangci-lint.run/docs/welcome/install/"; exit 1; }
	golangci-lint run ./...
	@# The command people run at home is built for their systems only at a release.
	for os in windows darwin; do GOOS=$$os go vet ./cmd/iglu || exit 1; done
	@# And the agent and iglu-data for Windows igloos (spec §12.18).
	GOOS=windows golangci-lint run --tests=false ./cmd/iglu-agent ./cmd/iglu-data ./internal/agent ./internal/agentapi ./internal/release
	GOOS=windows go vet ./internal/agent/windowstest/...
	npm --prefix web run typecheck

# Mock mode's published values, not secrets (cmd/iglu-server/mockseed.go).
DEMO_ENV := IGLU_MOCK=1 DATA_ALLOWED_CIDRS=10.20.0.0/16 IGLU_ALLOW_PATH_WORKSPACES=1
FRESH_DB := postgres://iglu:iglu@127.0.0.1:5432/iglu_demo_fresh?sslmode=disable
OIDC_DB := postgres://iglu:iglu@127.0.0.1:5432/iglu_demo_oidc?sslmode=disable
HOME_DB := postgres://iglu:iglu@127.0.0.1:5432/iglu_demo_home?sslmode=disable
FIRST_DB := postgres://iglu:iglu@127.0.0.1:5432/iglu_demo_first_start?sslmode=disable

demo: db-up build ## Iglu in mock mode with demo data on http://localhost:8787/, with nothing external but Postgres
	DEMO_MARKET_DATA_ADMIN_PASSWORD=mock-demo-admin DEMO_MARKET_DATA_READER_PASSWORD=mock-demo-reader \
		$(COMPOSE) --profile demo-data up -d --wait demo-market-data
	@echo "Iglu demo (mock mode): open http://localhost:8787/"
	$(DEMO_ENV) IGLU_DEMO=1 IGLU_DATABASE_URL='$(TEST_DB_DEFAULT)' ./bin/iglu-server

demo-fresh: db-up build ## The demo as a new installation: setup wizard half done, on its own database
	@echo "Iglu demo (mock mode, new installation): open http://localhost:8787/"
	$(DEMO_ENV) IGLU_DEMO=fresh IGLU_DATABASE_URL='$(FRESH_DB)' ./bin/iglu-server

demo-oidc: db-up build ## The demo of a firm without Microsoft: OpenID Connect sign-in, on its own database
	@echo "Iglu demo (mock mode, no Microsoft): open http://localhost:8787/"
	$(DEMO_ENV) IGLU_DEMO=oidc COMPANY_PROVIDER=oidc LOGIN_PROVIDERS=oidc,github OIDC_NAME='Firm ID' \
		IGLU_DATABASE_URL='$(OIDC_DB)' ./bin/iglu-server

demo-home: db-up build ## The demo of one person at home: passcode 246810, on its own database
	@echo "Iglu demo (mock mode, at home): open http://localhost:8787/ and enter the passcode 246810"
	$(DEMO_ENV) IGLU_ALLOW_PATH_WORKSPACES= IGLU_DEMO=home IGLU_DATABASE_URL='$(HOME_DB)' ./bin/iglu-server

demo-first-start: db-up build ## The first start in the browser, on an empty database each time
	$(COMPOSE) exec -T db dropdb -U iglu --if-exists --force iglu_demo_first_start
	@echo "Iglu demo (mock mode, first start): open http://localhost:8787/"
	$(DEMO_ENV) IGLU_ALLOW_PATH_WORKSPACES= IGLU_DEMO=first-start IGLU_DATABASE_URL='$(FIRST_DB)' ./bin/iglu-server

db-up: ## Start the development Postgres and wait until it is healthy
	$(COMPOSE) up -d --wait db

db-down: ## Stop the development Postgres and discard its data
	$(COMPOSE) --profile demo-data down --volumes

ifeq ($(IGLU_TEST_DATABASE_URL),$(TEST_DB_DEFAULT))
test-go test-web-desktop test-web-phone: db-up
endif
test: test-go test-web ## Every test

test-go: web-build ## Go tests with the race detector (which needs cgo) against real Postgres
	CGO_ENABLED=1 go test -race -timeout 30m ./... # internal/api takes 6 on a CI machine, near the 10 that Go allows by itself

# The Jupyter packages that templates have, for the tests of what iglu-agent adds to JupyterLab.
JUPYTER_TEST := bin/jupyter-test
$(JUPYTER_TEST)/installed: deploy/template/provision.sh
	python3 -m venv $(JUPYTER_TEST)
	version() { sed -n "s/^$$1=//p" deploy/template/provision.sh; }; $(JUPYTER_TEST)/bin/pip install --quiet --disable-pip-version-check \
		"jupyter-server-ydoc==$$(version JUPYTER_SERVER_YDOC_VERSION)" "jupyter-ydoc==$$(version JUPYTER_YDOC_VERSION)" "pycrdt==$$(version PYCRDT_VERSION)"
	touch $@

test-web: test-web-desktop test-web-phone ## Vitest, Playwright and the editor integrations' tests

test-web-phone: build ## Playwright against the built server in mock mode at phone size, and the servers that have a suite of their own
	IGLU_E2E_SIZE=phone-360 npm --prefix web run e2e
	npm --prefix web run e2e:no-microsoft
	npm --prefix web run e2e:home

test-web-desktop: build clients-deps $(JUPYTER_TEST)/installed ## Vitest, Playwright at desktop size, and the editor integrations' tests
	npm --prefix web test
	IGLU_E2E_SIZE=desktop npm --prefix web run e2e
	npm --prefix $(VSCODE_IGLU) test
	node --test deploy/template/collab/*.test.mjs
	python3 -m unittest discover -s $(JUPYTERLAB_IGLU)/tests
	python3 -m unittest discover -s clients/iglu_data/tests
	$(JUPYTER_TEST)/bin/python -m unittest discover -s internal/agent/jupyter
	@# shortcut: CI has no R, so the RStudio addin's checks run only where Rscript is installed; add R to CI with the template build.
	if command -v Rscript >/dev/null; then Rscript clients/igluaddin/check/run.R; else echo 'igluaddin checks skipped: no Rscript'; fi

clients: clients-deps ## Build the editor integrations templates install (spec §12.20) into bin/clients; needs Python 3 and R
	mkdir -p bin/clients
	npm --prefix $(VSCODE_IGLU) run package
	cp $(VSCODE_IGLU)/iglu.vsix bin/clients/
	npm --prefix $(JUPYTERLAB_IGLU) ci
	python3 -m build --wheel --outdir bin/clients $(JUPYTERLAB_IGLU)
	cd bin/clients && R CMD build ../../clients/igluaddin && mv igluaddin_*.tar.gz igluaddin.tar.gz

# Slower than `make test`, so it runs apart: nightly, and on pull requests that touch sign-in, SCIM or secrets.
TEST_IDP := docker compose -f deploy/test-idp/compose.yml
test-idp: db-up build ## Sign-in, SCIM and secrets against a real authentik and OpenBao; Iglu runs on port 8787
	trap '$(TEST_IDP) down --volumes' EXIT; $(TEST_IDP) up -d --wait && \
		go test -tags idp -count=1 -timeout 15m -v ./internal/idptest || { $(TEST_IDP) logs --tail 50; exit 1; }

# Slowest of all: a whole node installs itself first. FOLDER is where it lives.
TEST_COLLAB := docker compose -f deploy/docker-compose.yml --profile collab
test-proxmox: FOLDER ?= /var/tmp/iglu-test-proxmox
test-proxmox: db-up build clients ## A template and an igloo on a real Proxmox VE, in a virtual machine that needs KVM and root
	export IGLU_COLLAB_KEY=$$(openssl rand -hex 32); \
	trap '$(TEST_IDP) down --volumes; $(TEST_COLLAB) stop collab; sudo deploy/test-proxmox/node.sh down $(FOLDER)' EXIT; \
		$(TEST_IDP) up -d --wait authentik-server authentik-worker && $(TEST_COLLAB) up -d --build collab && sudo deploy/test-proxmox/node.sh up $(FOLDER) && \
		IGLU_TEST_NODE=$(FOLDER) go test -tags idp -count=1 -timeout 40m -v -run TestIgluOnProxmox ./internal/idptest || { $(TEST_IDP) logs --tail 50; exit 1; }

test-proxmox-home: FOLDER ?= /var/tmp/iglu-test-proxmox
test-proxmox-home: web-deps ## The installer for one person at home on a real Proxmox VE, from the script to an igloo in the browser
	trap 'sudo deploy/test-proxmox/node.sh down $(FOLDER)' EXIT; deploy/test-proxmox/home.sh $(FOLDER)

audit: web-deps clients-deps ## Known vulnerabilities: reachable ones in Go, any in the npm tree
	@# Build govulncheck with this module's Go, or it cannot load our packages.
	GOTOOLCHAIN=$$(go env GOVERSION) go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...
	npm --prefix web audit
	npm --prefix web/apitypes audit
	npm --prefix $(VSCODE_IGLU) audit
	npm --prefix $(JUPYTERLAB_IGLU) audit
	npm --prefix deploy/collab audit
