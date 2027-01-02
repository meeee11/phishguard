package sitehost

import (
	"cmp"
	"context"
	"net"
	domainsite "phishguard/internal/domain/site"
	"phishguard/internal/store"
	"slices"
	"strconv"
	"strings"
)

// ── Port & hostname conflict checking ───────────────────────────────────────

type ConflictKind string

const (
	ConflictPort      ConflictKind = "port"
	ConflictVhostPort ConflictKind = "vhost_port"
	ConflictHostname  ConflictKind = "hostname"
)

type Conflict struct {
	Kind    ConflictKind
	Port    int
	Holder  string
	IsAdmin bool
}

type ConflictStore interface {
	ListSiteServices(ctx context.Context, search, scenarioID string, page, pageSize int) ([]store.SiteService, int, error)
}

type ConflictChecker struct {
	store      ConflictStore
	vhostPorts func() (httpPort, tlsPort int)
	adminAddr  string
}

func NewConflictChecker(s ConflictStore) *ConflictChecker { return &ConflictChecker{store: s} }

func (c *ConflictChecker) SetVhostPortSource(fn func() (httpPort, tlsPort int)) { c.vhostPorts = fn }

func (c *ConflictChecker) SetAdminListenAddr(addr string) { c.adminAddr = addr }

func (c *ConflictChecker) CheckConflicts(ctx context.Context, candidate store.SiteService, excludeID string) ([]Conflict, error) {
	if c == nil || c.store == nil {
		return nil, nil
	}
	isPort := candidate.ServingMode == string(domainsite.ServingModePort)
	if !isPort && len(candidate.Hostnames) == 0 {
		return nil, nil
	}
	if isPort && c.adminAddr != "" {
		if host, portStr, err := net.SplitHostPort(c.adminAddr); err == nil {
			if p, err := strconv.Atoi(portStr); err == nil && p == candidate.Port && bindsOverlap(cmp.Or(host, "0.0.0.0"), candidate.BindAddr) {
				return []Conflict{{Kind: ConflictPort, Port: candidate.Port, Holder: "admin", IsAdmin: true}}, nil
			}
		}
	}
	list, _, err := c.store.ListSiteServices(ctx, "", "", 0, 0)
	if err != nil {
		return nil, err
	}
	var conflicts []Conflict
	if !isPort {
		wanted := make(map[string]struct{}, len(candidate.Hostnames))
		for _, h := range candidate.Hostnames {
			wanted[domainsite.NormalizeHostname(h)] = struct{}{}
		}
		for _, ss := range list {
			if ss.ID != excludeID && ss.ServingMode == string(domainsite.ServingModeDomain) &&
				slices.ContainsFunc(ss.Hostnames, func(h string) bool { _, hit := wanted[domainsite.NormalizeHostname(h)]; return hit }) {
				conflicts = append(conflicts, Conflict{Kind: ConflictHostname, Holder: ss.Name})
			}
		}
		return conflicts, nil
	}
	for _, ss := range list {
		if ss.ID != excludeID && ss.ServingMode != string(domainsite.ServingModeDomain) && ss.Port == candidate.Port && bindsOverlap(ss.BindAddr, candidate.BindAddr) {
			conflicts = append(conflicts, Conflict{Kind: ConflictPort, Port: candidate.Port, Holder: ss.Name})
		}
	}
	if c.vhostPorts != nil {
		if hp, tp := c.vhostPorts(); candidate.Port == hp || candidate.Port == tp {
			for _, ss := range list {
				if ss.ServingMode == string(domainsite.ServingModeDomain) {
					conflicts = append(conflicts, Conflict{Kind: ConflictVhostPort, Port: candidate.Port, Holder: ss.Name})
					break
				}
			}
		}
	}
	return conflicts, nil
}

func bindsOverlap(a, b string) bool {
	a, b = cmp.Or(strings.TrimSpace(a), "127.0.0.1"), cmp.Or(strings.TrimSpace(b), "127.0.0.1")
	return a == b || a == "0.0.0.0" || a == "::" || b == "0.0.0.0" || b == "::"
}
