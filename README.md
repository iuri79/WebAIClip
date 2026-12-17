# webaiclip

Smart paste for Linux: when the clipboard text is longer than the configured
limit, **webaiclip** pastes it in chunks, with an interval between them,
preserving line breaks, spaces, accents, emojis, and other special characters
exactly.

It is meant to be invoked by a global hotkey: focus the target window (browser,
editor, chat, etc.) and press the hotkey; webaiclip reads the clipboard and
injects the paste shortcut (Ctrl+V by default) into the focused window.

## How it works

1. Reads the configuration from `~/.config/webaiclip/config.toml` (or
   `$XDG_CONFIG_HOME/webaiclip/config.toml`). On first run, if the file does not
   exist, the default template is created automatically.
2. Inspects the types offered by the clipboard:
   - **Plain text** (`text/plain;charset=utf-8`, `UTF8_STRING`, `text/plain`, etc.):
     read and validated as UTF-8.
   - **Anything else** (image, files, HTML without plain text, binary): webaiclip
     just sends **one** normal paste without changing the clipboard.
3. If the text is at most `chunk_chars` characters long, it is also pasted once,
   without touching the clipboard.
4. If the text exceeds `chunk_chars`, it is split into chunks. For each chunk:
   - the chunk is placed on the clipboard as UTF-8 plain text;
   - webaiclip sends the paste shortcut to the focused window;
   - it waits the configured interval before the next chunk.
5. At the end (or on error/Ctrl+C), the original clipboard contents are
   restored.

### Example

45,002-character text with `chunk_chars = 15000` and `interval_seconds = 1.0`:

```
chunk 1: 15000   → paste → wait 1s
chunk 2: 15000   → paste → wait 1s
chunk 3: 15000   → paste → wait 1s
chunk 4:     2   → paste → final hold → restore clipboard
```

Result: exactly the same 45,002 characters, with three 1s intervals.

### Special characters and chunk limits

