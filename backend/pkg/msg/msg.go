package msg

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

type Key string
type Params map[string]any
type Message struct {
	Key    Key
	Params Params
	Text   string
}
type Template struct {
	Raw   string
	Names []string
}

func M(key Key, params Params) Message { return Message{Key: key, Params: params} }
func TextOf(text string) Message       { return Message{Text: text} }
func (k Key) Valid() bool              { return k != "" }

func (m Message) Validate() error {
	if m.Key.Valid() && m.Text != "" {
		return fmt.Errorf("msg: Message has both Key %q and Text", m.Key)
	}
	if !m.Key.Valid() && m.Text == "" {
		return fmt.Errorf("msg: Message has neither Key nor Text")
	}
	return nil
}

func (m Message) String() string {
	if !m.Key.Valid() {
		return m.Text
	}
	if len(m.Params) == 0 {
		return string(m.Key)
	}
	names := make([]string, 0, len(m.Params))
	for name := range m.Params {
		names = append(names, name)
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString(string(m.Key))
	b.WriteByte('(')
	for i, name := range names {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(name + "=" + defaultText(m.Params[name], ", "))
	}
	b.WriteByte(')')
	return b.String()
}

func nextPlaceholder(s, full string) (prefix, name, directive, rest string, found bool, err error) {
	open := strings.IndexByte(s, '{')
	if open < 0 {
		return s, "", "", "", false, nil
	}
	closing := strings.IndexByte(s[open:], '}')
	if closing < 0 {
		return "", "", "", "", false, fmt.Errorf("msg: unterminated placeholder in %q", full)
	}
	body := s[open+1 : open+closing]
	if n, d, ok := strings.Cut(body, ":"); ok {
		name, directive = strings.TrimSpace(n), strings.TrimSpace(d)
	} else {
		name = strings.TrimSpace(body)
	}
	if name == "" {
		return "", "", "", "", false, fmt.Errorf("msg: empty placeholder in %q", full)
	}
	return s[:open], name, directive, s[open+closing+1:], true, nil
}

func Render(template string, params Params, listSep string) (string, error) {
	if !strings.ContainsRune(template, '{') {
		return template, nil
	}
	var b strings.Builder
	b.Grow(len(template) + 16)
	for s := template; len(s) > 0; {
		prefix, name, directive, rest, found, err := nextPlaceholder(s, template)
		if err != nil {
			return "", err
		}
		b.WriteString(prefix)
		if !found {
			break
		}
		value, ok := params[name]
		if !ok {
			return "", fmt.Errorf("msg: template %q missing parameter %q", template, name)
		}
		text, err := format(value, directive, listSep)
		if err != nil {
			return "", fmt.Errorf("msg: parameter %q: %w", name, err)
		}
		b.WriteString(text)
		s = rest
	}
	return b.String(), nil
}

func format(value any, directive, listSep string) (string, error) {
	if listSep == "" {
		listSep = ", "
	}
	if list, ok := value.([]string); ok {
		return strings.Join(list, listSep), nil
	}
	if directive != "" {
		if err := validateDirective(directive); err != nil {
			return "", err
		}
		switch value.(type) {
		case string, bool, int, int64, float64:
			return fmt.Sprintf(directive, value), nil
		default:
			return "", fmt.Errorf("unsupported value type %T for directive %q", value, directive)
		}
	}
	return defaultText(value, listSep), nil
}

func defaultText(value any, listSep string) string {
	switch v := value.(type) {
	case string:
		return v
	case bool:
		return strconv.FormatBool(v)
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case float64:
		if v == float64(int64(v)) {
			return strconv.FormatInt(int64(v), 10)
		}
		return strconv.FormatFloat(v, 'f', -1, 64)
	case []string:
		return strings.Join(v, listSep)
	default:
		return fmt.Sprint(value)
	}
}

func validateDirective(d string) error {
	if len(d) < 2 || d[0] != '%' || d == "%%" {
		return fmt.Errorf("invalid format directive %q", d)
	}
	switch verb := d[len(d)-1]; verb {
	case 's', 'd', 'v', 'f':
	default:
		return fmt.Errorf("invalid format directive %q: verb %%%c not allowed", d, verb)
	}
	for _, r := range d[1 : len(d)-1] {
		if !((r >= '0' && r <= '9') || r == '.' || r == '-' || r == '+' || r == ' ' || r == '#') {
			return fmt.Errorf("invalid format directive %q: unexpected %q", d, r)
		}
	}
	return nil
}

func ParseTemplate(raw string) (Template, error) {
	t, seen := Template{Raw: raw}, map[string]bool{}
	for s := raw; len(s) > 0; {
		_, name, directive, rest, found, err := nextPlaceholder(s, raw)
		if err != nil {
			return t, err
		}
		if !found {
			break
		}
		if directive != "" {
			if err := validateDirective(directive); err != nil {
				return t, err
			}
		}
		if !seen[name] {
			seen[name] = true
			t.Names = append(t.Names, name)
		}
		s = rest
	}
	return t, nil
}
