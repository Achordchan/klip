package model

import "encoding/json"

// GlobalShortcut is the shortcut the user chose to open the panel, as an
// accelerator ("Cmd+Ctrl+2"); "" is the default of the system. It is kept
// in Extra, as StoreImagesAsWebP is, and is not among the settings a
// snapshot carries: the keys of a Mac are not those of a PC.
func (s Settings) GlobalShortcut() string {
	var v string
	raw, ok := s.Extra["GlobalShortcut"]
	if !ok || json.Unmarshal(raw, &v) != nil {
		return ""
	}
	return v
}

// SetGlobalShortcut stores the shortcut; "" goes back to the default.
func (s *Settings) SetGlobalShortcut(acc string) {
	extra := make(map[string]json.RawMessage, len(s.Extra)+1)
	for k, v := range s.Extra {
		extra[k] = v
	}
	if acc == "" {
		delete(extra, "GlobalShortcut")
	} else {
		extra["GlobalShortcut"], _ = json.Marshal(acc)
	}
	s.Extra = extra
}
