package store

import (
	"context"
	"strings"
)

type queryOptKey int

const (
	optKeySort queryOptKey = iota + 1
	optKeySearch
	optKeyScenario
	optKeyExcludeBehaviors
	optKeyVisitLogFilter
)

type SortOrder struct {
	By  string
	Dir string // "asc" or "desc"
}

func ctxValue[T any](ctx context.Context, key queryOptKey) (T, bool) {
	var zero T
	if ctx == nil {
		return zero, false
	}
	v, ok := ctx.Value(key).(T)
	return v, ok
}

func WithSort(ctx context.Context, by, dir string) context.Context {
	by = strings.ToLower(strings.TrimSpace(by))
	if by == "" {
		return ctx
	}
	d := strings.ToLower(strings.TrimSpace(dir))
	if d != "asc" && d != "desc" {
		d = "desc"
	}
	return context.WithValue(ctx, optKeySort, SortOrder{By: by, Dir: d})
}

func SortFromContext(ctx context.Context) (SortOrder, bool) {
	v, ok := ctxValue[SortOrder](ctx, optKeySort)
	return v, ok && v.By != ""
}

func WithSearchFilter(ctx context.Context, q string) context.Context {
	if q = strings.TrimSpace(q); q == "" {
		return ctx
	}
	return context.WithValue(ctx, optKeySearch, q)
}

func SearchFilterFromContext(ctx context.Context) string {
	v, _ := ctxValue[string](ctx, optKeySearch)
	return v
}

func WithScenarioFilter(ctx context.Context, scenarioID string) context.Context {
	if scenarioID = strings.TrimSpace(scenarioID); scenarioID == "" {
		return ctx
	}
	return context.WithValue(ctx, optKeyScenario, scenarioID)
}

func ScenarioFilterFromContext(ctx context.Context) string {
	v, _ := ctxValue[string](ctx, optKeyScenario)
	return v
}

func WithExcludeBehaviors(ctx context.Context, exclude bool) context.Context {
	if !exclude {
		return ctx
	}
	return context.WithValue(ctx, optKeyExcludeBehaviors, true)
}

func ExcludeBehaviorsFromContext(ctx context.Context) bool {
	v, _ := ctxValue[bool](ctx, optKeyExcludeBehaviors)
	return v
}

type VisitLogFilter struct {
	Query  string
	Method string
	Status int // exact HTTP status (e.g. 200, 404) or class (2..5 for 2xx..5xx)
}

func WithVisitLogFilter(ctx context.Context, f VisitLogFilter) context.Context {
	f.Query = strings.TrimSpace(f.Query)
	f.Method = strings.ToUpper(strings.TrimSpace(f.Method))
	if f.Query == "" && f.Method == "" && f.Status <= 0 {
		return ctx
	}
	return context.WithValue(ctx, optKeyVisitLogFilter, f)
}

func VisitLogFilterFromContext(ctx context.Context) VisitLogFilter {
	v, _ := ctxValue[VisitLogFilter](ctx, optKeyVisitLogFilter)
	return v
}
