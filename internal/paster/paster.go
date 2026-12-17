// Package paster orchestrates smart pasting: reads the clipboard, decides
// whether the content is text, splits it into chunks, and injects Ctrl+V
// between chunks.
package paster

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"webaiclip/internal/chunker"
	"webaiclip/internal/clipboard"
)

// Modes described in Result.
const (
	ModeEmpty   = "empty"
	ModeNonText = "non-text"
	ModeSingle  = "single-paste"
	ModeChunked = "chunked"
)

// Clipboard is the clipboard used by the orchestrator.
type Clipboard interface {
	Types(ctx context.Context) ([]string, error)
	Read(ctx context.Context, mime string) ([]byte, error)
	Write(ctx context.Context, mime string, data []byte) error
	WriteText(ctx context.Context, text string) error
}

// Injector sends the paste shortcut to the focused window.
type Injector interface {
	Paste(ctx context.Context) error
	Close() error
}

// OpenInjector opens the keyboard backend. It is called only when there is
// something to paste and never in dry-run mode.
type OpenInjector func() (Injector, error)

// Config holds the effective paste parameters.
type Config struct {
	ChunkChars       int
	Interval         time.Duration
	RestoreClipboard bool
	StartDelay       time.Duration
	ClipboardSettle  time.Duration
	FinalHold        time.Duration
}

// Sleeper waits for d, respecting context cancellation.
type Sleeper func(ctx context.Context, d time.Duration) error

// Options controls execution and diagnostics.
type Options struct {
	DryRun bool
	Logf   func(format string, args ...any) // detailed diagnostics (verbose)
	Out    io.Writer                        // dry-run output
	Sleep  Sleeper                          // nil uses SleepContext
}

// Result summarizes what happened (or would happen, in dry-run).
type Result struct {
	Mode      string
	DryRun    bool
	TextChars int
	Chunks    int
	Intervals int
	Bytes     int
	MIME      string
}

