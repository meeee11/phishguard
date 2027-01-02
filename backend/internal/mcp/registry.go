package mcp

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

type Request struct {
	Method, Path  string
	Query         url.Values
	Body          any
	ExpectedRoute string
}

// InternalCaller invokes an internal admin API route on behalf of an MCP composite tool.
type InternalCaller func(ctx context.Context, req Request) (status int, header http.Header, body []byte)

type Param struct {
	Name, Type, Description string
	Required                bool
	Enum                    []string
	Schema                  map[string]any
	qZero, keepEmpty        bool
}

type Args map[string]any

func (a Args) Has(k string) bool      { _, ok := a[k]; return ok }
func (a Args) String(k string) string { v, _ := a[k].(string); return v }
func (a Args) Bool(k string) bool     { v, _ := a[k].(bool); return v }
func (a Args) Raw(k string) any       { return a[k] }
func (a Args) Int(k string) int {
	switch v := a[k].(type) {
	case float64:
		return int(v)
	case string:
		n, _ := strconv.Atoi(v)
		return n
	}
	return 0
}

type Tool struct {
	Name, Description, Group  string
	Route                     string
	Params                    []Param
	RequiresConfirm, ReadSafe bool
	Build                     func(args Args) (Request, error)
	Run                       func(ctx context.Context, call InternalCaller, args Args) callToolResult
	readOnly                  bool
	cachedSchema              map[string]any
	cachedAnn                 map[string]any
	nameLower                 string
	nameParts                 []string
	groupLower                string
	descLower                 string
}

func validatePathParam(name, val string) error {
	if val == "" || val == "." || val == ".." {
		return fmt.Errorf("invalid path parameter %q", name)
	}
	for i := 0; i < len(val); i++ {
		c := val[i]
		if c <= 0x20 || c == 0x7f || c == '/' || c == '\\' || c == '?' || c == '#' || c == '%' {
			return fmt.Errorf("invalid characters in path parameter %q", name)
		}
	}
	return nil
}

func normalizeRoutePattern(pat string) string {
	pat = strings.TrimSpace(pat)
	if _, rest, ok := strings.Cut(pat, " "); ok {
		pat = strings.TrimSpace(rest)
	}
	var sb strings.Builder
	for i := 0; i < len(pat); {
		if pat[i] == '{' {
			if end := strings.IndexByte(pat[i+1:], '}'); end >= 0 {
				sb.WriteString("{*}")
				i += end + 2
				continue
			}
		}
		sb.WriteByte(pat[i])
		i++
	}
	return sb.String()
}

func (t Tool) mutates() bool { return !t.readOnly }

func (t Tool) bodyParam() (Param, bool) {
	for _, pr := range t.Params {
		if pr.Name == "body" && pr.Schema != nil {
			return pr, true
		}
	}
	return Param{}, false
}

func probeArgsFor(t Tool) Args {
	args := Args{}
	for _, pr := range t.Params {
		if !pr.Required {
			continue
		}
		if pr.Type == "string" && len(pr.Enum) > 0 {
			args[pr.Name] = pr.Enum[0]
		} else if v, ok := map[string]any{"string": "probe", "integer": 1, "number": 1, "boolean": true}[pr.Type]; ok {
			args[pr.Name] = v
		} else if pr.Type == "object" {
			args[pr.Name] = map[string]any{}
		} else if pr.Type == "array" {
			args[pr.Name] = []any{}
		}
	}
	if t.RequiresConfirm {
		args["confirm"] = true
	}
	return args
}

func deriveReadOnly(t Tool) bool {
	if t.ReadSafe {
		return true
	}
	if t.Build == nil {
		return false
	}
	req, err := t.Build(probeArgsFor(t))
	return err == nil && (req.Method == "GET" || req.Method == "HEAD")
}

