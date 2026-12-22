package previewwin

import (
	"strings"

	"klip/internal/model"
)

// Here is what the window knows of the computer it is on, to tell the items
// of others from its own.
type Here struct {
	Device, OS string
	// Synced says that a cloud account is signed in: without one all items
	// are of this computer, and there is nothing to tell.
	Synced bool
}

var osNames = map[string]string{"windows": "Windows", "darwin": "Mac", "linux": "Linux"}

// deviceName is the longest name of a computer that is shown.
const deviceName = 40

// DeviceLabel says which computer an item was copied on: "本机", or the
// system and the name of the other one. An item of an older version does not
// say; the path of its program still tells the system. "" when nothing is
// known, or nothing is worth saying.
func DeviceLabel(it model.Item, here Here) string {
	system, name := it.SourceOS, strings.Join(strings.Fields(it.SourceDevice), " ")
	if system == here.OS && name != "" && strings.EqualFold(name, strings.Join(strings.Fields(here.Device), " ")) {
		if here.Synced {
			return "本机"
		}
		return ""
	}
	if r := []rune(name); len(r) > deviceName {
		name = string(r[:deviceName]) + "…"
	}
	if system == "" {
		system = systemOf(model.Str(it.SourceAppPath))
		if system == here.OS && !here.Synced {
			return ""
		}
	}
	label := osNames[system]
	switch {
	case label == "":
		return name
	case name == "":
		return label
	}
	return label + " · " + name
}

// systemOf tells the system from the path of a program.
func systemOf(app string) string {
	app = strings.TrimSpace(app)
	switch {
	case len(app) > 2 && app[1] == ':' && (app[2] == '\\' || app[2] == '/'), strings.HasPrefix(app, `\\`):
		return "windows"
	case strings.HasPrefix(app, "/") && strings.HasSuffix(strings.TrimRight(app, "/"), ".app"):
		return "darwin"
	}
	return ""
}
