package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"voice-gateway/internal/config"
	"voice-gateway/internal/plugin"
	"voice-gateway/internal/secure"
	"voice-gateway/internal/server"
	"voice-gateway/internal/store"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "serve":
			args = args[1:]
		case "admin":
			return runAdminCmd(args[1:])
		case "-h", "--help", "help":
			fmt.Println("Usage:")
			fmt.Println("  voice-gateway [serve] [-config gateway.yaml]")
			fmt.Println("  voice-gateway admin reset-password [-config gateway.yaml] <username>")
			return nil
		}
	}

	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	cfgPath := fs.String("config", defaultConfigPath(), "path to gateway.yaml")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	app, err := server.Open(ctx, cfg, nil)
	if err != nil {
		return fmt.Errorf("open gateway: %w", err)
	}
	defer app.Close()

	host := plugin.NewHost(cfg.Plugins.Dir, cfg.Plugins.Remote, app.Registry)
	if err := host.LoadAll(ctx); err != nil {
		slog.Warn("plugin load warning", "error", err)
	}
	if err := app.SetPlugins(ctx, host); err != nil {
		return fmt.Errorf("attach plugins: %w", err)
	}

	bizLn, err := net.Listen("tcp", cfg.Server.Business)
	if err != nil {
		return fmt.Errorf("listen business %s: %w", cfg.Server.Business, err)
	}
	admLn, err := net.Listen("tcp", cfg.Server.Admin)
	if err != nil {
		_ = bizLn.Close()
		return fmt.Errorf("listen admin %s: %w", cfg.Server.Admin, err)
	}

	bizSrv := &http.Server{
		Handler:           app.Business,
		ReadHeaderTimeout: 10 * time.Second,
	}
	admSrv := &http.Server{
		Handler:           app.Admin,
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 2)
	go func() {
		if err := bizSrv.Serve(bizLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("business server: %w", err)
		}
	}()
	go func() {
		if err := admSrv.Serve(admLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("admin server: %w", err)
		}
	}()

	slog.Info("voice-gateway v3 started",
		"business", "http://"+bizLn.Addr().String(),
		"admin", "http://"+admLn.Addr().String()+"/admin/",
		"env", cfg.Server.Env,
		"drivers", len(app.Registry.List()),
		"plugins", len(host.List()),
	)

	select {
	case <-ctx.Done():
		slog.Info("shutting down voice-gateway...")
	case err := <-errCh:
		return err
	}

	shutCtx, cancel := context.WithTimeout(context.Background(), time.Duration(max(5, cfg.Server.ShutdownSec))*time.Second)
	defer cancel()
	_ = bizSrv.Shutdown(shutCtx)
	_ = admSrv.Shutdown(shutCtx)
	return nil
}

func runAdminCmd(args []string) error {
	if len(args) == 0 || args[0] != "reset-password" {
		return errors.New("usage: voice-gateway admin reset-password [-config gateway.yaml] <username>")
	}
	fs := flag.NewFlagSet("reset-password", flag.ContinueOnError)
	cfgPath := fs.String("config", defaultConfigPath(), "path to gateway.yaml")
	pw := fs.String("password", "", "new password (at least 12 chars)")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return errors.New("username required")
	}
	user := strings.TrimSpace(fs.Arg(0))
	password := *pw
	if password == "" {
		password = os.Getenv("VOICE_GATEWAY_NEW_PASSWORD")
	}
	if len(password) < 12 {
		return errors.New("password must be at least 12 characters (pass -password or VOICE_GATEWAY_NEW_PASSWORD)")
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	ctx := context.Background()
	db, err := store.Open(ctx, cfg.Storage.DSN)
	if err != nil {
		return err
	}
	defer db.Close()
	hash, err := secure.PasswordHash(ctx, password)
	if err != nil {
		return err
	}
	if err := db.UpdateAdminPassword(ctx, user, hash); err != nil {
		return err
	}
	fmt.Printf("Password reset for admin user %q (all active sessions revoked).\n", user)
	return nil
}

func defaultConfigPath() string {
	if p := strings.TrimSpace(os.Getenv("VOICE_GATEWAY_CONFIG")); p != "" {
		return p
	}
	if _, err := os.Stat("gateway.yaml"); err == nil {
		return "gateway.yaml"
	}
	return ""
}
