package paster

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"webaiclip/internal/clipboard"
)

// --- test doubles ------------------------------------------------------------

type writeOp struct {
	mime string
	data []byte
	text bool
}

type fakeClipboard struct {
	types       []string
	contents    map[string][]byte
	readErrors  map[string]error
	writeErrors map[int]error // error on the nth write (1-based)

	readCalls  []string
	writeCalls int
	writes     []writeOp
	events     *[]string
}

func (f *fakeClipboard) log(ev string) {
	if f.events != nil {
		*f.events = append(*f.events, ev)
	}
}

func (f *fakeClipboard) Types(context.Context) ([]string, error) {
	f.log("types")
	return append([]string(nil), f.types...), nil
}

func (f *fakeClipboard) Read(_ context.Context, mime string) ([]byte, error) {
	f.readCalls = append(f.readCalls, mime)
	f.log("read:" + mime)
	if err := f.readErrors[mime]; err != nil {
		return nil, err
	}
	data, ok := f.contents[mime]
	if !ok {
		return nil, fmt.Errorf("missing content in fake for %s", mime)
	}
	return append([]byte(nil), data...), nil
}

func (f *fakeClipboard) recordWrite(mime string, data []byte, text bool) error {
	f.writeCalls++
	f.log(fmt.Sprintf("write#%d", f.writeCalls))
	if err := f.writeErrors[f.writeCalls]; err != nil {
		f.log(fmt.Sprintf("write-error#%d", f.writeCalls))
		return err
	}
	f.writes = append(f.writes, writeOp{mime: mime, data: append([]byte(nil), data...), text: text})
	if text {
		f.log(fmt.Sprintf("write-text:%d", len(data)))
	} else {
		f.log(fmt.Sprintf("write:%s:%d", mime, len(data)))
	}
	return nil
}

func (f *fakeClipboard) Write(_ context.Context, mime string, data []byte) error {
	return f.recordWrite(mime, data, false)
}

func (f *fakeClipboard) WriteText(_ context.Context, text string) error {
	return f.recordWrite(clipboard.PlainTextMIME, []byte(text), true)
}

type fakeInjector struct {
	pastes   int
	failAt   int // fail on the nth paste (1-based)
	closed   bool
	closeErr error
	events   *[]string
}

func (f *fakeInjector) log(ev string) {
	if f.events != nil {
		*f.events = append(*f.events, ev)
	}
}

func (f *fakeInjector) Paste(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.pastes++
	f.log(fmt.Sprintf("paste:%d", f.pastes))
	if f.failAt == f.pastes {
		return errors.New("simulated injection failure")
	}
	return nil
}

func (f *fakeInjector) Close() error {
	f.closed = true
	f.log("close")
	return f.closeErr
}

type opener struct {
	inj    *fakeInjector
	opens  int
	events *[]string
}

func (o *opener) Open() (Injector, error) {
	o.opens++
	if o.events != nil {
		*o.events = append(*o.events, "open")
	}
	return o.inj, nil
}

type rig struct {
	clip     *fakeClipboard
	inj      *fakeInjector
	open     *opener
	events   []string
	out      bytes.Buffer
	logs     []string
	sleeps   []time.Duration
	cfg      Config
	failWait int // fail (canceling ctx) on the nth wait
}

func newRig(types []string, contents map[string][]byte) *rig {
	r := &rig{
		clip: &fakeClipboard{types: types, contents: contents, readErrors: map[string]error{}, writeErrors: map[int]error{}},
		inj:  &fakeInjector{},
		cfg: Config{
			ChunkChars:       15000,
			Interval:         time.Second,
			RestoreClipboard: true,
			StartDelay:       150 * time.Millisecond,
			ClipboardSettle:  60 * time.Millisecond,
			FinalHold:        300 * time.Millisecond,
		},
	}
	r.clip.events = &r.events
	r.inj.events = &r.events
	r.open = &opener{inj: r.inj, events: &r.events}
	return r
}

func (r *rig) sleepFn(cancel context.CancelFunc) Sleeper {
	n := 0
	return func(ctx context.Context, d time.Duration) error {
		n++
		r.sleeps = append(r.sleeps, d)
		r.events = append(r.events, "sleep:"+d.String())
		if r.failWait > 0 && n == r.failWait {
			if cancel != nil {
				cancel()
			}
			return context.Canceled
		}
		return ctx.Err()
	}
}

