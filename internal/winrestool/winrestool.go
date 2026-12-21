// Package winrestool exists only to anchor the go-winres pin: go.mod
// requires github.com/tc-hib/go-winres v0.3.3 so release builds run
// "go run github.com/tc-hib/go-winres" against the go.sum-verified
// module instead of resolving a version from the module proxy at
// release time. The tool is a main package and cannot be imported, so
// the pin lives in go.mod alone; do not drop the require without
// replacing the pin.
package winrestool
