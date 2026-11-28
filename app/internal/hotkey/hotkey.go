// Package hotkey is the global shortcut that opens the panel: the default
// of each system, how a combination pressed in the preferences becomes an
// accelerator, which combinations are refused, and how one is shown.
package hotkey

import (
	"errors"
	"strings"

	"github.com/egoist/mygo/ui"
)

// Defaults are the shortcuts of a system, tried in turn: the second only
// when the first is taken. Elsewhere the first is the one of the C# client,
// Ctrl+Alt+2. On macOS "Ctrl" is the Control key and "Alt" is Option, so the
// same string would be Control+Option+2; the Mac one is Command+Control+2.
func Defaults(goos string) []string {
	if goos == "darwin" {
		return []string{"Cmd+Ctrl+2", "Cmd+Alt+Shift+2"}
	}
	return []string{"Ctrl+Alt+2", "Ctrl+Alt+Shift+2"}
}

// combo is an accelerator taken apart.
type combo struct {
	cmd, ctrl, alt, shift bool
	key                   string
}

// keyNames are the keys a shortcut may end with, by the name accelerators
// give them: the keys every backend registers.
var keyNames = func() map[ui.Key]string {
	m := map[ui.Key]string{
		ui.KeySpace: "Space", ui.KeyLeft: "Left", ui.KeyRight: "Right", ui.KeyUp: "Up", ui.KeyDown: "Down",
		ui.KeyMinus: "-", ui.KeyEqual: "=", ui.KeyComma: ",", ui.KeyPeriod: ".", ui.KeySlash: "/",
		ui.KeySemicolon: ";", ui.KeyQuote: "'", ui.KeyBracketLeft: "[", ui.KeyBracketRight: "]",
		ui.KeyBackslash: "\\", ui.KeyBackquote: "`",
	}
	for i := 0; i < 26; i++ {
		m[ui.KeyA+ui.Key(i)] = string(rune('A' + i))
	}
	for i := 0; i < 10; i++ {
		m[ui.Key0+ui.Key(i)] = string(rune('0' + i))
	}
	fs := []ui.Key{ui.KeyF1, ui.KeyF2, ui.KeyF3, ui.KeyF4, ui.KeyF5, ui.KeyF6, ui.KeyF7, ui.KeyF8, ui.KeyF9, ui.KeyF10, ui.KeyF11, ui.KeyF12}
	for i, k := range fs {
		m[k] = "F" + itoa(i+1)
	}
	return m
}()

func itoa(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return string(rune('0'+n/10)) + string(rune('0'+n%10))
}

func isFKey(key string) bool { return len(key) >= 2 && key[0] == 'F' && key[1] >= '0' && key[1] <= '9' }

// String is the accelerator, modifiers in a fixed order.
func (c combo) String() string {
	var parts []string
	if c.cmd {
		parts = append(parts, "Cmd")
	}
	if c.ctrl {
		parts = append(parts, "Ctrl")
	}
	if c.alt {
		parts = append(parts, "Alt")
	}
	if c.shift {
		parts = append(parts, "Shift")
	}
	return strings.Join(append(parts, c.key), "+")
}

// parse takes an accelerator apart; ok is false for one this package does
// not make.
func parse(acc, goos string) (combo, bool) {
	var c combo
	parts := strings.Split(strings.TrimSpace(acc), "+")
	if len(parts) < 2 {
		return c, false
	}
	for _, p := range parts[:len(parts)-1] {
		switch strings.ToLower(strings.TrimSpace(p)) {
		case "cmd", "command", "super", "meta", "win":
			c.cmd = true
		case "ctrl", "control":
			c.ctrl = true
		case "cmdorctrl", "commandorcontrol":
			if goos == "darwin" {
				c.cmd = true
			} else {
				c.ctrl = true
			}
		case "alt", "option":
			c.alt = true
		case "shift":
			c.shift = true
		default:
			return c, false
		}
	}
	key := strings.TrimSpace(parts[len(parts)-1])
	for _, name := range keyNames {
		if strings.EqualFold(name, key) {
			c.key = name
			return c, true
		}
	}
	return c, false
}

// Same says whether two accelerators are the same keys.
func Same(a, b, goos string) bool {
	ca, oka := parse(a, goos)
	cb, okb := parse(b, goos)
	if !oka || !okb {
		return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
	}
	return ca == cb
}

// Errors of FromKey, said to the user.
var (
	ErrKey      = errors.New("这个键不能用作快捷键，请换一个字母、数字或 F1–F12")
	ErrOneMod   = errors.New("请再加一个修饰键：只按一个容易和常用快捷键冲突（F1–F12 除外）")
	errNoModMac = errors.New("请按住 ⌘、⌃ 或 ⌥ 中的至少一个，再按一个键")
	errNoModWin = errors.New("请按住 Ctrl、Alt 或 Win 中的至少一个，再按一个键")
)

// IsModifierOnly says whether a key down is a modifier on its own, which a
// recorder waits past.
func IsModifierOnly(key ui.Key) bool { return key == ui.KeyUnknown }

// FromKey makes the accelerator of a key pressed with mods. It needs one
// modifier besides Shift, and two modifiers unless the key is F1–F12: a
// single modifier with a letter is Copy, Paste or Undo of some program.
func FromKey(mods ui.Modifiers, key ui.Key, goos string) (string, error) {
	name, ok := keyNames[key]
	if !ok {
		return "", ErrKey
	}
	c := combo{cmd: mods&ui.Super != 0, ctrl: mods&ui.Ctrl != 0, alt: mods&ui.Alt != 0, shift: mods&ui.Shift != 0, key: name}
	n := 0
	for _, on := range []bool{c.cmd, c.ctrl, c.alt} {
		if on {
			n++
		}
	}
	if n == 0 {
		if goos == "darwin" {
			return "", errNoModMac
		}
		return "", errNoModWin
	}
	if n == 1 && !c.shift && !isFKey(name) {
		return "", ErrOneMod
	}
	return c.String(), nil
}

// Display is the shortcut as the system writes it: ⌃⌥⇧⌘2 on a Mac,
// Ctrl+Alt+2 elsewhere.
func Display(acc, goos string) string {
	c, ok := parse(acc, goos)
	if !ok {
		return acc
	}
	key := c.key
	if goos == "darwin" {
		switch key {
		case "Left":
			key = "←"
		case "Right":
			key = "→"
		case "Up":
			key = "↑"
		case "Down":
			key = "↓"
		}
		s := ""
		if c.ctrl {
			s += "⌃"
		}
		if c.alt {
			s += "⌥"
		}
		if c.shift {
			s += "⇧"
		}
		if c.cmd {
			s += "⌘"
		}
		return s + key
	}
	var parts []string
	if c.ctrl {
		parts = append(parts, "Ctrl")
	}
	if c.alt {
		parts = append(parts, "Alt")
	}
	if c.shift {
		parts = append(parts, "Shift")
	}
	if c.cmd {
		parts = append(parts, "Win")
	}
	return strings.Join(append(parts, key), "+")
}
