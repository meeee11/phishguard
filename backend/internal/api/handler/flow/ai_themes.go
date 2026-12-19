package flow

import "strings"

type designSystemSpec struct {
	ID             string
	Label          string
	Tokens         string
	MacroLayout    string
	TypographyNote string
}

var designSystems = map[string]designSystemSpec{
	"corporate_portal": {
		ID:     "corporate_portal",
		Label:  "Asymmetric Split Enterprise Portal",
		Tokens: `:root { --bg: #f4f5f7; --panel: #162032; --panel-ink: #f8fafc; --panel-muted: #94a3b8; --surface: #ffffff; --ink: #111827; --ink-muted: #4b5563; --border: #d1d5db; --border-subtle: #e5e7eb; --accent: #1e40af; --accent-hover: #1e3a8a; --danger-bg: #fef2f2; --danger-border: #fecaca; --danger-ink: #991b1b; --radius: 6px; }`,
		MacroLayout: `MACRO-LAYOUT SKELETON (DO NOT collapse into a generic floating center card):
- Desktop (>= 840px): full-height asymmetric 2-column split (display: grid; grid-template-columns: minmax(280px, 38%) 1fr; min-height: 100vh).
  * Left column (.brand-rail): solid deep navy-slate var(--panel) with crisp organization title ({{.campaign.OrgName}}), understated system subtitle, thin horizontal rule, and 1–2 concise operational context lines at bottom. NO glowing blobs, NO gradients.
  * Right column (.workspace): clean white var(--surface) workspace holding a left-aligned content container (max-width: 420px) vertically centered with generous breathing room.
- Mobile (< 840px): stack cleanly into a compact top header bar + white form workspace.`,
		TypographyNote: "Crisp left-aligned enterprise hierarchy; 6px sharp corners; hairline borders; flat institutional button with zero box-shadow.",
	},
	"security_notice": {
		ID:     "security_notice",
		Label:  "Intranet OA & IT Security Bulletin",
		Tokens: `:root { --bg: #f1f3f5; --bar: #1f2937; --bar-ink: #f9fafb; --surface: #ffffff; --surface-muted: #f8f9fa; --ink: #111827; --ink-muted: #4b5563; --border: #d1d5db; --border-subtle: #e5e7eb; --accent: #0f4c81; --accent-hover: #0b3a63; --danger-bg: #fef2f2; --danger-border: #fecaca; --danger-ink: #991b1b; --radius: 4px; }`,
		MacroLayout: `MACRO-LAYOUT SKELETON (Real Intranet OA Document — NOT a SaaS marketing card):
- Full-width slim institutional top bar (height: 48px, solid var(--bar), showing {{.campaign.OrgName}} on the left and plain department/portal text on the right).
- Below the bar: an authentic intranet memo sheet (max-width: 680px, margin: 28px auto, solid 1px var(--border), sharp 4px corners, NO drop-shadow).
- Inside the sheet: formal bulletin header with a compact key-value metadata row (recipient {{.target.DisplayName}} / org {{.target.OrgPath}} separated by a clean 1px bottom border), followed by concise body or form fields and a crisp left-aligned (not bloated full-width unless mobile) primary action button.`,
		TypographyNote: "Formal, restrained institutional memo feel; tabular numbers; sharp 4px geometry; zero rounded pill badges.",
	},
	"verification_card": {
		ID:     "verification_card",
		Label:  "Classic Compact Intranet Verification",
		Tokens: `:root { --bg: #f3f4f6; --surface: #ffffff; --ink: #111827; --ink-muted: #52525b; --border: #d4d4d8; --border-subtle: #e4e4e7; --accent: #0f5257; --accent-hover: #0b3f43; --danger-bg: #fef2f2; --danger-border: #fecaca; --danger-ink: #991b1b; --radius: 8px; }`,
		MacroLayout: `MACRO-LAYOUT SKELETON (Restrained Compact Utility Box):
- Quiet warm-neutral paper background var(--bg) with centered vertical stack (max-width: 400px).
- Organization wordmark ({{.campaign.OrgName}} + 1 small 20px geometric SVG mark) sits OUTSIDE and above the box, left-aligned.
- Clean bordered box (background var(--surface), border 1px solid var(--border), radius 8px, minimal shadow 0 1px 2px rgba(0,0,0,.04), NO colored top stripe, NO eyebrow pill).
- Strictly focused on the task: concise title, 1-sentence instruction, clean stacked inputs, inline error slot, primary submit button. NOTHING extra appended beneath the submit button.`,
		TypographyNote: "Understated institutional teal accent; strict visual discipline; zero marketing chrome or decorative footers inside the card.",
	},
	"awareness_debrief": {
		ID:     "awareness_debrief",
		Label:  "Editorial Security Awareness Briefing",
		Tokens: `:root { --bg: #fafaf9; --surface: #ffffff; --ink: #1c1917; --ink-muted: #57534e; --border: #e7e5e4; --accent: #166534; --accent-soft: #f0fdf4; --danger-bg: #fef2f2; --danger-border: #fecaca; --danger-ink: #991b1b; --radius: 6px; }`,
		MacroLayout: `MACRO-LAYOUT SKELETON (Calm Editorial Briefing — NOT a 3-card SaaS grid):
- Warm off-white paper canvas var(--bg), single editorial reading column (max-width: 620px, padding: 48px 24px).
- Top horizontal accent rule (2px solid var(--accent), width 40px) + plain organization line ({{.campaign.OrgName}}), strong headline, calm 2-line explanation.
- Numbered takeaway list separated ONLY by crisp 1px horizontal hairlines: two-column row layout with tabular monospace numerals (01, 02, 03) on the left and crisp heading + 1-sentence explanation on the right. NO rounded icon boxes, NO bubbly cards.`,
		TypographyNote: "Calm, respectful editorial coaching tone; generous line-height (1.65); crisp hairline rules; high readability.",
	},
	"minimal_modern": {
		ID:     "minimal_modern",
		Label:  "Swiss Hairline Minimalist Workspace",
		Tokens: `:root { --bg: #ffffff; --surface: #ffffff; --surface-muted: #fafafa; --ink: #09090b; --ink-muted: #52525b; --border: #d4d4d8; --border-subtle: #e4e4e7; --accent: #18181b; --accent-hover: #27272a; --danger-bg: #fef2f2; --danger-border: #fecaca; --danger-ink: #991b1b; --radius: 4px; }`,
		MacroLayout: `MACRO-LAYOUT SKELETON (Swiss Print & Minimalist Grid):
- Pure white var(--bg) canvas with NO outer floating card shadow at all — use crisp 1px hairline top/bottom borders to define zones within a centered 480px reading column.
- Top hairline bar with monospace org/path micro-label ({{.campaign.OrgName}} / {{.page.Path}}) and plenty of negative space.
- High-contrast monochrome palette (near-black var(--accent) primary CTA, sharp 4px corners, razor-sharp borders, zero shadows, zero color bloat).`,
		TypographyNote: "Swiss typographic clarity; strong size contrast between headline (24px) and labels (12.5px); monochrome discipline.",
	},
}

func resolveDesignSystem(stylePreset, themePreset string) designSystemSpec {
	key := strings.TrimSpace(stylePreset)
	if key == "" || key == "auto" {
		switch strings.TrimSpace(themePreset) {
		case "policy_ack":
			key = "security_notice"
		case "multi_step_confirm":
			key = "verification_card"
		case "device_routing":
			key = "minimal_modern"
		default:
			key = "corporate_portal"
		}
	}
	if spec, ok := designSystems[key]; ok {
		return spec
	}
	return designSystems["corporate_portal"]
}

func formatDesignSystemDirective(spec designSystemSpec) string {
	return "DEALT DESIGN SYSTEM (" + spec.Label + " — follow this exact palette and macro-layout):\n" +
		"1. Required CSS tokens (declare in :root and use var(--...) everywhere — do NOT scatter raw hex overrides):\n" +
		"   " + spec.Tokens + "\n" +
		"2. " + spec.MacroLayout + "\n" +
		"3. Craft notes: " + spec.TypographyNote
}
