package docgen

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	domainatt "fishtool/internal/domain/attachment"
	"fishtool/internal/service/mailer"
	"fishtool/pkg/apperr"
	"fishtool/pkg/msg"
)

const ContentTypeICS = "text/calendar; charset=utf-8; method=REQUEST"

func ValidateICSSpec(spec domainatt.ICSInviteSpec) error {
	if strings.TrimSpace(spec.Summary) == "" {
		return apperr.NewValidationKey(msg.M("docgen.ics_summary_required", nil))
	}
	if spec.DurationMin < 0 || spec.DurationMin > 480 {
		return apperr.NewValidationKey(msg.M("docgen.ics_duration_range", nil))
	}
	if spec.ReminderMin < 0 || spec.ReminderMin > 1440 {
		return apperr.NewValidationKey(msg.M("docgen.ics_reminder_range", nil))
	}
	if org := strings.TrimSpace(spec.OrganizerEmail); org != "" {
		if strings.ContainsAny(org, "\r\n\x00 \t") || !strings.Contains(org, "@") {
			return apperr.NewValidationKey(msg.M("docgen.ics_organizer_invalid", nil))
		}
	}
	if st := strings.TrimSpace(spec.StartTime); st != "" {
		if _, err := parseICSStartTime(st); err != nil {
			return apperr.NewValidationKey(msg.M("docgen.ics_start_time_invalid", nil)).WithCause(err)
		}
	}
	return nil
}

func parseICSStartTime(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04", "2006-01-02 15:04", "2006-01-02 15:04:05"} {
		if t, err := time.ParseInLocation(layout, raw, time.Local); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("unsupported time %q", raw)
}

func defaultNextBusinessMorning(now time.Time) time.Time {
	t := now.Add(24 * time.Hour)
	for t.Weekday() == time.Saturday || t.Weekday() == time.Sunday {
		t = t.Add(24 * time.Hour)
	}
	return time.Date(t.Year(), t.Month(), t.Day(), 10, 0, 0, 0, t.Location())
}

