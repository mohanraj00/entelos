package main

import (
	"fmt"
	"sort"
	"strings"

	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
)

// openers gives the store adapters of this build by kind. A build with the
// tag entelos_sqlite adds the kind sqlite (store_sqlite.go). Another
// adapter, for example a PostgreSQL store, adds its kind in its own file in
// the same way. No other part of the service changes.
var openers = map[string]func(path string) (lifecycle.Store, error){
	"git": func(path string) (lifecycle.Store, error) {
		store, err := lifecycle.OpenGitStore(path)
		if err != nil {
			return nil, err
		}
		return store, nil
	},
}

// openStore opens the store of the configuration.
func openStore(c storeConfig) (lifecycle.Store, error) {
	open, known := openers[c.Kind]
	if !known {
		kinds := make([]string, 0, len(openers))
		for kind := range openers {
			kinds = append(kinds, kind)
		}
		sort.Strings(kinds)
		return nil, fmt.Errorf("store.kind %q is not in this build; the kinds are %s", c.Kind, strings.Join(kinds, ", "))
	}
	return open(c.Path)
}