func (r *rig) run(ctx context.Context, opt Options) (Result, error) {
	if opt.Out == nil {
		opt.Out = &r.out
	}
	if opt.Logf == nil {
		opt.Logf = func(format string, args ...any) {
			r.logs = append(r.logs, fmt.Sprintf(format, args...))
		}
	}
	if opt.Sleep == nil {
		opt.Sleep = r.sleepFn(nil)
	}
	return Run(ctx, r.cfg, r.clip, r.open.Open, opt)
}

// --- tests -------------------------------------------------------------------

func TestChunkedLongTextExactSequence(t *testing.T) {
	text := strings.Repeat("a", 45002)
	r := newRig([]string{"text/plain;charset=utf-8", "text/plain"}, map[string][]byte{
		"text/plain;charset=utf-8": []byte(text),
		"text/plain":               []byte("should not be read"),
	})

	res, err := r.run(context.Background(), Options{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Mode != ModeChunked || res.DryRun {
		t.Errorf("Mode=%q DryRun=%v", res.Mode, res.DryRun)
	}
	if res.TextChars != 45002 || res.Bytes != 45002 || res.Chunks != 4 || res.Intervals != 3 {
		t.Errorf("unexpected result: %+v", res)
	}
	if res.MIME != "text/plain;charset=utf-8" {
		t.Errorf("MIME = %q", res.MIME)
	}
	if len(r.clip.readCalls) != 1 {
		t.Errorf("reads = %v, expected only the first candidate", r.clip.readCalls)
	}

	// 4 text chunks + 1 restore of the original.
	if len(r.clip.writes) != 5 {
		t.Fatalf("writes = %d (%+v), expected 5", len(r.clip.writes), r.clip.writes)
	}
	wantLens := []int{15000, 15000, 15000, 2}
	var joined strings.Builder
	for i, want := range wantLens {
		w := r.clip.writes[i]
		if !w.text || w.mime != clipboard.PlainTextMIME {
			t.Errorf("write %d is not WriteText: %+v", i, w)
		}
		if len(w.data) != want {
			t.Errorf("chunk %d has %d bytes, expected %d", i+1, len(w.data), want)
		}
		joined.Write(w.data)
	}
	if joined.String() != text {
		t.Error("chunk contents differ from the original text")
	}
	restore := r.clip.writes[4]
	if restore.text || restore.mime != "text/plain;charset=utf-8" || string(restore.data) != text {
		t.Errorf("incorrect restore: text=%v mime=%q bytes=%d", restore.text, restore.mime, len(restore.data))
	}

	if r.open.opens != 1 || r.inj.pastes != 4 || !r.inj.closed {
		t.Errorf("injector: opens=%d pastes=%d closed=%v", r.open.opens, r.inj.pastes, r.inj.closed)
	}

	wantEvents := []string{
		"types",
		"read:text/plain;charset=utf-8",
		"open",
		"sleep:150ms",
		"write#1", "write-text:15000", "sleep:60ms", "paste:1", "sleep:1s",
		"write#2", "write-text:15000", "sleep:60ms", "paste:2", "sleep:1s",
		"write#3", "write-text:15000", "sleep:60ms", "paste:3", "sleep:1s",
		"write#4", "write-text:2", "sleep:60ms", "paste:4", "sleep:300ms",
		"close",
		"write#5", "write:text/plain;charset=utf-8:45002",
	}
	if !reflect.DeepEqual(r.events, wantEvents) {
		t.Fatalf("event order differs:\n got: %v\nwant: %v", r.events, wantEvents)
	}

	// Exactly 3 1s intervals between chunks.
	intervals := 0
	for _, d := range r.sleeps {
		if d == time.Second {
			intervals++
		}
	}
	if intervals != 3 {
		t.Errorf("1s intervals = %d, expected 3", intervals)
	}
}

func TestChunkedPreservesWhitespaceAndSpecialChars(t *testing.T) {
	// 13 graphemes; limit 5 => chunks of 5, 5, and 3.
	text := "  a\tb\ncd\r\n😀e\u0301f "
	r := newRig([]string{"UTF8_STRING"}, map[string][]byte{"UTF8_STRING": []byte(text)})
	r.cfg.ChunkChars = 5
	r.cfg.Interval = 200 * time.Millisecond

	res, err := r.run(context.Background(), Options{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Chunks != 3 || res.Intervals != 2 {
		t.Fatalf("result: %+v", res)
	}
	var joined strings.Builder
	for i := 0; i < 3; i++ {
		joined.Write(r.clip.writes[i].data)
	}
	if joined.String() != text {
		t.Fatalf("text altered:\n got %q\nwant %q", joined.String(), text)
	}
	if string(r.clip.writes[0].data) != "  a\tb" {
		t.Errorf("chunk 1 = %q", r.clip.writes[0].data)
	}
	if string(r.clip.writes[1].data) != "\ncd\r\n😀" {
		t.Errorf("chunk 2 = %q", r.clip.writes[1].data)
	}
	if string(r.clip.writes[2].data) != "e\u0301f " {
		t.Errorf("chunk 3 = %q", r.clip.writes[2].data)
	}
	if r.clip.writes[3].mime != "UTF8_STRING" {
		t.Errorf("restore should use the original MIME UTF8_STRING: %+v", r.clip.writes[3])
	}
}

func TestShortTextPastesOnceWithoutChangingClipboard(t *testing.T) {
	for _, text := range []string{"hello", strings.Repeat("x", 15000)} {
		r := newRig([]string{"text/plain;charset=utf-8"}, map[string][]byte{"text/plain;charset=utf-8": []byte(text)})
		res, err := r.run(context.Background(), Options{})
		if err != nil {
			t.Fatalf("Run(%d chars): %v", len(text), err)
		}
		if res.Mode != ModeSingle || res.Chunks != 1 || res.Intervals != 0 || res.TextChars != len([]rune(text)) {
			t.Errorf("result (%d chars): %+v", len(text), res)
		}
		if len(r.clip.writes) != 0 || r.clip.writeCalls != 0 {
			t.Errorf("clipboard was changed for short text: %+v", r.clip.writes)
		}
		if r.inj.pastes != 1 || r.open.opens != 1 || !r.inj.closed {
			t.Errorf("injector: opens=%d pastes=%d closed=%v", r.open.opens, r.inj.pastes, r.inj.closed)
		}
		wantEvents := []string{"types", "read:text/plain;charset=utf-8", "open", "sleep:150ms", "paste:1", "close"}
		if !reflect.DeepEqual(r.events, wantEvents) {
			t.Errorf("events = %v, expected %v", r.events, wantEvents)
		}
	}
}

func TestNonTextPastesNormally(t *testing.T) {
	for name, types := range map[string][]string{
		"image":     {"image/png", "application/x-kde-cutselection"},
		"html only": {"text/html", "text/uri-list"},
		"no text":   {"application/octet-stream", "TIMESTAMP"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(types, nil)
			res, err := r.run(context.Background(), Options{})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if res.Mode != ModeNonText || res.Chunks != 1 || res.Intervals != 0 {
				t.Errorf("result: %+v", res)
			}
			if len(r.clip.readCalls) != 0 {
				t.Errorf("should not read non-text content: %v", r.clip.readCalls)
			}
			if r.clip.writeCalls != 0 {
				t.Error("clipboard should not be changed")
			}
			if r.inj.pastes != 1 || r.open.opens != 1 || !r.inj.closed {
				t.Errorf("injector: opens=%d pastes=%d closed=%v", r.open.opens, r.inj.pastes, r.inj.closed)
			}
			wantEvents := []string{"types", "open", "sleep:150ms", "paste:1", "close"}
			if !reflect.DeepEqual(r.events, wantEvents) {
				t.Errorf("events = %v, expected %v", r.events, wantEvents)
			}
		})
	}
}

func TestInvalidUTF8OrNulTreatedAsNonText(t *testing.T) {
	cases := map[string][]byte{
		"invalid utf8": {0xff, 0xfe, 0x00, 0x41},
		"nul":          []byte("text\x00binary"),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			r := newRig([]string{"text/plain;charset=utf-8", "text/plain"}, map[string][]byte{
				"text/plain;charset=utf-8": data,
				"text/plain":               data,
			})
			res, err := r.run(context.Background(), Options{})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if res.Mode != ModeNonText || res.MIME != "" {
				t.Errorf("result: %+v", res)
			}
			if r.clip.writeCalls != 0 {
				t.Error("clipboard should not be changed")
			}
			if r.inj.pastes != 1 {
				t.Errorf("pastes = %d, expected 1", r.inj.pastes)
			}
			// It must try both text candidates before concluding it is not text.
			if len(r.clip.readCalls) != 2 {
				t.Errorf("reads = %v, expected 2 candidates", r.clip.readCalls)
			}
		})
	}
}

func TestEmptyClipboardOrEmptyTextDoesNothing(t *testing.T) {
	t.Run("no types", func(t *testing.T) {
		r := newRig(nil, nil)
		res, err := r.run(context.Background(), Options{})
		if err != nil {
			t.Fatal(err)
		}
		if res.Mode != ModeEmpty || r.open.opens != 0 || r.inj.pastes != 0 || len(r.events) != 1 {
			t.Errorf("res=%+v opens=%d pastes=%d events=%v", res, r.open.opens, r.inj.pastes, r.events)
		}
	})
	t.Run("empty text", func(t *testing.T) {
		r := newRig([]string{"text/plain"}, map[string][]byte{"text/plain": {}})
		res, err := r.run(context.Background(), Options{})
		if err != nil {
			t.Fatal(err)
		}
		if res.Mode != ModeEmpty || r.open.opens != 0 || r.clip.writeCalls != 0 {
			t.Errorf("res=%+v opens=%d writes=%d", res, r.open.opens, r.clip.writeCalls)
		}
	})
	t.Run("emptied during read", func(t *testing.T) {
		r := newRig([]string{"text/plain"}, map[string][]byte{})
		r.clip.readErrors["text/plain"] = clipboard.ErrNoContent
		res, err := r.run(context.Background(), Options{})
		if err != nil {
			t.Fatal(err)
		}
		if res.Mode != ModeEmpty || r.open.opens != 0 {
			t.Errorf("res=%+v opens=%d", res, r.open.opens)
		}
	})
}

func TestTextCandidateFallbackOnReadError(t *testing.T) {
	text := strings.Repeat("z", 45)
	r := newRig([]string{"text/plain;charset=utf-8", "UTF8_STRING", "text/plain"}, map[string][]byte{
		"UTF8_STRING": []byte(text),
		"text/plain":  []byte("other"),
	})
	r.clip.readErrors["text/plain;charset=utf-8"] = errors.New("clipboard owner did not respond")
	r.cfg.ChunkChars = 20

	res, err := r.run(context.Background(), Options{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	wantReads := []string{"text/plain;charset=utf-8", "UTF8_STRING"}
	if !reflect.DeepEqual(r.clip.readCalls, wantReads) {
		t.Errorf("reads = %v, expected %v", r.clip.readCalls, wantReads)
	}
	if res.MIME != "UTF8_STRING" || res.Chunks != 3 {
		t.Errorf("result: %+v", res)
	}
	last := r.clip.writes[len(r.clip.writes)-1]
	if last.mime != "UTF8_STRING" || string(last.data) != text {
		t.Errorf("restore used wrong MIME/bytes: mime=%q bytes=%d", last.mime, len(last.data))
	}
}

func TestAllTextCandidatesFailToRead(t *testing.T) {
	r := newRig([]string{"text/plain;charset=utf-8", "UTF8_STRING"}, map[string][]byte{})
	r.clip.readErrors["text/plain;charset=utf-8"] = errors.New("failure 1")
	r.clip.readErrors["UTF8_STRING"] = errors.New("failure 2")

	_, err := r.run(context.Background(), Options{})
	if err == nil || !strings.Contains(err.Error(), "could not read text from clipboard") {
		t.Fatalf("error = %v", err)
	}
	if r.open.opens != 0 || r.inj.pastes != 0 || r.clip.writeCalls != 0 {
		t.Errorf("nothing should be pasted: opens=%d pastes=%d writes=%d", r.open.opens, r.inj.pastes, r.clip.writeCalls)
	}
}

func TestRestoreDisabledLeavesLastChunk(t *testing.T) {
	text := strings.Repeat("b", 25)
	r := newRig([]string{"text/plain"}, map[string][]byte{"text/plain": []byte(text)})
	r.cfg.ChunkChars = 10
	r.cfg.Interval = 0
	r.cfg.RestoreClipboard = false

	res, err := r.run(context.Background(), Options{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Chunks != 3 || res.Intervals != 2 {
		t.Fatalf("result: %+v", res)
	}
	if len(r.clip.writes) != 3 {
		t.Fatalf("writes = %d, expected 3 (no restore)", len(r.clip.writes))
	}
	if string(r.clip.writes[2].data) != "bbbbb" {
		t.Errorf("last chunk = %q", r.clip.writes[2].data)
	}
	for _, ev := range r.events {
		if strings.HasPrefix(ev, "write:text/plain") {
			t.Errorf("should not restore: %v", r.events)
		}
	}
	// Zero interval does not generate sleep(0); between chunks clipboard_settle_ms
	// (60ms) is the minimum time for the target window to read each chunk.
	for _, d := range r.sleeps {
		if d == 0 {
			t.Errorf("sleep(0) should not be called: %v", r.sleeps)
		}
	}
	wantSleeps := []time.Duration{
		150 * time.Millisecond, // start
		60 * time.Millisecond,  // settle before chunk 1
		60 * time.Millisecond,  // effective interval after chunk 1
		60 * time.Millisecond,  // settle before chunk 2
		60 * time.Millisecond,  // effective interval after chunk 2
		60 * time.Millisecond,  // settle before chunk 3
		300 * time.Millisecond, // final hold
	}
	if !reflect.DeepEqual(r.sleeps, wantSleeps) {
		t.Errorf("sleeps = %v, expected %v", r.sleeps, wantSleeps)
	}
}

func TestChunkGapNeverBelowClipboardSettle(t *testing.T) {
	text := strings.Repeat("j", 20)
	r := newRig([]string{"text/plain"}, map[string][]byte{"text/plain": []byte(text)})
	r.cfg = Config{
		ChunkChars:       10,
		Interval:         10 * time.Millisecond, // smaller than settle
		RestoreClipboard: true,
		ClipboardSettle:  60 * time.Millisecond,
	}
	res, err := r.run(context.Background(), Options{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Chunks != 2 || res.Intervals != 1 {
		t.Fatalf("res = %+v", res)
	}
	want := []time.Duration{60 * time.Millisecond, 60 * time.Millisecond, 60 * time.Millisecond}
	if !reflect.DeepEqual(r.sleeps, want) {
		t.Fatalf("sleeps = %v, expected %v (settle, gap=settle, settle)", r.sleeps, want)
	}
}

func TestChunkGapUsesConfiguredIntervalWhenLarger(t *testing.T) {
	text := strings.Repeat("k", 20)
	r := newRig([]string{"text/plain"}, map[string][]byte{"text/plain": []byte(text)})
	r.cfg = Config{
		ChunkChars:       10,
		Interval:         250 * time.Millisecond,
		RestoreClipboard: true,
		ClipboardSettle:  60 * time.Millisecond,
	}
	if _, err := r.run(context.Background(), Options{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	want := []time.Duration{60 * time.Millisecond, 250 * time.Millisecond, 60 * time.Millisecond}
	if !reflect.DeepEqual(r.sleeps, want) {
		t.Fatalf("sleeps = %v, expected %v (settle, configured interval, settle)", r.sleeps, want)
	}
}

func TestPasteFailureRestoresOriginalClipboard(t *testing.T) {
	text := strings.Repeat("c", 30)
	r := newRig([]string{"text/plain;charset=utf-8"}, map[string][]byte{"text/plain;charset=utf-8": []byte(text)})
	r.cfg.ChunkChars = 10
	r.inj.failAt = 2

	res, err := r.run(context.Background(), Options{})
	if err == nil || !strings.Contains(err.Error(), "chunk 2/3") {
		t.Fatalf("error = %v, expected failure in chunk 2/3", err)
	}
	if res.Mode != ModeChunked {
		t.Errorf("res = %+v", res)
	}
	if !r.inj.closed {
		t.Error("injector should be closed")
	}
	if r.inj.pastes != 2 {
		t.Errorf("pastes = %d, expected 2 attempts", r.inj.pastes)
	}
	// 2 chunks written + restore of the original.
	if len(r.clip.writes) != 3 {
		t.Fatalf("writes = %d (%+v), expected 3", len(r.clip.writes), r.clip.writes)
	}
	last := r.clip.writes[2]
	if last.text || last.mime != "text/plain;charset=utf-8" || string(last.data) != text {
		t.Errorf("incorrect restore: %+v", last)
	}
	if !reflect.DeepEqual(r.events[len(r.events)-3:], []string{"close", "write#3", "write:text/plain;charset=utf-8:30"}) {
		t.Errorf("end of events = %v", r.events[len(r.events)-3:])
	}
}

func TestFirstWriteFailureAttemptsRestore(t *testing.T) {
	text := strings.Repeat("d", 25)
	r := newRig([]string{"text/plain"}, map[string][]byte{"text/plain": []byte(text)})
	r.cfg.ChunkChars = 10
	r.clip.writeErrors[1] = errors.New("wl-copy failed")

	_, err := r.run(context.Background(), Options{})
	if err == nil || !strings.Contains(err.Error(), "chunk 1/3") {
		t.Fatalf("error = %v", err)
	}
	if r.inj.pastes != 0 {
		t.Errorf("pastes = %d, expected 0", r.inj.pastes)
	}
	if r.clip.writeCalls != 2 {
		t.Errorf("write attempts = %d, expected 2 (failed chunk + restore)", r.clip.writeCalls)
	}
	if len(r.clip.writes) != 1 {
		t.Fatalf("successful writes = %d, expected 1 (restore)", len(r.clip.writes))
	}
	last := r.clip.writes[0]
	if last.text || last.mime != "text/plain" || string(last.data) != text {
		t.Errorf("original not restored: %+v", last)
	}
}

func TestSecondWriteFailureRestoresOriginal(t *testing.T) {
	text := strings.Repeat("e", 25)
	r := newRig([]string{"text/plain"}, map[string][]byte{"text/plain": []byte(text)})
	r.cfg.ChunkChars = 10
	r.clip.writeErrors[2] = errors.New("wl-copy failed")

	_, err := r.run(context.Background(), Options{})
	if err == nil || !strings.Contains(err.Error(), "chunk 2/3") {
		t.Fatalf("error = %v", err)
	}
	if r.inj.pastes != 1 {
		t.Errorf("pastes = %d, expected 1", r.inj.pastes)
	}
	if r.clip.writeCalls != 3 { // chunk 1 ok, chunk 2 failed, restore
		t.Fatalf("write attempts = %d, expected 3", r.clip.writeCalls)
	}
	last := r.clip.writes[len(r.clip.writes)-1]
	if last.text || string(last.data) != text {
		t.Errorf("original not restored: %+v", last)
	}
}

func TestFinalRestoreFailureReportedOnce(t *testing.T) {
	text := strings.Repeat("f", 25)
	r := newRig([]string{"text/plain"}, map[string][]byte{"text/plain": []byte(text)})
	r.cfg.ChunkChars = 10
	r.clip.writeErrors[4] = errors.New("disk full") // 3 chunks + restore

	_, err := r.run(context.Background(), Options{})
	if err == nil || !strings.Contains(err.Error(), "restore original clipboard") {
		t.Fatalf("error = %v", err)
	}
	if r.clip.writeCalls != 4 {
		t.Errorf("write attempts = %d, expected 4 (without repeating restore)", r.clip.writeCalls)
	}
}

func TestCancellationDuringIntervalRestoresOriginal(t *testing.T) {
	text := strings.Repeat("g", 30)
	r := newRig([]string{"text/plain"}, map[string][]byte{"text/plain": []byte(text)})
	r.cfg.ChunkChars = 10
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.failWait = 3 // start(1), settle(2), interval(3)

	_, err := r.run(ctx, Options{Sleep: r.sleepFn(cancel)})
	if err == nil || !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "paste interrupted") {
		t.Fatalf("error = %v", err)
	}
	if r.inj.pastes != 1 {
		t.Errorf("pastes = %d, expected 1", r.inj.pastes)
	}
	if !r.inj.closed {
		t.Error("injector should be closed")
	}
	if len(r.clip.writes) != 2 {
		t.Fatalf("writes = %+v, expected chunk + restore", r.clip.writes)
	}
	last := r.clip.writes[1]
	if last.text || string(last.data) != text {
		t.Errorf("original not restored after cancellation: %+v", last)
	}
	if got := r.events[len(r.events)-1]; got != "write:text/plain:30" {
		t.Errorf("last event = %q, expected restore", got)
	}
}

func TestDryRunLongTextDoesNotTouchAnything(t *testing.T) {
	text := strings.Repeat("h", 45002)
	r := newRig([]string{"text/plain;charset=utf-8"}, map[string][]byte{"text/plain;charset=utf-8": []byte(text)})

	res, err := r.run(context.Background(), Options{DryRun: true})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.DryRun || res.Mode != ModeChunked || res.Chunks != 4 || res.Intervals != 3 {
		t.Errorf("result: %+v", res)
	}
	if r.open.opens != 0 || len(r.sleeps) != 0 || r.clip.writeCalls != 0 {
		t.Errorf("dry-run had side effects: opens=%d sleeps=%v writes=%d", r.open.opens, r.sleeps, r.clip.writeCalls)
	}
	if len(r.events) != 2 {
		t.Errorf("events = %v", r.events)
	}
	out := r.out.String()
	for _, want := range []string{
		"Dry-run mode",
		"45002 characters",
		"15000",
		"4 chunks",
		"3 intervals of 1s",
		"chunk 1/4: 15000 characters",
		"chunk 4/4: 2 characters",
		"Total interval between pastes: 3s",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("dry-run output does not contain %q:\n%s", want, out)
		}
	}
}

func TestDryRunShortAndNonText(t *testing.T) {
	r := newRig([]string{"text/plain"}, map[string][]byte{"text/plain": []byte("hi")})
	res, err := r.run(context.Background(), Options{DryRun: true})
	if err != nil || res.Mode != ModeSingle || !res.DryRun || r.open.opens != 0 {
		t.Errorf("short: res=%+v err=%v opens=%d", res, err, r.open.opens)
	}
	if !strings.Contains(r.out.String(), "single paste") {
		t.Errorf("output: %s", r.out.String())
	}

	r2 := newRig([]string{"image/png"}, nil)
	res, err = r2.run(context.Background(), Options{DryRun: true})
	if err != nil || res.Mode != ModeNonText || !res.DryRun || r2.open.opens != 0 {
		t.Errorf("non-text: res=%+v err=%v opens=%d", res, err, r2.open.opens)
	}
	if !strings.Contains(r2.out.String(), "Non-text") {
		t.Errorf("output: %s", r2.out.String())
	}

	r3 := newRig(nil, nil)
	_, err = r3.run(context.Background(), Options{DryRun: true})
	if err != nil || !strings.Contains(r3.out.String(), "empty") {
		t.Errorf("empty: err=%v out=%q", err, r3.out.String())
	}
}

func TestZeroDurationsDoNotSleep(t *testing.T) {
	text := strings.Repeat("i", 20)
	r := newRig([]string{"text/plain"}, map[string][]byte{"text/plain": []byte(text)})
	r.cfg = Config{ChunkChars: 10, Interval: 0, RestoreClipboard: true}
	res, err := r.run(context.Background(), Options{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Chunks != 2 || res.Intervals != 1 {
		t.Errorf("res = %+v", res)
	}
	if len(r.sleeps) != 0 {
		t.Errorf("sleeps = %v, expected none", r.sleeps)
	}
	if r.inj.pastes != 2 || len(r.clip.writes) != 3 {
		t.Errorf("pastes=%d writes=%d", r.inj.pastes, len(r.clip.writes))
	}
}

func TestInvalidConfigRejectedBeforeTouchingClipboard(t *testing.T) {
	r := newRig([]string{"text/plain"}, map[string][]byte{"text/plain": []byte("abc")})
	r.cfg.ChunkChars = 0
	if _, err := r.run(context.Background(), Options{}); err == nil {
		t.Fatal("expected error for chunk_chars=0")
	}
	if len(r.events) != 0 {
		t.Errorf("should not touch the clipboard: %v", r.events)
	}
}

func TestRealSleepContext(t *testing.T) {
	start := time.Now()
	if err := SleepContext(context.Background(), 5*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) < 4*time.Millisecond {
		t.Error("slept less than expected")
	}
	if err := SleepContext(context.Background(), 0); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := SleepContext(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("expected context.Canceled, got %v", err)
	}
}
