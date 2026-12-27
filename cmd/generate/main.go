// Command generate fills the database with fake server-monitoring data.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/Jonathan0823/fast-metrics-demo/internal/generator"
	"github.com/Jonathan0823/fast-metrics-demo/internal/store"
	"github.com/jackc/pgx/v5"
)

func main() {
	err := run(os.Args[1:])
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	cfg, reset, pack, layouts, err := parseFlags(args, os.Stderr)
	if err != nil {
		return err
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, store.URL())
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer conn.Close(ctx)

	if pack {
		return store.Pack(ctx, conn, os.Stdout)
	}
	if layouts {
		return store.Layouts(ctx, conn, os.Stdout)
	}
	fmt.Printf("%d servers, %d days, every %s, seed %d, %s to %s (UTC, end excluded)\n",
		cfg.Servers, cfg.Days, cfg.Interval, cfg.Seed,
		cfg.Start.Format(time.DateOnly), cfg.End().Format(time.DateOnly))
	return store.Run(ctx, conn, cfg, reset, os.Stdout)
}

func parseFlags(args []string, output io.Writer) (cfg generator.Config, reset, pack, layouts bool, err error) {
	flags := flag.NewFlagSet("generate", flag.ContinueOnError)
	flags.SetOutput(output)
	days := flags.Int("days", 7, "number of days")
	servers := flags.Int("servers", 50, "number of servers")
	interval := flags.Duration("interval", 5*time.Second, "time between readings; whole seconds that divide 24h")
	seed := flags.Int64("seed", 1, "random seed")
	end := flags.String("end", "2026-12-01", "UTC date where the data stops (excluded)")
	flags.BoolVar(&reset, "reset", false, "drop this project's tables first")
	flags.BoolVar(&pack, "pack", false, "only rebuild readings_packed from the existing daily arrays")
	flags.BoolVar(&layouts, "layouts", false, "only rebuild the partitioned and TimescaleDB copies of readings")
	if err := flags.Parse(args); err != nil {
		return cfg, false, false, false, err
	}

	endDate, dateErr := time.Parse(time.DateOnly, *end) // parses as UTC
	switch {
	case flags.NArg() > 0:
		err = fmt.Errorf("unexpected argument %q", flags.Arg(0))
	case pack && reset:
		err = errors.New("-pack cannot be combined with -reset")
	case layouts && reset:
		err = errors.New("-layouts cannot be combined with -reset")
	case layouts && pack:
		err = errors.New("-layouts cannot be combined with -pack")
	case *days <= 0:
		err = errors.New("-days must be positive")
	case *servers <= 0:
		err = errors.New("-servers must be positive")
	case *seed <= 0:
		err = errors.New("-seed must be positive")
	case *interval <= 0 || *interval%time.Second != 0 || (24*time.Hour)%*interval != 0:
		err = errors.New("-interval must be a positive number of whole seconds that divides 24h evenly")
	case dateErr != nil:
		err = fmt.Errorf("-end must be a date like 2026-12-01: %w", dateErr)
	}
	if err != nil {
		return cfg, false, false, false, err
	}
	return generator.Config{
		Start:    endDate.AddDate(0, 0, -*days),
		Days:     *days,
		Interval: *interval,
		Servers:  *servers,
		Seed:     *seed,
	}, reset, pack, layouts, nil
}
