package search

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"phishguard/internal/api/handler/crud"
	"phishguard/internal/api/response"
	"phishguard/internal/store"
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

func (h *Handler) Search(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(q) < 2 {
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
			xs, e := h.store.SearchCampaigns(c, q, limit)
			return mapHits(xs, e, func(v store.Campaign) Result {
				st := v.Status
				if v.ArchivedAt.Valid() {
					st = "archived"
				}
				sub := v.OrgName
				if v.Code != "" {
					if sub != "" {
						sub = v.Code + " · " + sub
					} else {
						sub = v.Code
					}
				}
				return Result{"campaign", v.ID, v.Name, sub, st}
			})
		},
		func(c context.Context) ([]Result, error) {
			xs, e := h.store.SearchSiteServices(c, q, limit)
			return mapHits(xs, e, func(ss store.SiteService) Result {
				return Result{"site", ss.ID, ss.Name, cmp.Or(ss.PublicURL, fmt.Sprintf("%s:%d", ss.BindAddr, ss.Port)), ss.Status}
			})
		},
		func(c context.Context) ([]Result, error) {
			xs, e := h.store.SearchScenarios(c, q, limit)
			return mapHits(xs, e, func(sc store.Scenario) Result { return Result{"scenario", sc.ID, sc.Name, sc.Description, sc.Status} })
		},
		func(c context.Context) ([]Result, error) {
			xs, e := h.store.SearchBeaconListeners(c, q, limit)
			return mapHits(xs, e, func(l store.Listener) Result {
				return Result{"listener", l.ID, l.Name, fmt.Sprintf("%s:%d", l.BindAddr, l.Port), l.Status}
			})
		},
		func(c context.Context) ([]Result, error) {
			xs, e := h.store.SearchEmailTemplates(c, q, limit)
			return mapHits(xs, e, func(t store.EmailTemplate) Result { return Result{"template", t.ID, t.Name, t.Type, t.Status} })
		},
		func(c context.Context) ([]Result, error) {
			xs, e := h.store.SearchProfiles(c, "behavior", q, limit)
			return mapHits(xs, e, func(p store.ProfileRecord) Result {
				return Result{"behavior_profile", p.ID, p.Name, p.Description, fmt.Sprintf("r%d", p.Revision)}
			})
		},
		func(c context.Context) ([]Result, error) {
			xs, e := h.store.SearchProfiles(c, "transport", q, limit)
			return mapHits(xs, e, func(p store.ProfileRecord) Result {
				return Result{"transport_profile", p.ID, p.Name, p.Description, fmt.Sprintf("r%d", p.Revision)}
			})
		},
		func(c context.Context) ([]Result, error) {
			xs, e := h.store.SearchProfiles(c, "packaging", q, limit)
			return mapHits(xs, e, func(p store.ProfileRecord) Result {
				return Result{"packaging_profile", p.ID, p.Name, p.Description, fmt.Sprintf("r%d", p.Revision)}
			})
		},
		func(c context.Context) ([]Result, error) {
			xs, e := h.store.SearchBuildRecipes(c, q, limit)
			return mapHits(xs, e, func(r store.BuildRecipe) Result {
				return Result{"build_recipe", r.ID, r.Name, r.OutputName, string(r.Arch)}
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
				return Result{"org_unit", u.ID, u.Name, cmp.Or(u.NamePath, u.Kind), u.Kind}
			})
		},
		func(c context.Context) ([]Result, error) {
			xs, e := h.store.SearchHosts(c, q, limit)
			return mapHits(xs, e, func(v store.Host) Result {
				return Result{"beacon_host", v.ID, cmp.Or(v.Hostname, v.Username, v.PublicIP), strings.Trim(strings.TrimSpace(v.Username+" · "+v.PublicIP), "· "), ""}
			})
		},
		func(c context.Context) ([]Result, error) {
			xs, e := h.store.SearchAuditLogs(c, q, limit)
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
