//go:build js && wasm

// The offline consumer verifier bridge. The application supplies bytes and
// local state, and receives the same closed result as the Go entry point.
package main

import (
	"encoding/json"
	"syscall/js"

	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
)

func main() {
	check := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) != 1 || args[0].Type() != js.TypeString {
			return nil
		}
		raw := []byte(args[0].String())
		var input lifecycle.ConsumerInput
		if _, err := lifecycle.Decode(raw); err != nil {
			return nil
		}
		if err := json.Unmarshal(raw, &input); err != nil {
			return nil
		}
		result, err := json.Marshal(lifecycle.CheckPublished(input))
		if err != nil {
			return nil
		}
		return string(result)
	})
	js.Global().Set("entelosCheckPublished", check)
	js.Global().Call("entelosConsumerReady")
	select {}
}
