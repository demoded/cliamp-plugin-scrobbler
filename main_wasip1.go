package main

import (
	"encoding/json"
	cliamp "example.org/guest/sdk"
)

var plugin = newPlugin(cliamp.Call)

func main()                                                     {}
func init()                                                     { cliamp.Handle = handle }
func handle(method string, params json.RawMessage) (any, error) { return plugin.handle(method, params) }
