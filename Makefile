gochat: *.go shim.js go.mod
	CGO_ENABLED=0 go build -o gochat .
