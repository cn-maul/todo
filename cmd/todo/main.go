// Command todo runs the self-hosted task service.
package main

import (
	"context"
	"errors"
	"flag"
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
	"github.com/cn-maul/todo/internal/maintenance"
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
	case "prune":
		return prune(args[1:])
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
  todo backup [--force] [dest]
                      备份数据库（默认 data/backups/todo-时间.db）
  todo prune [--days N] [--audit-days M] [--dry-run] [--vacuum]
                      清理过期聊天记录、用量与审计日志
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
		// Never print the token itself: stderr commonly ends up in container
		// and systemd logs. The operator can read it with `todo token`.
		fmt.Fprintf(os.Stderr,
			"\n首次启动：已生成 API Token，保存在 %s\n用 `todo token` 查看（不会再次写入日志）。\n\n",
			token.Path(cfg.DataDir))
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
		// ReadTimeout bounds request-body reads for regular endpoints. It does
		// not affect SSE responses; per-write deadlines cover slow readers.
		ReadTimeout: 30 * time.Second,
		IdleTimeout: 120 * time.Second,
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
	fs := flag.NewFlagSet("backup", flag.ContinueOnError)
	force := fs.Bool("force", false, "overwrite an existing backup file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	dest := ""
	if fs.NArg() > 0 {
		dest = fs.Arg(0)
	} else {
		dest = filepath.Join(cfg.DataDir, "backups",
			"todo-"+time.Now().Format("20060102-150405")+".db")
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return fmt.Errorf("create backup dir: %w", err)
	}
	if _, err := os.Stat(dest); err == nil {
		if !*force {
			return fmt.Errorf("backup target %s already exists; pass --force to overwrite", dest)
		}
		if err := os.Remove(dest); err != nil {
			return fmt.Errorf("remove existing backup: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("check backup target: %w", err)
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
	fmt.Fprintln(os.Stderr,
		"提示：备份只包含数据库。请同时备份 data/secret.key 与 data/token "+
			"（或 TODO_MASTER_KEY / TODO_TOKEN），否则无法解密 LLM 密钥或恢复认证。")
	return nil
}

func prune(args []string) error {
	fs := flag.NewFlagSet("prune", flag.ContinueOnError)
	days := fs.Int("days", 180, "retain chat sessions, messages, pending actions and usage for N days")
	auditDays := fs.Int("audit-days", 365, "retain audit logs for N days")
	dryRun := fs.Bool("dry-run", false, "only report how many rows would be deleted")
	vacuum := fs.Bool("vacuum", false, "VACUUM the database after pruning")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *days < 1 || *days > 36500 {
		return fmt.Errorf("--days must be between 1 and 36500")
	}
	if *auditDays < 1 || *auditDays > 36500 {
		return fmt.Errorf("--audit-days must be between 1 and 36500")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	db, err := store.Open(filepath.Join(cfg.DataDir, "todo.db"))
	if err != nil {
		return err
	}
	defer db.Close()

	res, err := maintenance.Prune(context.Background(), db, maintenance.Options{
		ChatBefore:  maintenance.Cutoff(*days),
		AuditBefore: maintenance.Cutoff(*auditDays),
		DryRun:      *dryRun,
	})
	if err != nil {
		return err
	}
	verb := "已删除"
	if *dryRun {
		verb = "将删除"
	}
	fmt.Printf("%s：聊天会话 %d，消息 %d，待确认操作 %d，用量记录 %d，审计日志 %d\n",
		verb, res.Sessions, res.Messages, res.PendingActions, res.Usage, res.AuditLogs)
	if *vacuum && !*dryRun {
		if _, err := db.Exec("VACUUM"); err != nil {
			return fmt.Errorf("vacuum: %w", err)
		}
		fmt.Println("已执行 VACUUM")
	}
	return nil
}
