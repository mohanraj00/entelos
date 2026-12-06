//go:build entelos_sqlite

package main

import lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"

func init() {
	openers["sqlite"] = func(path string) (lifecycle.Store, error) {
		store, err := lifecycle.OpenSQLiteStore(path)
		if err != nil {
			return nil, err
		}
		return store, nil
	}
}
