package store

import (
	"context"
	"strings"
)

type queryOptKey int

const (
	optKeySort queryOptKey = iota + 1
	optKeySkipCount
	optKeyCampaignType
)

type SortOrder struct {
	By  string
	Dir string // "asc" or "desc"
}

type VisitLogFilter struct {
	Query  string
	Method string
	Status int // exact HTTP status (e.g. 200, 404) or class (2..5 for 2xx..5xx)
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

// WithSkipCount instructs paginated store queries to omit SELECT COUNT(*) when
// callers only iterate batches (e.g. streaming CSV exports via ForEachPage).
func WithSkipCount(ctx context.Context) context.Context {
	return context.WithValue(ctx, optKeySkipCount, true)
}

func SkipCountFromContext(ctx context.Context) bool {
	v, _ := ctxValue[bool](ctx, optKeySkipCount)
	return v
}

func WithCampaignType(ctx context.Context, drillType string) context.Context {
	t := strings.ToLower(strings.TrimSpace(drillType))
	if t == "" {
		return ctx
	}
	return context.WithValue(ctx, optKeyCampaignType, t)
}

func CampaignTypeFromContext(ctx context.Context) string {
	v, _ := ctxValue[string](ctx, optKeyCampaignType)
	return v
}