func idParam(name string) Param {
	return Param{Name: name, Type: "string", Description: "Opaque resource id, exactly as returned by a previous list/get tool. Never guess.", Required: true}
}
func p(n, t, d string) Param   { return Param{Name: n, Type: t, Description: d} }
func req(n, t, d string) Param { return Param{Name: n, Type: t, Description: d, Required: true} }
func ps(n, d string) Param     { return p(n, "string", d) }
func rs(n, d string) Param     { return req(n, "string", d) }
func pi(n, d string) Param     { return p(n, "integer", d) }
func ri(n, d string) Param     { return req(n, "integer", d) }
func pb(n, d string) Param     { return p(n, "boolean", d) }
func pb01(n, d string) Param   { return Param{Name: n, Type: "boolean", Description: d, qZero: true} }
func pKeep(n, d string) Param  { return Param{Name: n, Type: "string", Description: d, keepEmpty: true} }
func pe(n, d string, enums ...string) Param {
	return Param{Name: n, Type: "string", Description: d, Enum: enums}
}
func re(n, d string, enums ...string) Param {
	return Param{Name: n, Type: "string", Description: d, Required: true, Enum: enums}
}

type specFlag uint8

const (
	fConfirm specFlag = 1 << iota
	fReadSafe
	fBodyReq
	fPaged
	fShortPage
)

type toolSpec struct {
	name, route, desc, bodyDesc string
	flags                       specFlag
	params                      []Param
	bodyType                    reflect.Type
	build                       func(Args) (Request, error)
	run                         func(context.Context, InternalCaller, Args) callToolResult
}

func ep(n, r, d string, pr ...Param) toolSpec {
	return toolSpec{name: n, route: r, desc: d, params: pr}
}
func epD(n, r, d string, pr ...Param) toolSpec {
	return toolSpec{name: n, route: r, desc: d, flags: fConfirm, params: pr}
}
func epR(n, r, d string, pr ...Param) toolSpec {
	return toolSpec{name: n, route: r, desc: d, flags: fReadSafe, params: pr}
}
func epPage(n, r, d string, pr ...Param) toolSpec {
	return toolSpec{name: n, route: r, desc: d, flags: fPaged, params: pr}
}
func epShort(n, r, d string, pr ...Param) toolSpec {
	return toolSpec{name: n, route: r, desc: d, flags: fShortPage, params: pr}
}
func epBody[T any](n, r, d, bd string, f specFlag, pr ...Param) toolSpec {
	return toolSpec{name: n, route: r, desc: d, flags: f, params: pr, bodyType: reflect.TypeFor[T](), bodyDesc: bd}
}
func epFn(n, r, d string, f specFlag, build func(Args) (Request, error), pr ...Param) toolSpec {
	return toolSpec{name: n, route: r, desc: d, flags: f, params: pr, build: build}
}
func epCustom(n, d string, f specFlag, run func(context.Context, InternalCaller, Args) callToolResult, pr ...Param) toolSpec {
	return toolSpec{name: n, desc: d, flags: f, params: pr, run: run}
}

func addSpecs(dst []Tool, group string, specs ...toolSpec) []Tool {
	for _, sp := range specs {
		dst = append(dst, compileTool(group, sp))
	}
	return dst
}

