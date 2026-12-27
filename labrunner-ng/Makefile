BIN       := bin
PLATFORMS ?= linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64
COMMANDS  := $(notdir $(wildcard cmd/*))
# Empty keeps the version Go records from the repository.
VERSION   ?=
LDFLAGS   := -s -w $(if $(VERSION),-X main.version=$(VERSION))
GOBUILD   := CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)"
CROSS     := $(foreach c,$(COMMANDS),$(foreach p,$(PLATFORMS),$(BIN)/$(c)-$(subst /,-,$(p))))

.DEFAULT_GOAL := build
.PHONY: build local check clean $(COMMANDS) $(CROSS)

build: local $(CROSS) ## stripped binaries for this machine and all PLATFORMS

local: $(COMMANDS) ## stripped binary for this machine only

$(COMMANDS):
	$(GOBUILD) -o $(BIN)/$@ ./cmd/$@

define cross
$(BIN)/$(1)-$(subst /,-,$(2)):
	GOOS=$(word 1,$(subst /, ,$(2))) GOARCH=$(word 2,$(subst /, ,$(2))) $$(GOBUILD) -o $$@$(if $(filter windows/%,$(2)),.exe) ./cmd/$(1)
endef
$(foreach c,$(COMMANDS),$(foreach p,$(PLATFORMS),$(eval $(call cross,$(c),$(p)))))

check: ## formatting, vet and tests
	@test -z "$$(gofmt -l .)" || { gofmt -l .; exit 1; }
	go vet ./...
	go test ./...

clean:
	rm -rf $(BIN)
