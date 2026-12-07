//go:build !gofig_native || !cgo

package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "gofig-canvas requires CGO_ENABLED=1 and -tags gofig_native; see scripts/build-native.py")
	os.Exit(2)
}
