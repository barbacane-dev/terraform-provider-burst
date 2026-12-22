TOFU ?= $(shell command -v tofu)
COMPOSE ?= docker compose
BURST_REF ?= $(shell cat api/BURST_REF)

# Engine tests drive OpenTofu against a fake Burst API.
TEST_ENV = TF_ACC_TERRAFORM_PATH=$(TOFU) TF_ACC_PROVIDER_HOST=registry.opentofu.org

.PHONY: build test lint generate check-generate spec testenv-up testenv-down testacc testacc-terraform

build:
	go build ./...

test:
	$(TEST_ENV) go test ./... -count=1

lint:
	golangci-lint run ./...

# The client and descriptors come before the docs, which are built from them.
generate:
	go generate ./internal/...
	go generate .

# Fails when a generated file is out of date.
check-generate: generate
	git diff --exit-code -- internal docs
	@test -z "$$(git status --porcelain -- internal docs)" || { git status --porcelain -- internal docs; exit 1; }

# Takes the spec of a Burst release or commit, then regenerates:
#   make spec BURST_REF=v0.3.0
spec:
	curl -fsSL -o api/burst-api.yaml "https://raw.githubusercontent.com/barbacane-dev/burst/$(BURST_REF)/specs/burst-api.yaml"
	echo "$(BURST_REF)" > api/BURST_REF
	$(MAKE) generate

# Starts Postgres, the mock identity provider and Burst from BURST_BIN:
#   make testenv-up BURST_BIN=../burst/target/debug/burst
testenv-up:
	COMPOSE="$(COMPOSE)" ./testenv/up.sh

testenv-down:
	COMPOSE="$(COMPOSE)" ./testenv/down.sh

# Acceptance tests against the Burst testenv-up started.
testacc:
	. testenv/.env && TF_ACC=1 $(TEST_ENV) go test ./internal/provider/ -run TestAcc -count=1 -timeout 30m -v

# The same with Terraform, which terraform-plugin-testing downloads.
testacc-terraform:
	. testenv/.env && TF_ACC=1 go test ./internal/provider/ -run TestAcc -count=1 -timeout 30m -v
