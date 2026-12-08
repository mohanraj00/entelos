package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"

	"github.com/jackc/pgx/v5/pgxpool"
	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
	"github.com/mohanraj00/entelos/src/lifecycle-core/pgstore"
)

var storeName = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(names []string) int {
	if len(names) == 0 {
		fmt.Fprintln(os.Stderr, "usage: entelos-pgcheck STORE [STORE ...]")
		return 2
	}
	for i, name := range names {
		if !storeName.MatchString(name) {
			fmt.Fprintf(os.Stderr, "argument %d is not a valid store name\n", i+1)
			return 2
		}
	}

	ctx := context.Background()
	pool, poolErr := pgxpool.New(ctx, "")
	if poolErr == nil {
		defer pool.Close()
	}
	exit := 0
	// Error messages and arguments can contain credentials or row values.
	for i, name := range names {
		code := "store_error"
		if poolErr == nil {
			err := pgstore.Check(ctx, pool, name)
			if err == nil {
				fmt.Printf("store %d ok\n", i+1)
				continue
			}
			var fault *lifecycle.Fault
			if errors.As(err, &fault) {
				code = fault.Code
			}
		}
		fmt.Printf("store %d failed: %s\n", i+1, code)
		exit = 1
	}
	return exit
}
