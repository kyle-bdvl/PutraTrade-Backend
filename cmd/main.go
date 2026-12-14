package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"putra-trade/internal/api"
	"putra-trade/internal/config"
	"putra-trade/internal/store"
	"syscall"

	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	// main is the boundary that ends startup: the error is logged here,
	// once. Everything below only wraps with %w and returns.
	fmt.Println("Server Started")
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	// Will run the db, load the config File
	configPath, err := parseArgs(os.Args[1:])
	if err != nil {
		return fmt.Errorf("parse flags: %w", err)
	}

	cfg, err := config.Load(configPath)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := openDatabase(ctx, cfg.Database.DSN)

	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer pool.Close()
	return serve(ctx, cfg, pool)
}

func parseArgs(args []string) (string, error) {
	flags := flag.NewFlagSet("PutraTrade", flag.ContinueOnError)
	path := flags.String("config", "", "configuration file path")
	if err := flags.Parse(args); err != nil {
		return "", err
	}
	return *path, nil
}

func openDatabase(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(ctx, dsn)

	if err != nil {
		return nil, fmt.Errorf("open database pool: %w", err)
	}
	return pool, nil
}

func serve(ctx context.Context, cfg config.Config, pool *pgxpool.Pool) error {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	server, err := newServer(cfg, pool, logger)

	if err != nil {
		return fmt.Errorf("create server: %w", err)
	}

	return server.Run(ctx)

}

// creating a newServer
func newServer(cfg config.Config, pool *pgxpool.Pool, logger *slog.Logger) (*api.Server, error) {
	s := store.New(pool)

	return api.New(api.Options{
		Store:  s,
		Config: &cfg,
		Logger: logger,
	})
}
