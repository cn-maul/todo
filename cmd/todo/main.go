// Command todo runs the self-hosted task service.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/cn-maul/todo/internal/buildinfo"
	"github.com/cn-maul/todo/internal/config"
	"github.com/cn-maul/todo/internal/httpapi"
	"github.com/cn-maul/todo/internal/secret"
	"github.com/cn-maul/todo/internal/store"
	"github.com/cn-maul/todo/internal/token"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "todo:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	cmd := "serve"
	if len(args) > 0 {
		cmd = args[0]
	}
	switch cmd {
	case "serve":
		return serve()
	case "token":
		return showToken()
	case "backup":
		return backup(args[1:])
	case "version", "-v", "--version":
		fmt.Println(buildinfo.Version)
		return nil
	case "help", "-h", "--help":
		usage()
		return nil
	default:
		usage()
		return fmt.Errorf("unknown command %q", cmd)
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, `todo %s

用法:
  todo serve          启动服务（默认）
  todo token          打印当前 API Token
  todo backup [dest]  备份数据库（默认 data/backups/todo-时间.db）
  todo version        打印版本
`, buildinfo.Version)
}

func serve() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(logger)

	tok, generated, err := token.Ensure(cfg.DataDir, cfg.Token)
	if err != nil {
		return err
	}
	if generated {
		fmt.Fprintf(os.Stderr,
			"\n首次启动：已生成 API Token\n  %s\n保存于 %s\n\n",
			tok, token.Path(cfg.DataDir))
	}

	keyring, err := secret.LoadOrCreate(cfg.DataDir, cfg.MasterKeyB64)
	if err != nil {
		return err
	}

	db, err := store.Open(filepath.Join(cfg.DataDir, "todo.db"))
	if err != nil {
		return err
	}
	defer db.Close()

	if err := store.Migrate(db); err != nil {
		return err
	}

	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           httpapi.New(cfg, db, logger, buildinfo.Version, tok, keyring),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		// No WriteTimeout: chat streaming (SSE) is intentionally long-lived.
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("listening",
			"addr", cfg.Listen,
			"version", buildinfo.Version,
			"data_dir", cfg.DataDir,
		)
		errCh <- srv.ListenAndServe()
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case sig := <-sigCh:
		logger.Info("shutting down", "signal", sig.String())
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(ctx)
}

func showToken() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	tok, _, err := token.Ensure(cfg.DataDir, cfg.Token)
	if err != nil {
		return err
	}
	fmt.Println(tok)
	if cfg.Token != "" {
		fmt.Fprintln(os.Stderr, "来源：TODO_TOKEN")
	} else {
		fmt.Fprintf(os.Stderr, "来源：%s\n", token.Path(cfg.DataDir))
	}
	return nil
}

func backup(args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	dest := ""
	if len(args) > 0 {
		dest = args[0]
	} else {
		dest = filepath.Join(cfg.DataDir, "backups",
			"todo-"+time.Now().Format("20060102-150405")+".db")
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return fmt.Errorf("create backup dir: %w", err)
	}

	db, err := store.Open(filepath.Join(cfg.DataDir, "todo.db"))
	if err != nil {
		return err
	}
	defer db.Close()

	if _, err := db.Exec("VACUUM INTO ?", dest); err != nil {
		return fmt.Errorf("backup database: %w", err)
	}
	fmt.Println(dest)
	return nil
}
