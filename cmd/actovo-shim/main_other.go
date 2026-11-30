//go:build !windows

package main

import "fmt"

func main() { panic(fmt.Errorf("actovo-shim is only supported on Windows")) }
