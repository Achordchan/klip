package previewwin

import "github.com/egoist/mygo/ui"

// loadIcon starts at most one shell lookup per manager. It is called with mu
// held; slow network paths never block rendering or create unbounded workers.
func (mg *Manager) loadIcon(path string) {
	if path == "" || mg.IconOf == nil || mg.iconBusy {
		return
	}
	if _, ok := mg.icons[path]; ok {
		return
	}
	mg.iconBusy = true
	lookup := mg.IconOf
	go func() {
		icon := lookup(path)
		mg.runOnMain(func() {
			mg.mu.Lock()
			defer mg.mu.Unlock()
			mg.iconBusy = false
			if mg.shut {
				return
			}
			if len(mg.icons) >= 64 {
				mg.icons = nil
			}
			if mg.icons == nil {
				mg.icons = make(map[string]*ui.Bitmap)
			}
			if icon != nil {
				// None now is not none for ever: the next sync may bring it.
				mg.icons[path] = icon
			}
			if m := mg.model; m != nil {
				if current := mg.iconPath; current == path {
					if mg.win != nil {
						mg.win.Update(func() { m.SetIcon(icon) })
					}
				} else {
					mg.loadIcon(current)
				}
			}
		})
	}()
}
