package search

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"fishtool/internal/api/handler/crud"
	"fishtool/internal/api/response"
	"fishtool/internal/store"
)

type Result struct {
	Type     string `json:"type"`
	ID       string `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	Status   string `json:"status"`
}

type Handler struct{ store store.Store }

func New(st store.Store) *Handler { return &Handler{store: st} }

func mapHits[T any](items []T, err error, fn func(T) Result) ([]Result, error) {
	if err != nil || len(items) == 0 {
		return nil, err
	}
	out := make([]Result, len(items))
	for i, it := range items {
		out[i] = fn(it)
	}
	return out, nil
}

func pick(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func (h *Handler) Search(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		response.WriteJSON(w, http.StatusOK, map[string]any{"results": []Result{}})
		return
	}
	limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || limit < 1 {
		limit = 8
	} else if limit > 20 {
		limit = 20
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	tasks := []func(context.Context) ([]Result, error){
		func(c context.Context) ([]Result, error) {
			var (
				xs []store.Campaign
				e  error
			)
			if fast, ok := h.store.(interface {
				SearchCampaigns(context.Context, string, int) ([]store.Campaign, error)
			}); ok {
				xs, e = fast.SearchCampaigns(c, q, limit)
			} else {
				xs, _, e = h.store.ListCampaigns(c, q, "", 1, limit)
			}
			return mapHits(xs, e, func(v store.Campaign) Result {
				st := v.Status
				if v.ArchivedAt.Valid() {
					st = "archived"
				}
				return Result{"campaign", v.ID, v.Name, v.OrgName, st}
			})
		},
		func(c context.Context) ([]Result, error) {
			var (
				xs []store.SiteService
				e  error
			)
			if fast, ok := h.store.(interface {
				SearchSiteServices(context.Context, string, int) ([]store.SiteService, error)
			}); ok {
				xs, e = fast.SearchSiteServices(c, q, limit)
			} else {
				xs, _, e = h.store.ListSiteServices(c, q, 1, limit)
			}
			return mapHits(xs, e, func(ss store.SiteService) Result {
				return Result{"site", ss.ID, ss.Name, pick(ss.PublicURL, fmt.Sprintf("%s:%d", ss.BindAddr, ss.Port)), ss.Status}
			})
		},
		func(c context.Context) ([]Result, error) {
			xs, _, e := h.store.ListScenarios(c, q, 1, limit)
			return mapHits(xs, e, func(sc store.Scenario) Result { return Result{"scenario", sc.ID, sc.Name, sc.Description, sc.Status} })
		},
		func(c context.Context) ([]Result, error) {
			xs, e := h.store.SearchBeaconListeners(c, q, limit)
			return mapHits(xs, e, func(l store.BeaconListener) Result {
				return Result{"listener", l.ID, l.Name, fmt.Sprintf("%s:%d", l.BindAddr, l.Port), l.Status}
			})
		},
		func(c context.Context) ([]Result, error) {
			xs, _, e := h.store.ListEmailTemplates(c, "", "", q, 1, limit)
			return mapHits(xs, e, func(t store.EmailTemplate) Result { return Result{"template", t.ID, t.Name, t.Type, t.Status} })
		},
		func(c context.Context) ([]Result, error) {
			xs, e := h.store.SearchCodeTemplates(c, q, limit)
			return mapHits(xs, e, func(t store.CodeTemplate) Result {
				return Result{"code_template", t.ID, t.Name, fmt.Sprintf("%s:%d", t.ServerIP, t.ServerPort), ""}
			})
		},
		func(c context.Context) ([]Result, error) {
			xs, e := h.store.SearchSMTPAccounts(c, q, limit)
			return mapHits(xs, e, func(a store.SMTPAccount) Result {
				return Result{"smtp", a.ID, a.Name, fmt.Sprintf("%s:%d", a.Host, a.Port), a.Status}
			})
		},
		func(c context.Context) ([]Result, error) {
			xs, e := h.store.SearchAttachments(c, q, limit)
			return mapHits(xs, e, func(a store.Attachment) Result { return Result{"attachment", a.ID, a.Name, a.ContentType, ""} })
		},
		func(c context.Context) ([]Result, error) {
			xs, e := h.store.SearchSmtpPools(c, q, limit)
			return mapHits(xs, e, func(p store.SmtpPool) Result { return Result{"pool", p.ID, p.Name, p.Strategy, ""} })
		},
		func(c context.Context) ([]Result, error) {
			xs, e := h.store.SearchPersons(c, q, limit)
			return mapHits(xs, e, func(p store.PersonSearchRow) Result {
				return Result{"person", p.ID, p.DisplayName, p.PrimaryAddress, p.Status}
			})
		},
		func(c context.Context) ([]Result, error) {
			xs, e := h.store.SearchRosters(c, q, limit)
			return mapHits(xs, e, func(ro store.Roster) Result {
				return Result{"roster", ro.ID, ro.Name, fmt.Sprintf("v%d", ro.LatestVersionNo), ""}
			})
		},
		func(c context.Context) ([]Result, error) {
			xs, e := h.store.SearchOrgUnits(c, q, limit)
			return mapHits(xs, e, func(u store.OrgUnit) Result {
				return Result{"org_unit", u.ID, u.Name, pick(u.NamePath, u.Kind), u.Kind}
			})
		},
		func(c context.Context) ([]Result, error) {
			xs, _, e := h.store.ListVictims(c, "", q, "", 1, limit)
			return mapHits(xs, e, func(v store.BeaconVictim) Result {
				return Result{"victim", v.ID, pick(v.Hostname, v.Username, v.PublicIP), strings.Trim(strings.TrimSpace(v.Username+" · "+v.PublicIP), "· "), ""}
			})
		},
		func(c context.Context) ([]Result, error) {
			xs, e := h.store.SearchPostProcessProfiles(c, q, limit)
			return mapHits(xs, e, func(p store.PostProcessProfile) Result {
				return Result{"post_process_profile", p.ID, p.Name, p.Template, ""}
			})
		},
		func(c context.Context) ([]Result, error) {
			xs, _, e := h.store.ListAuditLogs(c, store.AuditLogFilter{Query: q}, 1, limit)
			return mapHits(xs, e, func(al store.AuditLog) Result {
				sub := al.ResourceType
				if al.ResourceID != "" {
					sub += " · " + al.ResourceID
				}
				return Result{"audit_log", al.ID, al.Action, sub, ""}
			})
		},
	}

	buckets := make([][]Result, len(tasks))
	errs := make([]error, len(tasks))
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for i, fn := range tasks {
		wg.Add(1)
		go func(idx int, run func(context.Context) ([]Result, error)) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if ctx.Err() != nil {
				return
			}
			hits, ferr := run(ctx)
			if ferr != nil {
				errs[idx] = ferr
				cancel()
				return
			}
			buckets[idx] = hits
		}(i, fn)
	}
	wg.Wait()

	for _, ferr := range errs {
		if ferr != nil {
			crud.Internal(w, r, "failed", ferr)
			return
		}
	}
	total := 0
	for _, b := range buckets {
		total += len(b)
	}
	res := make([]Result, 0, total)
	for _, b := range buckets {
		res = append(res, b...)
	}
	response.WriteJSON(w, http.StatusOK, map[string]any{"results": res})
}
