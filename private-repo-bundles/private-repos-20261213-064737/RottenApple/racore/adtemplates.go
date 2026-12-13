package racore

import (
	"fmt"
	"strings"
)

// The ad templates page (SPEC §15.5): downloadable, Rotten-Apple-styled SVG guides with the safe
// areas drawn in. SVG is only ever served as a download with a sandboxing Content-Security-Policy
// (see api_commerce.go); it is never an accepted ad format.

// AdTemplate describes one downloadable template.
type AdTemplate struct {
	Name        string `json:"name"`
	Title       string `json:"title"`
	Placement   string `json:"placement"`
	W           int    `json:"w"`
	H           int    `json:"h"`
	Description string `json:"description"`
	File        string `json:"file"`
}

var adTemplates = []AdTemplate{
	{"side-card", "Side card", PlaceSide, 1200, 900, "4:3 image for the store sidebar. Keep text and logos inside the dashed safe area.", "rotten-apple-side-card.svg"},
	{"side-square", "Side card (square)", PlaceSide, 1200, 1200, "1:1 image for the store sidebar.", "rotten-apple-side-square.svg"},
	{"top-bar", "Top bar", PlaceTop, 1200, 300, "Wide strip under the title area. The left 25% may be cropped on small windows.", "rotten-apple-top-bar.svg"},
}

// AdTemplates lists the templates.
func AdTemplates() []AdTemplate { return append([]AdTemplate(nil), adTemplates...) }

// AdPolicyText is the short do/don't list shown beside the templates.
const AdPolicyText = `DO
- Show what you are advertising, clearly and honestly.
- Keep the important part inside the dashed safe area.
- Use an https:// link to a store listing or your own website.
- Use a video of 30 seconds or less, at least 720p.

DON'T
- No malware, deceptive downloads, or links that go straight to an installer.
- No realistic gore or violence, and nothing involving minors and adult content.
- No imitation of system dialogs, the store's interface or another brand.
- No flashing faster than 3 times a second.
- No misleading health or money claims.
`

// AdTemplateSVG renders a template by name.
func AdTemplateSVG(name string) (string, bool) {
	for _, t := range adTemplates {
		if t.Name != name {
			continue
		}
		sx, sy := t.W/10, t.H/10
		var b strings.Builder
		fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d">`, t.W, t.H, t.W, t.H)
		b.WriteString(`<defs><linearGradient id="g" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="#15101C"/><stop offset="1" stop-color="#2A1E18"/></linearGradient></defs>`)
		fmt.Fprintf(&b, `<rect width="%d" height="%d" fill="url(#g)"/>`, t.W, t.H)
		fmt.Fprintf(&b, `<rect x="2" y="2" width="%d" height="%d" fill="none" stroke="#8B3DFF" stroke-width="4"/>`, t.W-4, t.H-4)
		fmt.Fprintf(&b, `<rect x="%d" y="%d" width="%d" height="%d" fill="none" stroke="#D7263D" stroke-width="3" stroke-dasharray="14 10"/>`, sx, sy, t.W-2*sx, t.H-2*sy)
		fs := t.H / 12
		if fs < 22 {
			fs = 22
		}
		fmt.Fprintf(&b, `<text x="%d" y="%d" font-family="Helvetica, Arial, sans-serif" font-size="%d" fill="#F2EAF7">%s</text>`, sx+20, sy+fs+10, fs, t.Title)
		fmt.Fprintf(&b, `<text x="%d" y="%d" font-family="Helvetica, Arial, sans-serif" font-size="%d" fill="#A394B3">%d x %d px - dashed line = safe area</text>`, sx+20, sy+2*fs+30, fs*2/3, t.W, t.H)
		b.WriteString(`</svg>`)
		return b.String(), true
	}
	return "", false
}
