BINARY := fitbitctl

.PHONY: build fmt test vet clean

build:
	go build -trimpath -o bin/$(BINARY) ./cmd/fitbitctl

fmt:
	gofmt -w $$(find cmd internal -name '*.go')

test:
	go test -race ./...

vet:
	go vet ./...

clean:
	go clean