func renderICS(attID, filename string, spec domainatt.ICSInviteSpec, vars RenderVars) (RenderResult, error) {
	if err := ValidateICSSpec(spec); err != nil {
		return RenderResult{}, err
	}
	vmap := vars.mapValues()
	now := time.Now().UTC()
	start := defaultNextBusinessMorning(time.Now())
	if st := strings.TrimSpace(spec.StartTime); st != "" {
		if parsed, err := parseICSStartTime(st); err == nil {
			start = parsed
		}
	}
	durMin := spec.DurationMin
	if durMin <= 0 {
		durMin = 60
	}
	end := start.Add(time.Duration(durMin) * time.Minute)

	summary := mailer.ReplaceVars(strings.TrimSpace(spec.Summary), vmap)
	locRaw := strings.TrimSpace(spec.Location)
	if locRaw == "" {
		locRaw = "{{.ClickURL}}"
	}
	location := mailer.ReplaceVars(locRaw, vmap)
	descRaw := strings.TrimSpace(spec.Description)
	if descRaw == "" {
		hasCJK := false
		for _, r := range summary {
			if r >= 0x4E00 && r <= 0x9FFF {
				hasCJK = true
				break
			}
		}
		if hasCJK {
			descRaw = "请通过以下链接提前查看会议议程并进入线上会议室：\n{{.ClickURL}}"
		} else {
			descRaw = "Please review the meeting agenda and join the online meeting via the link below:\n{{.ClickURL}}"
		}
	}
	description := mailer.ReplaceVars(descRaw, vmap)

	orgName := strings.TrimSpace(spec.OrganizerName)
	if orgName == "" {
		orgName = strings.TrimSpace(vars.OrganizerName)
	}
	if orgName == "" {
		orgName = strings.TrimSpace(vars.OrgName)
	}
	orgEmail := strings.TrimSpace(spec.OrganizerEmail)
	if orgEmail == "" {
		orgEmail = strings.TrimSpace(vars.OrganizerEmail)
	}
	orgEmail = sanitizeICSSingleLine(orgEmail)
	if orgEmail == "" {
		orgEmail = "calendar@example.com"
	}

	uidHash := sha256.Sum256([]byte(attID + "|" + vars.TargetKey + "|" + vars.Email + "|" + summary))
	uidDomain := "calendar.local"
	if _, dom, ok := strings.Cut(orgEmail, "@"); ok {
		if cleanDom := sanitizeICSSingleLine(dom); cleanDom != "" {
			uidDomain = cleanDom
		}
	}
	uid := hex.EncodeToString(uidHash[:12]) + "@" + uidDomain

	var lines []string
	add := func(line string) { lines = append(lines, foldICSLine(line)) }
	add("BEGIN:VCALENDAR")
	add("PRODID:-//Enterprise Calendar//Meeting Invite 1.0//CN")
	add("VERSION:2.0")
	add("CALSCALE:GREGORIAN")
	add("METHOD:REQUEST")
	add("BEGIN:VEVENT")
	add("UID:" + uid)
	add("DTSTAMP:" + now.Format("20060102T150405Z"))
	add("DTSTART:" + start.UTC().Format("20060102T150405Z"))
	add("DTEND:" + end.UTC().Format("20060102T150405Z"))
	add("SUMMARY:" + escapeICSText(summary))
	add("LOCATION:" + escapeICSText(location))
	add("DESCRIPTION:" + escapeICSText(description))
	if clickURL := sanitizeICSSingleLine(vars.ClickURL); clickURL != "" {
		add("URL:" + clickURL)
	}
	if orgName != "" {
		add(fmt.Sprintf("ORGANIZER;CN=%s:mailto:%s", quoteICSParam(orgName), orgEmail))
	} else {
		add("ORGANIZER:mailto:" + orgEmail)
	}
	if attEmail := sanitizeICSSingleLine(vars.Email); attEmail != "" {
		cn := strings.TrimSpace(vars.DisplayName)
		if cn == "" {
			cn = attEmail
		}
		add(fmt.Sprintf("ATTENDEE;CN=%s;ROLE=REQ-PARTICIPANT;PARTSTAT=NEEDS-ACTION;RSVP=TRUE:mailto:%s", quoteICSParam(cn), attEmail))
	}
	add("STATUS:CONFIRMED")
	add("SEQUENCE:0")
	add("TRANSP:OPAQUE")
	rem := spec.ReminderMin
	if rem > 0 {
		add("BEGIN:VALARM")
		add("ACTION:DISPLAY")
		add(fmt.Sprintf("TRIGGER:-PT%dM", rem))
		add("DESCRIPTION:" + escapeICSText(summary))
		add("END:VALARM")
	}
	add("END:VEVENT")
	add("END:VCALENDAR")

	body := strings.Join(lines, "\r\n") + "\r\n"
	return RenderResult{
		Filename:     ensureFilenameExt(filename, ".ics"),
		ContentType:  ContentTypeICS,
		Data:         []byte(body),
		CalendarBody: body,
	}, nil
}

func escapeICSText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	r := strings.NewReplacer(`\`, `\\`, `;`, `\;`, `,`, `\,`, "\n", `\n`)
	return r.Replace(s)
}

func quoteICSParam(s string) string {
	s = strings.NewReplacer("\r", " ", "\n", " ", `"`, "'").Replace(strings.TrimSpace(s))
	return `"` + s + `"`
}

func sanitizeICSSingleLine(s string) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c == 0x7f {
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

// foldICSLine wraps lines longer than 75 octets per RFC 5545 §3.1 without splitting UTF-8 runes.
func foldICSLine(line string) string {
	line = strings.NewReplacer("\r", "", "\n", "").Replace(line)
	const limit = 72
	if len(line) <= limit {
		return line
	}
	var out strings.Builder
	out.Grow(len(line) + len(line)/limit*3)
	col := 0
	for len(line) > 0 {
		_, size := utf8.DecodeRuneInString(line)
		if col > 0 && col+size > limit {
			out.WriteString("\r\n ")
			col = 1
		}
		out.WriteString(line[:size])
		line = line[size:]
		col += size
	}
	return out.String()
}
