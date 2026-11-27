RUN ?= .

.PHONY: test build vet clean

test:
	go test ./... -run '$(RUN)'

build:
	go build -o godocchecker .

vet:
	go vet ./...

clean:
	rm -f godocchecker
