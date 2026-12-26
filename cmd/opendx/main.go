// Command opendx runs the opendx server. See internal/app for the commands it accepts.
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/devuo/opendx/internal/app"
)

func main() {
	if err := app.Run(context.Background(), os.Args[1:], os.Getenv, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "opendx:", err)
		os.Exit(1)
	}
}
