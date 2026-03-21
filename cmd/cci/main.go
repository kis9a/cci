package main

import (
	"context"
	"fmt"
	"os"

	"github.com/kis9a/cci/internal/cci"
)

func main() {
	app, err := cci.NewApp()
	if err != nil {
		fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
		os.Exit(1)
	}
	code := app.Run(context.Background(), os.Args[1:])
	os.Exit(code)
}
