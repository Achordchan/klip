// Package aboutwin is the window about the author, which the "About" chip of
// the main window opens (AuthorInfoWindow).
package aboutwin

import (
	_ "embed"
	"fmt"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"klip/internal/look"
)

// Addresses the window opens (AuthorInfoWindow).
const (
	Email      = "achordchan@gmail.com"
	ProjectURL = "https://github.com/Achordchan/klip"
	PrivacyURL = "https://github.com/Achordchan/klip/blob/main/docs/privacy.md"
	LicenseURL = "https://github.com/Achordchan/klip/blob/main/LICENSE"
	SponsorURL = "https://github.com/Achordchan/klip/blob/main/docs/sponsor.md"
)

// Size of the window.
const Width, Height = 484, 276

// Model is the content of the window.
type Model struct {
	// Version is shown in the chip beside the title, as "v1.0.11".
	Version string
	// Open opens an address with the default program.
	Open func(url string)
	// Close closes the window.
	Close func()

	mu     sync.Mutex
	avatar *ui.Bitmap
	loaded bool
}

//go:embed assets/author.jpg
var authorImage []byte

// LoadAvatar decodes the bundled author image once without network access.
func (m *Model) LoadAvatar() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.loaded {
		return
	}
	m.avatar, _ = ui.DecodeBitmap(authorImage)
	m.loaded = true
}

func (m *Model) open(url string) {
	if m.Open != nil {
		m.Open(url)
	}
}

// The window has its own names for the colours of the palette (the
// AuthorWindowBackground family of AuthorInfoWindow.axaml).
var (
	col        = look.Colors
	accent     = col.Blue
	accentSoft = col.Hover
	iconColor  = col.Muted
)

// ---- icons: the paths of the .NET window, in the colour of the text

var (
	iconMu    sync.Mutex
	iconCache = map[string]*ui.SVG{}
)

// icon is a stroked path of the .NET window; ui.Icon paints it in the colour
// of the text, so one SVG serves both themes.
func icon(path string, width float64) *ui.SVG {
	key := fmt.Sprint(path, width)
	iconMu.Lock()
	defer iconMu.Unlock()
	if s, ok := iconCache[key]; ok {
		return s
	}
	s := ui.MustParseSVG([]byte(fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24">`+
		`<path d="%s" fill="none" stroke="#000" stroke-width="%g" stroke-linecap="round" stroke-linejoin="round"/></svg>`, path, width)))
	iconCache[key] = s
	return s
}

const (
	pathMail   = "M 3 6.5 C 3 5.7 3.7 5 4.5 5 L 19.5 5 C 20.3 5 21 5.7 21 6.5 L 21 17.5 C 21 18.3 20.3 19 19.5 19 L 4.5 19 C 3.7 19 3 18.3 3 17.5 Z M 4 7 L 12 13 L 20 7"
	pathPhone  = "M 7.2 4.5 C 6.8 3.5 5.8 3 4.8 3.3 L 3.6 3.7 C 2.8 4 2.4 4.8 2.5 5.6 C 3.3 12.5 8.7 18 15.6 21.1 C 16.4 21.5 17.3 21.3 17.9 20.7 L 18.8 19.8 C 19.6 19 19.6 17.8 18.8 17 L 16.9 15.1 C 16.3 14.5 15.3 14.4 14.6 14.9 L 13.5 15.6 C 11.5 14.4 9.8 12.7 8.6 10.7 L 9.3 9.6 C 9.8 8.9 9.7 7.9 9.1 7.3 Z"
	pathPerson = "M 12 13 C 14.2 13 16 11.2 16 9 C 16 6.8 14.2 5 12 5 C 9.8 5 8 6.8 8 9 C 8 11.2 9.8 13 12 13 Z M 5 21 C 5.8 17.5 8.4 15.5 12 15.5 C 15.6 15.5 18.2 17.5 19 21"
	pathGlobe  = "M 12 21 C 17 21 21 17 21 12 C 21 7 17 3 12 3 C 7 3 3 7 3 12 C 3 17 7 21 12 21 Z M 3.5 12 L 20.5 12 M 12 3 C 9.6 5.5 8.5 8.5 8.5 12 C 8.5 15.5 9.6 18.5 12 21 M 12 3 C 14.4 5.5 15.5 8.5 15.5 12 C 15.5 15.5 14.4 18.5 12 21"
	pathShield = "M 12 3 L 20 6 L 20 11 C 20 15.6 17.2 19.2 12 21 C 6.8 19.2 4 15.6 4 11 L 4 6 Z M 9 12 L 11.2 14.2 L 15.5 9.7"
	pathCode   = "M 9 6 L 4 12 L 9 18 M 15 6 L 20 12 L 15 18 M 13.2 5 L 10.8 19"
	pathHeart  = "M 12 20 C 8 16.5 4.5 13.6 4.5 9.4 C 4.5 6.8 6.4 5 8.7 5 C 10 5 11.2 5.7 12 6.8 C 12.8 5.7 14 5 15.3 5 C 17.6 5 19.5 6.8 19.5 9.4 C 19.5 13.6 16 16.5 12 20 Z"
	pathClose  = "M 3 3 L 21 21 M 21 3 L 3 21"
)

