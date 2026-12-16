package main

import (
	scrobbler "example.org/guest/src"
	cliamp "example.org/guest/src/sdk"
)

func main() {}
func init() { cliamp.Handle = scrobbler.NewHandler(cliamp.Call) }
