GOTMPDIR ?= $(HOME)/.cache/anafarg-gotmp

.PHONY: lint-yaml fmt-yaml
lint-yaml:
	@mkdir -p "$(GOTMPDIR)"
	CGO_ENABLED=0 GOTMPDIR="$(GOTMPDIR)" go run ./cmd/anafarg-yaml -check

fmt-yaml:
	@mkdir -p "$(GOTMPDIR)"
	CGO_ENABLED=0 GOTMPDIR="$(GOTMPDIR)" go run ./cmd/anafarg-yaml -write

.PHONY: generate-schema lint-schema
generate-schema:
	@mkdir -p "$(GOTMPDIR)"
	CGO_ENABLED=0 GOTMPDIR="$(GOTMPDIR)" go run ./cmd/anafarg-schema -write
	$(MAKE) fmt-yaml

lint-schema:
	@mkdir -p "$(GOTMPDIR)"
	CGO_ENABLED=0 GOTMPDIR="$(GOTMPDIR)" go run ./cmd/anafarg-schema -check