func compileTool(group string, sp toolSpec) Tool {
	if sp.run != nil {
		return Tool{
			Name: sp.name, Description: sp.desc, Group: group, Params: sp.params,
			RequiresConfirm: sp.flags&fConfirm != 0, ReadSafe: sp.flags&fReadSafe != 0, Run: sp.run,
		}
	}
	method, tmpl, _ := strings.Cut(sp.route, " ")
	var lits, vars []string
	for rest := tmpl; ; {
		i := strings.IndexByte(rest, '{')
		if i < 0 {
			lits = append(lits, rest)
			break
		}
		j := strings.IndexByte(rest[i+1:], '}')
		lits, vars, rest = append(lits, rest[:i]), append(vars, rest[i+1:i+1+j]), rest[i+j+2:]
	}
	explicit := make(map[string]Param, len(sp.params))
	for _, pr := range sp.params {
		explicit[pr.Name] = pr
	}
	pathSet := make(map[string]bool, len(vars))
	pathParams := make([]Param, len(vars))
	var params, nonPath []Param
	for i, v := range vars {
		pathSet[v] = true
		if pr, ok := explicit[v]; ok {
			pathParams[i] = pr
			params = append(params, pr)
		} else {
			idp := idParam(v)
			pathParams[i] = idp
			params = append(params, idp)
		}
	}
	addNonPath := func(prs ...Param) { params = append(params, prs...); nonPath = append(nonPath, prs...) }
	for _, pr := range sp.params {
		if !pathSet[pr.Name] {
			addNonPath(pr)
		}
	}
	if sp.bodyType != nil {
		addNonPath(Param{Name: "body", Type: "object", Description: sp.bodyDesc, Required: sp.flags&fBodyReq != 0, Schema: schemaFor(sp.bodyType)})
	}
	if sp.flags&fPaged != 0 {
		addNonPath(pi("page", "1-based page number (default 1)."), pi("page_size", "Rows per page (default 20, max 100). Loop pages while more exist."))
	} else if sp.flags&fShortPage != 0 {
		addNonPath(pi("page", "1-based page number."), pi("page_size", "Rows per page."))
	}
	build := sp.build
	if build == nil {
		rawBody := sp.bodyType != nil
		build = func(a Args) (Request, error) {
			path, expectedRoute := tmpl, sp.route
			if len(vars) > 0 {
				var sb, expSB strings.Builder
				sb.WriteString(lits[0])
				expSB.WriteString(method)
				expSB.WriteByte(' ')
				expSB.WriteString(lits[0])
				for i, v := range vars {
					rawVal := a.String(v)
					if err := validatePathParam(v, rawVal); err != nil {
						return Request{}, err
					}
					if enums := pathParams[i].Enum; len(enums) > 0 {
						if !slices.Contains(enums, rawVal) {
							return Request{}, fmt.Errorf("invalid %s %q (expected %s)", v, rawVal, strings.Join(enums, ", "))
						}
						expSB.WriteString(rawVal)
					} else {
						expSB.WriteByte('{')
						expSB.WriteString(v)
						expSB.WriteByte('}')
					}
					sb.WriteString(url.PathEscape(rawVal))
					sb.WriteString(lits[i+1])
					expSB.WriteString(lits[i+1])
				}
				path, expectedRoute = sb.String(), expSB.String()
			}
			r := Request{Method: method, Path: path, ExpectedRoute: expectedRoute}
			if len(nonPath) == 0 {
				return r, nil
			}
			if method == "GET" || method == "DELETE" {
				q := url.Values{}
				for _, pr := range nonPath {
					if pr.Type == "string" {
						if v := a.String(pr.Name); v != "" {
							q.Set(pr.Name, v)
						}
					} else if (pr.Type == "integer" || pr.Type == "number") && a.Has(pr.Name) {
						q.Set(pr.Name, strconv.Itoa(a.Int(pr.Name)))
					} else if pr.Type == "boolean" && ((pr.qZero && a.Has(pr.Name)) || (!pr.qZero && a.Bool(pr.Name))) {
						q.Set(pr.Name, map[bool]string{true: "1", false: "0"}[a.Bool(pr.Name)])
					}
				}
				r.Query = q
				return r, nil
			}
			if rawBody {
				r.Body = a.Raw(nonPath[0].Name)
				return r, nil
			}
			body := map[string]any{}
			for _, pr := range nonPath {
				if !a.Has(pr.Name) {
					continue
				}
				if pr.Type == "integer" {
					body[pr.Name] = a.Int(pr.Name)
				} else if pr.Type == "string" {
					if v := a.String(pr.Name); v != "" || pr.Required || pr.keepEmpty {
						body[pr.Name] = v
					}
				} else {
					body[pr.Name] = a.Raw(pr.Name)
				}
			}
			r.Body = body
			return r, nil
		}
	} else if len(vars) > 0 || sp.route != "" {
		inner := build
		expected := sp.route
		build = func(a Args) (Request, error) {
			for _, v := range vars {
				if err := validatePathParam(v, a.String(v)); err != nil {
					return Request{}, err
				}
			}
			r, err := inner(a)
			if err != nil {
				return r, err
			}
			if r.ExpectedRoute == "" {
				r.ExpectedRoute = expected
			}
			return r, nil
		}
	}
	return Tool{
		Name: sp.name, Description: sp.desc, Group: group, Route: sp.route, Params: params,
		RequiresConfirm: sp.flags&fConfirm != 0, ReadSafe: sp.flags&fReadSafe != 0, Build: build,
	}
}
