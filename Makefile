.PHONY: build test install clean

build:
	go build -o fps00200 ./cmd/fps00200

test:
	go vet ./...
	go test ./...

install:
	go install ./cmd/fps00200

clean:
	rm -f fps00200
