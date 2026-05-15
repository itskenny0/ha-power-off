# Build targets for ha-power.
#
#   make            cross-compile the Windows binary (stripped, GUI subsystem).
#   make windows    same as `make`.
#   make linux      build a Linux test binary (uses the OS stubs).
#   make test       run unit + integration tests (Linux-friendly).
#   make vet        run vet for both host + windows targets.
#   make clean      remove bin/ + generated .syso.
#   make manifest   regenerate the embedded UAC manifest .syso (needs rsrc).
#
# Cross-compile from Linux works without CGO. The embedded manifest gives
# the binary an `asInvoker`-or-higher requirement at the OS level so UAC
# prompts when the user double-clicks it.

GO ?= go
OUT := bin/ha-power.exe
LDFLAGS := -H=windowsgui -s -w
SYSO := cmd/ha-power/rsrc_windows_amd64.syso

.PHONY: all windows linux test vet clean manifest

all: windows

# `rsrc` runs on Linux; install with `go install github.com/akavel/rsrc@latest`.
# We commit the generated .syso so casual builders don't need rsrc installed.
manifest:
	rsrc -manifest cmd/ha-power/ha-power.manifest -arch amd64 -o $(SYSO)

windows:
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 $(GO) build -ldflags="$(LDFLAGS)" -o $(OUT) ./cmd/ha-power
	@printf "→ "; ls -lh $(OUT) | awk '{print $$NF " (" $$5 ")"}'

linux:
	$(GO) build -o bin/ha-power-linux ./cmd/ha-power

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...
	GOOS=windows GOARCH=amd64 $(GO) vet ./...

clean:
	rm -rf bin
