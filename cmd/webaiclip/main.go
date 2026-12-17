// webaiclip pastes clipboard contents in chunks when the text exceeds the
// configured limit, preserving line breaks, spaces, and special characters
// exactly.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"webaiclip/internal/clipboard"
	"webaiclip/internal/config"
	"webaiclip/internal/input"
	"webaiclip/internal/instancelock"
	"webaiclip/internal/paster"
)

const version = "1.0.0"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("webaiclip", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		configFlag  string
		dryRun      bool
		initConfig  bool
		verbose     bool
		showVersion bool
	)
	fs.StringVar(&configFlag, "config", "", "use this configuration file")
	fs.BoolVar(&dryRun, "dry-run", false, "show the plan without changing the clipboard or injecting keys")
	fs.BoolVar(&initConfig, "init-config", false, "create the default configuration file and exit")
	fs.BoolVar(&verbose, "verbose", false, "show execution details on stderr")
	fs.BoolVar(&showVersion, "version", false, "show the version and exit")
	fs.Usage = func() {
		fmt.Fprintf(stderr, `Usage: webaiclip [options]

Smart paste: text longer than chunk_chars is pasted in chunks, with the
configured interval between them. Non-text content (images, files, etc.) is
pasted normally, without changes.

Options:
`)
		fs.PrintDefaults()
		fmt.Fprintf(stderr, "\nDefault configuration file: %s\n", defaultConfigPathForHelp())
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "webaiclip: error: unexpected arguments: %v\n", fs.Args())
		fs.Usage()
		return 2
	}
	if showVersion {
		fmt.Fprintf(stdout, "webaiclip %s\n", version)
		return 0
	}

	logf := func(format string, args ...any) {}
	if verbose {
		logf = func(format string, args ...any) {
			fmt.Fprintf(stderr, "webaiclip: "+format+"\n", args...)
		}
	}

	cfgPath, explicitPath, err := resolveConfigPath(configFlag)
	if err != nil {
		fmt.Fprintf(stderr, "webaiclip: error: %v\n", err)
		return 1
	}

	if initConfig {
		created, err := config.WriteDefault(cfgPath)
		if err != nil {
			fmt.Fprintf(stderr, "webaiclip: error: %v\n", err)
			return 1
		}
		if created {
			fmt.Fprintf(stdout, "Default configuration created at %s\n", cfgPath)
		} else {
			fmt.Fprintf(stdout, "Configuration file already exists at %s; nothing was changed.\n", cfgPath)
		}
		return 0
	}

	cfg, err := loadConfig(cfgPath, explicitPath, logf)
	if err != nil {
		fmt.Fprintf(stderr, "webaiclip: error: %v\n", err)
		return 1
	}
	if _, err := input.ParseShortcut(cfg.PasteShortcut); err != nil {
		fmt.Fprintf(stderr, "webaiclip: error: configuration at %s: %v\n", cfgPath, err)
		return 1
	}
	logf("configuration: %s (chunk_chars=%d, interval=%s, restore=%v, shortcut=%q, backend=%q)",
		cfgPath, cfg.ChunkChars, cfg.Interval(), cfg.RestoreClipboard, cfg.PasteShortcut, cfg.InputBackend)

	// Prevent concurrent runs (for example, a repeated global hotkey or one
	// equal to the injected paste shortcut), which would cause overlapping
	// pastes and clipboard restores. Dry-run changes nothing and does not need
	// the lock.
	if !dryRun {
		lock, err := instancelock.Acquire(instancelock.DefaultPath())
		if errors.Is(err, instancelock.ErrBusy) {
			fmt.Fprintln(stderr, "webaiclip: a paste is already in progress; call ignored")
			return 0
		}
		if err != nil {
			fmt.Fprintf(stderr, "webaiclip: error: %v\n", err)
			return 1
		}
		defer func() {
			if rerr := lock.Release(); rerr != nil {
				logf("warning: %v", rerr)
			}
		}()
	}

	clipBackend := os.Getenv("WEBAICLIP_CLIPBOARD_BACKEND")
	clip, err := clipboard.New(clipBackend)
	if err != nil {
		fmt.Fprintf(stderr, "webaiclip: error: %v\n", err)
		return 1
	}

	openInjector := func() (paster.Injector, error) {
		logf("opening keyboard backend (input_backend=%q)", cfg.InputBackend)
		inj, err := input.Open(input.Options{
			Shortcut:     cfg.PasteShortcut,
			Backend:      cfg.InputBackend,
			UinputSettle: cfg.UinputSettle(),
		})
		if err != nil {
			return nil, err
		}
		return inj, nil
	}

	res, err := paster.Run(ctx, paster.Config{
		ChunkChars:       cfg.ChunkChars,
		Interval:         cfg.Interval(),
		RestoreClipboard: cfg.RestoreClipboard,
		StartDelay:       cfg.StartDelay(),
		ClipboardSettle:  cfg.ClipboardSettle(),
		FinalHold:        cfg.FinalHold(),
	}, clip, openInjector, paster.Options{
		DryRun: dryRun,
		Logf:   logf,
		Out:    stdout,
		Sleep:  paster.SleepContext,
	})
	if err != nil {
		fmt.Fprintf(stderr, "webaiclip: error: %v\n", err)
		if errors.Is(err, context.Canceled) {
			return 130
		}
		return 1
	}

	if verbose {
		logf("completed: mode=%s chunks=%d intervals=%d chars=%d bytes=%d dry_run=%v",
			res.Mode, res.Chunks, res.Intervals, res.TextChars, res.Bytes, res.DryRun)
	}
	return 0
}

// resolveConfigPath decides which file to use. explicitPath indicates that the
// user chose the path (via -config or WEBAICLIP_CONFIG), in which case a
// missing file is an error instead of being created automatically.
func resolveConfigPath(flagValue string) (path string, explicitPath bool, err error) {
	if flagValue != "" {
		return flagValue, true, nil
	}
	if env := os.Getenv("WEBAICLIP_CONFIG"); env != "" {
		return env, true, nil
	}
	p, err := config.DefaultPath()
	if err != nil {
		return "", false, err
	}
	return p, false, nil
}

func loadConfig(path string, explicitPath bool, logf func(string, ...any)) (config.Config, error) {
	cfg, err := config.Load(path)
	if err == nil {
		return cfg, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return config.Config{}, err
	}
	if explicitPath {
		return config.Config{}, fmt.Errorf("configuration file not found: %s", path)
	}
	// First run without a configuration: create the default template and
	// proceed with default values. If writing fails, still paste using the
	// defaults.
	created, werr := config.WriteDefault(path)
	if werr != nil {
		logf("warning: could not create default configuration at %s: %v", path, werr)
	} else if created {
		logf("default configuration created at %s", path)
	}
	return config.Default(), nil
}

func defaultConfigPathForHelp() string {
	p, err := config.DefaultPath()
	if err != nil {
		return "~/.config/webaiclip/config.toml"
	}
	return p
}