var (
	frame = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Padding(look.WindowPadding), s.Gap(12),
		s.Background(col.Background), s.BorderWidth(1), s.BorderColor(col.Border), s.Radius(12), s.Overflow(s.Clip))
	card = s.Of(s.Background(col.Panel), s.BorderWidth(1), s.BorderColor(col.Border), s.Radius(look.CardRadius))

	titleBar = s.Of(s.Direction(s.Horizontal), s.Width(s.Fill), s.Height(32), s.Gap(12), s.Align(s.Center))
	title    = s.Of(s.FontSize(look.FontTitle), s.FontWeight(s.Semibold), s.TextColor(col.Text), s.Grow(1))
	version  = s.Of(s.Height(28), s.MinWidth(70), s.Padding(0, 14), s.Align(s.Center), s.Justify(s.Center),
		s.Background(col.Control), s.BorderWidth(1), s.BorderColor(col.Border), s.Radius(10))
	caption   = s.Of(s.FontSize(look.FontCaption), s.TextColor(col.Muted))
	closeBtn  = s.Of(s.Width(28), s.Height(28), s.Radius(8), s.Hover(s.Background(col.Hover)))
	closeIcon = s.Of(s.Width(14), s.Height(14), s.TextColor(col.Muted))

	people   = s.Of(s.Direction(s.Horizontal), s.Width(s.Fill), s.Height(148), s.Gap(14))
	author   = s.Of(card, s.Width(136), s.Height(s.Fill), s.Padding(14), s.Gap(8), s.Align(s.Center), s.Justify(s.Center))
	portrait = s.Of(s.Width(64), s.Height(64), s.Radius(12), s.Overflow(s.Clip), s.BorderWidth(1), s.BorderColor(col.Border),
		s.Align(s.Center), s.Justify(s.Center),
		ui.GradientFill(ui.LinearGradient{From: s.Hex("#383838"), To: s.Hex("#161616"), Angle: 135}))
	initials = s.Of(s.FontSize(22), s.FontWeight(s.Semibold), s.TextColor(accent))
	names    = s.Of(s.Gap(2), s.Align(s.Center))
	body     = s.Of(s.FontSize(look.FontBody), s.TextColor(col.Text))
	small    = s.Of(s.FontSize(12), s.TextColor(col.Muted))
	contact  = s.Of(card, s.Grow(1), s.Height(s.Fill), s.Padding(14, 16), s.Gap(3))
	heading  = s.Of(s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(col.Muted))
	line     = s.Of(s.Width(s.Fill), s.Height(1), s.Background(col.Divider))
	entry    = s.Of(s.Direction(s.Horizontal), s.Width(s.Fill), s.Height(30), s.Gap(12), s.Align(s.Center))
	mailBtn  = s.Of(entry, s.Justify(s.Start), s.Radius(8), s.Hover(s.Background(accentSoft)))
	icon20   = s.Of(s.Width(20), s.Height(20), s.TextColor(iconColor))
	icon18   = s.Of(s.Width(18), s.Height(18), s.TextColor(iconColor))
	icon16   = s.Of(s.Width(16), s.Height(16), s.TextColor(iconColor))

	links   = s.Of(s.Direction(s.Horizontal), s.Width(s.Fill), s.Height(40), s.Gap(10))
	linkBtn = s.Of(s.Grow(1), s.Height(s.Fill), s.Padding(0, 9), s.Gap(6), s.Align(s.Center), s.Radius(look.CardRadius),
		s.BorderWidth(1), s.BorderColor(col.Border), s.Background(col.Control),
		s.Hover(s.Background(col.Hover)), s.Pressed(s.Background(col.Pressed)))
)

