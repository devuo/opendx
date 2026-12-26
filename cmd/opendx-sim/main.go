// Command opendx-sim runs the local release simulator: opendx against a
// disposable fixture database, a controllable clock and a loopback fake
// Slack. It is a development tool and is never deployed. See
// docs/simulator.md.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/devuo/opendx/internal/sim"
)

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "opendx-sim:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("opendx-sim", flag.ContinueOnError)
	flags.SetOutput(stderr)
	dir := flags.String("dir", "./data/sim", "directory that holds the scenario (database and state.json)")
	addr := flags.String("addr", "localhost:8080", "opendx's web address")
	consoleAddr := flags.String("console", "localhost:8081", "the simulator console's address")
	slackAddr := flags.String("slack", "localhost:8082", "the fake Slack's address")
	fixture := flags.String("fixture", sim.Fixtures[0].Name, "fixture to start from when -dir holds no scenario yet")
	reset := flags.Bool("reset", false, "throw away whatever -dir holds (scenario or database) and start -fixture")
	quiet := flags.Bool("quiet", false, "don't print opendx's logs")
	if err := flags.Parse(args); err != nil {
		return err
	}
	logs := stdout
	if *quiet {
		logs = io.Discard
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	s, err := sim.Start(sim.Config{
		Dir: *dir, Addr: *addr, ConsoleAddr: *consoleAddr, SlackAddr: *slackAddr, Fixture: *fixture, Reset: *reset, LogOutput: logs,
	})
	if err != nil {
		return err
	}
	defer s.Close()
	fmt.Fprintf(stderr, "opendx-sim: console %s · opendx %s · fake Slack %s\n", s.ConsoleURL, s.URL, s.SlackURL)
	<-ctx.Done()
	return nil
}
