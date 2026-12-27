GO ?= go
TEST_TIMEOUT ?= 20m
TEST_PROCS ?= 12
STATICCHECK_VERSION := v0.7.0-0.dev.0.20261009230814-452d5bb86b45

# Release identity stamped into `make build`. The compiled CLI reports it from
# `version` and in every report; the source default stays 0.0.0-dev, so
# only a build from a tagged checkout claims a release version. --always falls
# back to the commit hash while no tag exists and --dirty marks a modified tree;
# a checkout without Git keeps the development value.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo 0.0.0-dev)
# $(or) keeps the development value when an empty VERSION reaches the command
# line, such as VERSION=$(failed-git-describe) in a release script, so a build
# never stamps a blank release identity.
LDFLAGS ?= -ldflags "-X main.toolVersion=$(or $(strip $(VERSION)),0.0.0-dev)"

.PHONY: fmt vet staticcheck test python-test wall check build notices conformance defect-set

fmt:
	$(GO) fmt ./...

vet:
	$(GO) vet ./...

staticcheck:
	bash scripts/check-staticcheck.sh $(STATICCHECK_VERSION)

test:
	GOMAXPROCS=$(TEST_PROCS) $(GO) test -p=$(TEST_PROCS) -parallel=$(TEST_PROCS) -timeout=$(TEST_TIMEOUT) ./...
	bash scripts/check-wall_test.sh

python-test:
	python3 -B -m unittest discover -s scripts/document-language-membership -p 'test_*.py'
	python3 -B -m unittest discover -s scripts/conformance/defectset -p 'test_*.py'

wall:
	bash scripts/check-wall.sh

check: wall vet staticcheck python-test test

# -trimpath leaves out the path of the checkout, so that two clones of one commit give
# the same binary.
build:
	mkdir -p build
	$(GO) build -trimpath $(LDFLAGS) -o build/uacheck ./cmd/uacheck

# Collect uacheck, Go standard library, linked Go module and PDFium/Adobe notices
# into one file for binary releases. Clear GOOS/GOARCH for `go run` so running
# e.g. `GOOS=windows make notices` on Linux still runs the collector on the host
# while passing the target OS/arch to `go list`.
notices:
	mkdir -p build
	GOOS= GOARCH= $(GO) run ./scripts/collect-notices -goos "$(GOOS)" -goarch "$(GOARCH)" -out build/THIRD-PARTY-NOTICES.txt

# Measure correctness on local copies of the labelled files; nothing is
# downloaded. CORPUS is required, REFSUITE and VERAPDF are optional.
UACHECK ?= build/uacheck
conformance: build
	$(GO) run ./scripts/conformance -uacheck "$(UACHECK)" -corpus "$(CORPUS)" $(if $(REFSUITE),-reference "$(REFSUITE)") $(if $(VERAPDF),-verapdf "$(VERAPDF)") $(CONFORMANCE_FLAGS)

# Generate the defect set and measure on it; nothing else is needed. RESULTS
# scores the answers of another checker instead, VERAPDF is optional.
DEFECT_SET ?= build/defect-set
defect-set: build
	python3 -B scripts/conformance/defectset/generate.py "$(DEFECT_SET)"
	$(GO) run ./scripts/conformance -uacheck "$(UACHECK)" -defect-set "$(DEFECT_SET)" $(if $(RESULTS),-results "$(RESULTS)") $(if $(VERAPDF),-verapdf "$(VERAPDF)") $(CONFORMANCE_FLAGS)