// View is the window's content. Nothing in it changes while the window is
// open but the theme, which its colours follow.
func (m *Model) View() {
	look.Apply(false)
	ui.Current().Root().Style(s.Background(look.Backdrop(col.Background)))
	m.LoadAvatar()
	m.mu.Lock()
	avatar := m.avatar
	m.mu.Unlock()

	ui.Column().Style(frame).Children(func() {
		ui.Row().Style(titleBar).Children(func() {
			ui.Text("关于 Klip").Style(title)
			ui.Row().Style(version).Children(func() {
				ui.Text(m.Version).Style(caption)
			})
			ui.ButtonBase().Label("关闭").OnClick(func() {
				if m.Close != nil {
					m.Close()
				}
			}).Style(closeBtn).Children(func() {
				ui.Icon(icon(pathClose, 2.2)).Style(closeIcon)
			})
		})

		// the author, and how to reach them
		ui.Row().Style(people).Children(func() {
			ui.Column().Style(author).Children(func() {
				ui.Row().Style(portrait).Children(func() {
					if avatar != nil {
						ui.Image(avatar).Fit(ui.Cover).Style(s.Width(64), s.Height(64))
					} else {
						ui.Text("A+").Style(initials)
					}
				})
				ui.Column().Style(names).Children(func() {
					ui.Text("Achord Chan").Style(body)
					ui.Text("Klip 作者").Style(small)
				})
			})
			ui.Column().Style(contact).Children(func() {
				ui.Row().Style(s.Height(20), s.Align(s.Center)).Children(func() {
					ui.Text("联系信息").Style(heading)
				})
				ui.Box().Style(s.Width(s.Fill), s.Height(1))
				ui.ButtonBase().Label(Email).OnClick(func() { m.open("mailto:" + Email) }).Style(mailBtn).Children(func() {
					ui.Icon(icon(pathMail, 1.8)).Style(icon20)
					ui.Text(Email).Style(body)
				})
				ui.Box().Style(line)
				ui.Row().Style(entry).Children(func() {
					ui.Icon(icon(pathPhone, 1.8)).Style(icon20)
					ui.Text("131 6023 5855").Style(body)
				})
				ui.Box().Style(line)
				ui.Row().Style(entry, s.Height(22)).Children(func() {
					ui.Icon(icon(pathPerson, 1.8)).Style(icon18)
					ui.Text("Independent Builder").Style(caption)
				})
			})
		})

		ui.Row().Style(links).Children(func() {
			for _, l := range []struct{ label, path, url string }{
				{"项目主页", pathGlobe, ProjectURL},
				{"隐私条款", pathShield, PrivacyURL},
				{"开源许可", pathCode, LicenseURL},
				{"赞助作者", pathHeart, SponsorURL},
			} {
				ui.ButtonBase().Label(l.label).OnClick(func() { m.open(l.url) }).Style(linkBtn).Children(func() {
					ui.Icon(icon(l.path, 1.8)).Style(icon16)
					ui.Text(l.label).Style(body, s.SingleLine(true))
				})
			}
		})
	})
}
