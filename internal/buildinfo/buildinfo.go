// Package buildinfo carries compile-time version information.
package buildinfo

// Version is overridable at build time:
//
//	go build -ldflags "-X github.com/cn-maul/todo/internal/buildinfo.Version=1.2.3"
var Version = "0.4.0-m4"

// APIVersion is the major version of the public HTTP API.
const APIVersion = 1
