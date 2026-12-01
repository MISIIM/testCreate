# OmegaForm — دستورات توسعه
#
#   make build     ساخت باینری
#   make run       اجرا (نیازمند DATABASE_URL)
#   make migrate   اجرای مهاجرت‌ها و خروج
#   make check     vet + test + build

BINARY      := omegaform
CMD         := ./cmd/server
VERSION     ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS     := -s -w -X main.version=$(VERSION)

export CGO_ENABLED=0

.PHONY: all build run migrate test check fmt vet tidy clean vendor install

all: check build

build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o dist/$(BINARY) $(CMD)

run:
	go run $(CMD)

migrate:
	go run $(CMD) -migrate

fmt:
	gofmt -l -w .

vet:
	go vet ./...

test:
	go test ./... -race -count=1

check: fmt vet test

tidy:
	go mod tidy

vendor:
	go mod vendor

clean:
	rm -rf dist

# نصب روی سرور از سورس (بدون نیاز به شبکه، چون vendor شده است)
install: build
	install -d /opt/omegaform /etc/omegaform /var/lib/omegaform
	install -m 0755 dist/$(BINARY) /opt/omegaform/$(BINARY)
	@echo "باینری نصب شد: /opt/omegaform/$(BINARY)"
