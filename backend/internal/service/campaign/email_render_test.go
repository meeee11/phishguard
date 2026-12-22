package campaign

import (
	"strings"
	"testing"

	domainsite "fishtool/internal/domain/site"
	"fishtool/internal/store"
)

func TestRenderEmailContentPixelInsertionAndContentIDDomain(t *testing.T) {
	target := trackingTarget{
		base:     "https://portal.example.com",
		prefixes: (domainsite.Config{}).EffectivePrefixes(),
	}
	camp := store.Campaign{Name: "Q4 Notice", OrgName: "Acme", TrackPixel: 1}
	qrFor := func(_, _ string) string { return "0123456789abcdef0123456789abcdef" }

	t.Run("full HTML document inserts pixel before closing body", func(t *testing.T) {
		for _, useReplace := range []bool{false, true} {
			tmpl := store.EmailTemplate{
				Subject:  "Hello {{.DisplayName}}",
				HTMLBody: `<!DOCTYPE html><html><head><meta charset="utf-8"></head><body><p>Hi {{.DisplayName}}</p>{{.QRCode}}</body></html>`,
			}
			ct := compileEmailTemplate(tmpl)
			p, err := renderEmailContent(camp, tmpl, ct, useReplace, "notice@acme.example", "u@acme.example", "Alice", target, "openraw123", "clickraw123", func(string) string { return "" }, qrFor)
			if err != nil {
				t.Fatalf("renderEmailContent(useReplace=%v): %v", useReplace, err)
			}
			pixelIdx := strings.Index(p.htmlBody, "https://portal.example.com/o/openraw123")
			bodyCloseIdx := strings.LastIndex(p.htmlBody, "</body>")
			htmlCloseIdx := strings.LastIndex(p.htmlBody, "</html>")
			if pixelIdx < 0 || bodyCloseIdx < 0 || htmlCloseIdx < 0 {
				t.Fatalf("missing expected tags in %q", p.htmlBody)
			}
			if !(pixelIdx < bodyCloseIdx && bodyCloseIdx < htmlCloseIdx) {
				t.Fatalf("pixel must be inserted before </body>, got: %s", p.htmlBody)
			}
			if len(p.inlineImages) != 1 {
				t.Fatalf("expected 1 inline QR image, got %d", len(p.inlineImages))
			}
			if cid := p.inlineImages[0].ContentID; !strings.HasSuffix(cid, "@acme.example") || strings.Contains(cid, "fishtool") {
				t.Fatalf("unexpected inline Content-ID: %q", cid)
			}
			if strings.Contains(p.htmlBody, "fishtool") {
				t.Fatalf("rendered HTML leaked project name: %s", p.htmlBody)
			}
		}
	})

	t.Run("uppercase closing body tag", func(t *testing.T) {
		tmpl := store.EmailTemplate{
			Subject:  "Sub",
			HTMLBody: "<HTML><BODY><p>Hi</p></BODY></HTML>\r\n",
		}
		ct := compileEmailTemplate(tmpl)
		p, err := renderEmailContent(camp, tmpl, ct, false, "", "u@acme.example", "Bob", target, "openupper", "clickupper", func(string) string { return "" }, qrFor)
		if err != nil {
			t.Fatalf("renderEmailContent: %v", err)
		}
		pixelIdx := strings.Index(p.htmlBody, "openupper")
		bodyCloseIdx := strings.LastIndex(p.htmlBody, "</BODY>")
		if pixelIdx < 0 || bodyCloseIdx < 0 || pixelIdx >= bodyCloseIdx {
			t.Fatalf("pixel not inserted before </BODY>: %s", p.htmlBody)
		}
	})

	t.Run("html tag without body tag inserts before closing html", func(t *testing.T) {
		tmpl := store.EmailTemplate{
			Subject:  "Sub",
			HTMLBody: "<html><p>Hi</p></html>",
		}
		ct := compileEmailTemplate(tmpl)
		p, err := renderEmailContent(camp, tmpl, ct, false, "", "u@acme.example", "Bob", target, "openhtml", "clickhtml", func(string) string { return "" }, qrFor)
		if err != nil {
			t.Fatalf("renderEmailContent: %v", err)
		}
		pixelIdx := strings.Index(p.htmlBody, "openhtml")
		htmlCloseIdx := strings.LastIndex(p.htmlBody, "</html>")
		if pixelIdx < 0 || htmlCloseIdx < 0 || pixelIdx >= htmlCloseIdx {
			t.Fatalf("pixel not inserted before </html>: %s", p.htmlBody)
		}
	})

	t.Run("fragment HTML appends pixel at end and fallback CID domain avoids project name", func(t *testing.T) {
		tmpl := store.EmailTemplate{
			Subject:  "Sub",
			HTMLBody: `<div><p>Fragment</p>{{.QRCode}}</div>`,
		}
		ct := compileEmailTemplate(tmpl)
		p, err := renderEmailContent(camp, tmpl, ct, false, "bad-from", "u@acme.example", "Bob", target, "openfrag", "clickfrag", func(string) string { return "" }, qrFor)
		if err != nil {
			t.Fatalf("renderEmailContent: %v", err)
		}
		if !strings.HasSuffix(p.htmlBody, `style="display:none" />`) {
			t.Fatalf("expected pixel appended to fragment, got: %s", p.htmlBody)
		}
		if len(p.inlineImages) != 1 || !strings.HasSuffix(p.inlineImages[0].ContentID, "@localhost.localdomain") {
			t.Fatalf("unexpected fallback Content-ID: %+v", p.inlineImages)
		}
	})

	t.Run("explicit TrackingPixel placeholder is not duplicated", func(t *testing.T) {
		tmpl := store.EmailTemplate{
			Subject:  "Sub",
			HTMLBody: `<html><body><div>{{.TrackingPixel}}</div><p>End</p></body></html>`,
		}
		ct := compileEmailTemplate(tmpl)
		p, err := renderEmailContent(camp, tmpl, ct, false, "a@acme.example", "u@acme.example", "Bob", target, "openexplicit", "clickexplicit", func(string) string { return "" }, qrFor)
		if err != nil {
			t.Fatalf("renderEmailContent: %v", err)
		}
		if got := strings.Count(p.htmlBody, "openexplicit"); got != 1 {
			t.Fatalf("expected exactly 1 tracking pixel, got %d in %s", got, p.htmlBody)
		}
	})
}