Counting is done in **grapheme clusters** (visible Unicode characters, UAX #29),
not bytes. A chunk never exceeds `chunk_chars` graphemes and no grapheme is ever
split:

- `e` + combining accent counts as 1 character and is never separated;
- composed emojis (ZWJ sequences, skin-tone modifiers, flags) are atomic;
- the `CRLF` pair (`\r\n`) is atomic;
- when the next grapheme would not fit in the current chunk, it is pushed whole
  to the next chunk;
- nothing is normalized, trimmed, or inserted: `strings.Join(chunks, "")` is
  always identical to the original text, including spaces, tabs, and line
  breaks.

## Requirements

- Linux with Wayland (KDE, GNOME, etc.) or X11.
- **Clipboard:**
  - Wayland: `wl-clipboard` (`wl-copy` and `wl-paste`);
  - X11/XWayland: `xclip`.
- **Paste shortcut injection** — chosen automatically (`auto`):
  - `ydotool`: used if the `ydotoold` daemon is running;
  - `uinput`: native virtual keyboard via `/dev/uinput` (default when permitted;
    no daemon required);
  - `xdotool`: fallback for X11/XWayland.

### Permission for the `uinput` backend

webaiclip creates a temporary virtual keyboard in `/dev/uinput`, sends the
shortcut, and destroys the device afterward. The user needs write access to
`/dev/uinput`. This is usually solved with a udev rule and the `input` group:

```bash
# /etc/udev/rules.d/60-webaiclip-uinput.rules
KERNEL=="uinput", SUBSYSTEM=="misc", GROUP="input", MODE="0660", OPTIONS+="static_node=uinput"
```

```bash
sudo modprobe uinput
echo uinput | sudo tee /etc/modules-load.d/uinput.conf
sudo usermod -aG input "$USER"
# log out and back in
```

Some distributions already grant access via an ACL to the graphical session
user. If you prefer not to use `uinput`, enable `ydotoold`
(`systemctl --user enable --now ydotool.service`) or use `xdotool` on X11.

## Build and install

Requires Go 1.22+ (tested with Go 1.27).

```bash
make build       # builds bin/webaiclip
make test        # runs the tests
make install     # installs to ~/.local/bin/webaiclip (PREFIX=... to change)
```

Or manually:

```bash
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o bin/webaiclip ./cmd/webaiclip
```

### Setting up the global hotkey

The global hotkey is what **invokes webaiclip**. It is different from the
shortcut webaiclip injects into the window (`paste_shortcut`, default Ctrl+V).

- **KDE Plasma:** System Settings → Keyboard Shortcuts → Shortcuts → Add →
  Command Shortcut. Action: `/home/YOUR_USER/.local/bin/webaiclip` (or the path
  to `bin/webaiclip`). Pick a free combination; avoid `Meta+V`, which opens the
  Klipper clipboard history by default.
- **GNOME:** Settings → Keyboard → Keyboard Shortcuts → Custom Shortcuts → `+`.
  Command: `/home/YOUR_USER/.local/bin/webaiclip`.

When pressing the hotkey, keep focus on the window where the text should be
pasted. webaiclip waits `start_delay_ms` so you can release the global hotkey
keys before injecting the paste shortcut.

> **Important:** the global hotkey (which invokes webaiclip) and `paste_shortcut`
> (which webaiclip injects to paste) must be **different combinations**. If they
> match — for example, global hotkey `Ctrl+Alt+V` and
> `paste_shortcut = "ctrl+alt+v"` — the injected key re-triggers the global
> hotkey and webaiclip is invoked again in a loop. The target window also never
> receives the shortcut because the global hotkey captures it. For example, use
> `Ctrl+Alt+V` as the global hotkey and keep `paste_shortcut = "ctrl+v"`.
>
> webaiclip also holds a single-instance lock
> (`$XDG_RUNTIME_DIR/webaiclip.lock`): overlapping calls while a paste is in
> progress are ignored, preventing two runs from overwriting the clipboard at
> the same time. To diagnose an ignored call, run `webaiclip --verbose`.

> **Terminals:** Konsole, Alacritty, and most terminals use `Ctrl+Shift+V` to
> paste. In that case, set `paste_shortcut = "ctrl+shift+v"` in the config file.

## Configuration

Default file: `~/.config/webaiclip/config.toml` (honors `XDG_CONFIG_HOME`).
Use `webaiclip --init-config` to create it without overwriting an existing file.

```toml
# Maximum number of characters (graphemes) pasted per chunk.
chunk_chars = 15000

# Interval between chunks, in seconds (decimals accepted, e.g. 0.5).
# If lower than clipboard_settle_ms, clipboard_settle_ms prevails.
interval_seconds = 1.0

# Restore the original clipboard after pasting finishes.
restore_clipboard = true

# Shortcut injected into the focused window: "ctrl+v", "ctrl+shift+v", "shift+insert"...
# Accepted modifiers: ctrl, shift, alt, super (aliases: control, meta, win, logo, cmd).
# Never use the same shortcut configured as webaiclip's global hotkey.
paste_shortcut = "ctrl+v"

# "auto" | "uinput" | "ydotool" | "xdotool"
input_backend = "auto"

# Delays in milliseconds (usually no need to change):
start_delay_ms = 120        # wait for releasing the global hotkey keys
clipboard_settle_ms = 60    # wait after setting the clipboard and minimum gap between chunks
final_hold_ms = 300         # wait after the last paste before restoring the clipboard
uinput_settle_ms = 200      # wait for the environment to recognize the virtual keyboard
```

Validation rules: `chunk_chars >= 1`; `interval_seconds >= 0` and finite;
shortcut with at least one modifier and one supported primary key; unknown keys
in the TOML are reported as errors (to avoid silent typos).

Optional environment variables:

- `WEBAICLIP_CONFIG`: alternative path to the config file (must exist);
- `WEBAICLIP_CLIPBOARD_BACKEND`: `auto` (default), `wayland`, or `x11`.

## Command-line usage

```
webaiclip [options]

  -config file      use this configuration file
  -dry-run          show the paste plan without changing the clipboard or injecting keys
  -init-config      create the default configuration file and exit
  -verbose          show execution details on stderr
  -version          show the version
```

Examples:

```bash
# Inspect what would happen with the current clipboard text:
webaiclip --dry-run

# Diagnose a global hotkey that does not work:
webaiclip --verbose

# Test with another configuration:
webaiclip --config ./test.toml
```

Exit codes: `0` success (or empty clipboard, or a call ignored because a paste is
already in progress); `1` error; `2` usage error (invalid flags); `130`
interrupted by a signal (the clipboard is restored before exiting).

## Limitations and notes

- Only **plain text** is split into chunks. Content whose only textual type is
  rich text (for example, `text/html` only) or that is not valid UTF-8 is pasted
  normally, unchanged.
- If the clipboard offers both `text/plain` and `text/html` (copying from a web
  page, for example), webaiclip uses the plain text and pastes it as unformatted
  text — consistent with the goal of pasting real text.
- Clipboard history managers (such as Klipper) may record intermediate chunks;
  the original content is restored at the end.
- The target window must keep focus throughout the paste; do not switch windows
  between chunks.
- In fields that block programmatic pasting (some password fields), behavior
  depends on the application.
- webaiclip **does not validate** text already pasted into the target window: it
  sends each chunk once, in order, with no requeueing or retry if you delete or
  edit part of the text during execution.
- Only one instance pastes at a time: if the global hotkey repeats or triggers
  another run while a paste is in progress, the extra call is ignored (exit `0`)
  without touching the clipboard.
- The `uinput` backend creates a virtual keyboard device per run and removes it
  at the end.

## Project structure

```
cmd/webaiclip/         entry point and CLI
internal/config/       TOML loading/validation and XDG path
internal/chunker/      chunk splitting by grapheme clusters (uniseg)
internal/clipboard/    Wayland (wl-clipboard) and X11 (xclip) backends
internal/input/        shortcut injection: native uinput, ydotool, and xdotool
internal/instancelock/ single-instance flock lock
internal/paster/       orchestration: text detection, chunks, intervals, restore
```

Tests cover text splitting (including CRLF, combining graphemes, and emojis),
configuration, MIME type prioritization, keyboard backends, and the full paste
flow with fakes (including failures, cancellation, and clipboard restoration).

## License

MIT — see [LICENSE](LICENSE).
