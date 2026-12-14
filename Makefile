gopanel: *.go *.m *.h shim.js go.mod
	CGO_ENABLED=1 go build -o gopanel .
