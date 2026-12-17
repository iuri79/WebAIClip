package input

import (
	"fmt"
	"strings"
)

// Linux input-event-codes (linux/input-event-codes.h).
const (
	keyA         = 30
	keyC         = 46
	keyV         = 47
	keyLeftCtrl  = 29
	keyLeftShift = 42
	keyLeftAlt   = 56
	keyInsert    = 110
	keyLeftMeta  = 125
	keyX         = 45
)

type keyDef struct {
	canonical string
	code      uint16
	xdotool   string
	modifier  bool
}

var modifierAliases = map[string]keyDef{
	"ctrl":    {canonical: "ctrl", code: keyLeftCtrl, modifier: true},
	"control": {canonical: "ctrl", code: keyLeftCtrl, modifier: true},
	"shift":   {canonical: "shift", code: keyLeftShift, modifier: true},
	"alt":     {canonical: "alt", code: keyLeftAlt, modifier: true},
	"super":   {canonical: "super", code: keyLeftMeta, xdotool: "super", modifier: true},
	"meta":    {canonical: "super", code: keyLeftMeta, xdotool: "super", modifier: true},
	"win":     {canonical: "super", code: keyLeftMeta, xdotool: "super", modifier: true},
	"logo":    {canonical: "super", code: keyLeftMeta, xdotool: "super", modifier: true},
	"cmd":     {canonical: "super", code: keyLeftMeta, xdotool: "super", modifier: true},
}

var primaryKeys = map[string]keyDef{
	"v":      {canonical: "v", code: keyV, xdotool: "v"},
	"insert": {canonical: "insert", code: keyInsert, xdotool: "Insert"},
	"c":      {canonical: "c", code: keyC, xdotool: "c"},
	"x":      {canonical: "x", code: keyX, xdotool: "x"},
	"a":      {canonical: "a", code: keyA, xdotool: "a"},
}

// Shortcut is a validated keyboard shortcut.
type Shortcut struct {
	// Keys are the key codes in press order (modifiers first, primary key
	// last). Release is performed in reverse order.
	Keys []uint16
	// Xdotool is the textual representation accepted by "xdotool key".
	Xdotool string
}

// ParseShortcut parses shortcuts such as "ctrl+v", "ctrl+shift+v", or
// "shift+insert". At least one modifier is required.
func ParseShortcut(spec string) (Shortcut, error) {
	raw := strings.TrimSpace(spec)
	if raw == "" {
		return Shortcut{}, fmt.Errorf("empty paste shortcut")
	}
	parts := strings.Split(raw, "+")
	var (
		mods     []keyDef
		seenMods = map[string]bool{}
		primary  *keyDef
		xdotool  []string
	)
	for _, part := range parts {
		token := strings.ToLower(strings.TrimSpace(part))
		if token == "" {
			return Shortcut{}, fmt.Errorf("invalid shortcut %q: empty component", spec)
		}
		if mod, ok := modifierAliases[token]; ok {
			if primary != nil {
				return Shortcut{}, fmt.Errorf("invalid shortcut %q: modifier %q after primary key", spec, token)
			}
			if seenMods[mod.canonical] {
				return Shortcut{}, fmt.Errorf("invalid shortcut %q: duplicate modifier %q", spec, token)
			}
			seenMods[mod.canonical] = true
			mods = append(mods, mod)
			xdotool = append(xdotool, mod.xdotoolOrDefault())
			continue
		}
		if key, ok := primaryKeys[token]; ok {
			if primary != nil {
				return Shortcut{}, fmt.Errorf("invalid shortcut %q: more than one primary key", spec)
			}
			k := key
			primary = &k
			xdotool = append(xdotool, k.xdotool)
			continue
		}
		return Shortcut{}, fmt.Errorf("invalid shortcut %q: unknown key %q (supported: ctrl, shift, alt, super and v, insert, c, x, a)", spec, token)
	}
	if primary == nil {
		return Shortcut{}, fmt.Errorf("invalid shortcut %q: missing primary key (e.g. v or insert)", spec)
	}
	if len(mods) == 0 {
		return Shortcut{}, fmt.Errorf("invalid shortcut %q: include at least one modifier (e.g. ctrl+v)", spec)
	}
	keys := make([]uint16, 0, len(mods)+1)
	for _, m := range mods {
		keys = append(keys, m.code)
	}
	keys = append(keys, primary.code)
	return Shortcut{Keys: keys, Xdotool: strings.Join(xdotool, "+")}, nil
}

func (k keyDef) xdotoolOrDefault() string {
	if k.xdotool != "" {
		return k.xdotool
	}
	return k.canonical
}