// SleepContext is the default Sleeper.
func SleepContext(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type runner struct {
	ctx  context.Context
	cfg  Config
	clip Clipboard
	open OpenInjector
	opt  Options
}

// Run executes the smart paste.
func Run(ctx context.Context, cfg Config, clip Clipboard, open OpenInjector, opt Options) (Result, error) {
	if opt.Out == nil {
		opt.Out = io.Discard
	}
	if opt.Sleep == nil {
		opt.Sleep = SleepContext
	}
	r := &runner{ctx: ctx, cfg: cfg, clip: clip, open: open, opt: opt}
	return r.run()
}

func (r *runner) logf(format string, args ...any) {
	if r.opt.Logf != nil {
		r.opt.Logf(format, args...)
	}
}

func (r *runner) wait(d time.Duration) error {
	if err := r.ctx.Err(); err != nil {
		return err
	}
	if d <= 0 {
		return nil
	}
	return r.opt.Sleep(r.ctx, d)
}

// isPasteableText accepts any valid UTF-8 sequence without NUL bytes. Binary
// content or content in another encoding is treated as non-text and pasted
// normally, without splitting.
func isPasteableText(data []byte) bool {
	if !utf8.Valid(data) {
		return false
	}
	return bytes.IndexByte(data, 0) < 0
}

func (r *runner) run() (res Result, retErr error) {
	if r.cfg.ChunkChars < 1 {
		return res, fmt.Errorf("invalid configuration: chunk_chars must be >= 1 (got %d)", r.cfg.ChunkChars)
	}
	if r.cfg.Interval < 0 {
		return res, fmt.Errorf("invalid configuration: negative interval (%v)", r.cfg.Interval)
	}
	res.DryRun = r.opt.DryRun

	types, err := r.clip.Types(r.ctx)
	if err != nil {
		return res, fmt.Errorf("read clipboard types: %w", err)
	}
	if len(types) == 0 {
		r.logf("clipboard is empty; nothing to do")
		if r.opt.DryRun {
			fmt.Fprintln(r.opt.Out, "Clipboard is empty: nothing to do.")
		}
		res.Mode = ModeEmpty
		return res, nil
	}

	// Choose the first plain-text type whose content is valid UTF-8.
	var (
		textData []byte
		origMIME string
		readErrs []error
	)
	for _, mime := range clipboard.TextCandidates(types) {
		data, err := r.clip.Read(r.ctx, mime)
		if err != nil {
			if errors.Is(err, clipboard.ErrNoContent) {
				r.logf("clipboard became empty while reading; nothing to do")
				if r.opt.DryRun {
					fmt.Fprintln(r.opt.Out, "Clipboard is empty: nothing to do.")
				}
				res.Mode = ModeEmpty
				return res, nil
			}
			if r.ctx.Err() != nil {
				return res, r.ctx.Err()
			}
			readErrs = append(readErrs, fmt.Errorf("%s: %w", mime, err))
			continue
		}
		if isPasteableText(data) {
			textData = data
			origMIME = mime
			break
		}
		r.logf("type %q does not contain valid UTF-8 text; ignoring", mime)
	}

	if origMIME == "" {
		candidates := clipboard.TextCandidates(types)
		if len(candidates) > 0 && len(readErrs) == len(candidates) {
			return res, fmt.Errorf("could not read text from clipboard: %w", errors.Join(readErrs...))
		}
		// Image, file, HTML without plain text, binary, etc.: paste normally.
		r.logf("non-text content; pasting normally without changing the clipboard")
		res.Mode = ModeNonText
		return r.pasteOnce(res)
	}

	res.MIME = origMIME
	res.Bytes = len(textData)
	if len(textData) == 0 {
		r.logf("empty text; nothing to do")
		if r.opt.DryRun {
			fmt.Fprintln(r.opt.Out, "Clipboard is empty: nothing to do.")
		}
		res.Mode = ModeEmpty
		return res, nil
	}

	text := string(textData)
	res.TextChars = chunker.Count(text)
	chunks := chunker.Split(text, r.cfg.ChunkChars)
	res.Chunks = len(chunks)
	res.Intervals = len(chunks) - 1

	if len(chunks) <= 1 {
		r.logf("text has %d characters (limit %d); pasting in a single paste", res.TextChars, r.cfg.ChunkChars)
		res.Mode = ModeSingle
		res.Chunks = 1
		res.Intervals = 0
		return r.pasteOnce(res)
	}

	res.Mode = ModeChunked
	gap := r.chunkGap()
	r.logf("text has %d characters: %d chunks (limit %d, interval %s)", res.TextChars, len(chunks), r.cfg.ChunkChars, gap)
	if r.opt.DryRun {
		r.printChunkedPlan(chunks, res.TextChars, gap)
		return res, nil
	}

	// From here on the original clipboard may be changed. On any error or
	// cancellation (including Ctrl+C), it is restored.
	dirty := false
	defer func() {
		if !dirty || !r.cfg.RestoreClipboard {
			return
		}
		rctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := r.clip.Write(rctx, origMIME, textData); err != nil {
			if retErr == nil {
				retErr = fmt.Errorf("restore original clipboard: %w", err)
			} else {
				r.logf("warning: could not restore original clipboard: %v", err)
			}
			return
		}
		dirty = false
		r.logf("original clipboard restored")
	}()

	err = r.withInjector(func(inj Injector) error {
		if err := r.wait(r.cfg.StartDelay); err != nil {
			return err
		}
		for i, chunk := range chunks {
			dirty = true
			if err := r.clip.WriteText(r.ctx, chunk); err != nil {
				return fmt.Errorf("put chunk %d/%d on clipboard: %w", i+1, len(chunks), err)
			}
			r.logf("chunk %d/%d: %d characters on clipboard", i+1, len(chunks), chunker.Count(chunk))

			if err := r.wait(r.cfg.ClipboardSettle); err != nil {
				return err
			}
			if err := inj.Paste(r.ctx); err != nil {
				return fmt.Errorf("send paste shortcut for chunk %d/%d: %w", i+1, len(chunks), err)
			}

			if i < len(chunks)-1 {
				if err := r.wait(gap); err != nil {
					return err
				}
			}
		}
		// Give the target window time to consume the last chunk before
		// returning the original contents to the clipboard.
		return r.wait(r.cfg.FinalHold)
	})
	if err != nil {
		if r.ctx.Err() != nil {
			return res, fmt.Errorf("paste interrupted: %w", r.ctx.Err())
		}
		return res, err
	}

	if r.cfg.RestoreClipboard {
		// Use a dedicated context: even if the interrupt signal arrives right
		// now, the original clipboard should still be returned.
		rctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := r.clip.Write(rctx, origMIME, textData)
		cancel()
		dirty = false // the defer must not try to restore a second time
		if err != nil {
			return res, fmt.Errorf("restore original clipboard: %w", err)
		}
		r.logf("original clipboard restored")
	} else {
		dirty = false
		r.logf("clipboard was not restored (restore_clipboard = false); the last chunk remains")
	}
	return res, nil
}

// pasteOnce pastes the current clipboard contents without modifying them.
func (r *runner) pasteOnce(res Result) (Result, error) {
	res.Chunks = 1
	res.Intervals = 0
	if r.opt.DryRun {
		res.DryRun = true
		switch res.Mode {
		case ModeNonText:
			fmt.Fprintln(r.opt.Out, "Non-text content: pasted normally (1 paste shortcut; clipboard unchanged).")
		default:
			fmt.Fprintf(r.opt.Out, "Text has %d characters (limit %d): pasted in a single paste (clipboard unchanged).\n", res.TextChars, r.cfg.ChunkChars)
		}
		return res, nil
	}
	err := r.withInjector(func(inj Injector) error {
		if err := r.wait(r.cfg.StartDelay); err != nil {
			return err
		}
		return inj.Paste(r.ctx)
	})
	if err != nil {
		if r.ctx.Err() != nil {
			return res, fmt.Errorf("paste interrupted: %w", r.ctx.Err())
		}
		return res, err
	}
	return res, nil
}

func (r *runner) withInjector(fn func(Injector) error) (retErr error) {
	if r.open == nil {
		return errors.New("keyboard backend not configured")
	}
	inj, err := r.open()
	if err != nil {
		return err
	}
	defer func() {
		if cerr := inj.Close(); cerr != nil && retErr == nil {
			retErr = fmt.Errorf("close keyboard backend: %w", cerr)
		}
	}()
	return fn(inj)
}

// chunkGap is the wait between one chunk and the next. The configured interval
// never goes below ClipboardSettle: even with interval_seconds = 0, the current
// chunk must remain on the clipboard long enough for the target window to read
// it before being replaced.
func (r *runner) chunkGap() time.Duration {
	if r.cfg.Interval < r.cfg.ClipboardSettle {
		return r.cfg.ClipboardSettle
	}
	return r.cfg.Interval
}

func (r *runner) printChunkedPlan(chunks []string, total int, gap time.Duration) {
	var b strings.Builder
	fmt.Fprintf(&b, "Dry-run mode: no keys will be injected and the clipboard will not be changed.\n")
	fmt.Fprintf(&b, "Text has %d characters > limit %d: %d chunks, %d intervals of %s.\n",
		total, r.cfg.ChunkChars, len(chunks), len(chunks)-1, gap)
	for i, c := range chunks {
		fmt.Fprintf(&b, "  chunk %d/%d: %d characters\n", i+1, len(chunks), chunker.Count(c))
	}
	fmt.Fprintf(&b, "Total interval between pastes: %s.\n", time.Duration(len(chunks)-1)*gap)
	fmt.Fprint(r.opt.Out, b.String())
}
