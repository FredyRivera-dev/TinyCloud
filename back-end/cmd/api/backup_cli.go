package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"tinycloud/backend/internal/backup"
	"tinycloud/backend/internal/config"
)

func handleSubcommand(args []string) (bool, int) {
	if len(args) == 0 {
		return false, 0
	}
	switch args[0] {
	case "backup":
		return true, runBackupCommand(args[1:], os.Stdout, os.Stderr)
	case "restore":
		return true, runRestoreCommand(args[1:], os.Stdout, os.Stderr)
	case "help", "-h", "--help":
		fmt.Fprint(os.Stdout, apiUsage)
		return true, 0
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", args[0], apiUsage)
		return true, 2
	}
}

const apiUsage = `Usage:
  tinycloud-api                 Start the API server
  tinycloud-api backup          Create a Postgres backup now
  tinycloud-api restore [path]  Restore a local backup (latest if no path)

Restore flags:
  --remote <key>   Download and restore a backup from the configured S3 bucket
`

func runBackupCommand(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("backup", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(stderr, "backup does not accept positional arguments")
		return 2
	}
	cfg, err := config.LoadBackup()
	if err != nil {
		fmt.Fprintf(stderr, "invalid backup configuration: %v\n", err)
		return 1
	}
	logger := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	service, err := backup.NewService(cfg, nil, logger)
	if err != nil {
		fmt.Fprintf(stderr, "invalid backup configuration: %v\n", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	result, err := service.Backup(ctx)
	if err != nil {
		fmt.Fprintf(stderr, "backup failed: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "backup created: %s (%d bytes)\n", result.Path, result.SizeBytes)
	if result.RemoteKey != "" {
		fmt.Fprintf(stdout, "remote key: %s\n", result.RemoteKey)
	}
	if result.PrunedLocal > 0 || result.PrunedRemote > 0 {
		fmt.Fprintf(stdout, "pruned backups: local=%d remote=%d\n", result.PrunedLocal, result.PrunedRemote)
	}
	return 0
}

func runRestoreCommand(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("restore", flag.ContinueOnError)
	fs.SetOutput(stderr)
	remoteKey := fs.String("remote", "", "download and restore a backup key from S3")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *remoteKey != "" && fs.NArg() > 0 {
		fmt.Fprintln(stderr, "restore accepts either a local path or --remote, not both")
		return 2
	}
	if fs.NArg() > 1 {
		fmt.Fprintln(stderr, "restore accepts at most one local path")
		return 2
	}
	cfg, err := config.LoadBackup()
	if err != nil {
		fmt.Fprintf(stderr, "invalid backup configuration: %v\n", err)
		return 1
	}
	logger := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	service, err := backup.NewService(cfg, nil, logger)
	if err != nil {
		fmt.Fprintf(stderr, "invalid backup configuration: %v\n", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if *remoteKey != "" {
		if err := service.RestoreRemote(ctx, *remoteKey); err != nil {
			if errors.Is(err, backup.ErrNoBackups) {
				fmt.Fprintln(stderr, "restore failed: no local backups found")
				return 1
			}
			fmt.Fprintf(stderr, "restore failed: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "restore completed from remote backup %s\n", *remoteKey)
		return 0
	}

	backupPath := ""
	if fs.NArg() == 1 {
		backupPath = fs.Arg(0)
	}
	if err := service.Restore(ctx, backupPath); err != nil {
		if errors.Is(err, backup.ErrNoBackups) {
			fmt.Fprintln(stderr, "restore failed: no local backups found")
			return 1
		}
		fmt.Fprintf(stderr, "restore failed: %v\n", err)
		return 1
	}
	if backupPath == "" {
		fmt.Fprintln(stdout, "restore completed from latest local backup")
	} else {
		fmt.Fprintf(stdout, "restore completed from %s\n", backupPath)
	}
	return 0
}
