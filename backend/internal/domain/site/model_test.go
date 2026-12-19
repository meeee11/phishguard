package site

import (
	"encoding/json"
	"testing"
)

func TestSiteConfigCoreInvariants(t *testing.T) {
	var zero Config
	raw, err := json.Marshal(zero)
	if err != nil || string(raw) != "{}" || !zero.IsDefault() || zero.Validate() != nil {
		t.Fatalf("zero config invalid: raw=%s default=%v err=%v", raw, zero.IsDefault(), err)
	}
	for _, bad := range []Config{
		{RoutePrefixes: RoutePrefixes{Open: "cdn", Click: "cdn/go"}},
		{RoutePrefixes: RoutePrefixes{Open: "img\r\n"}},
		{ResponseHeaders: []HeaderKV{{Name: "Set-Cookie", Value: "a=1"}}},
		{ResponseHeaders: []HeaderKV{{Name: "X-Test", Value: "ok\r\n"}}},
		{Fallback: FallbackConfig{Mode: FallbackModeRedirect, RedirectURL: "http://127.0.0.1/"}},
		{AccessPolicy: AccessPolicy{AllowCIDRs: []string{"10.0.0.0/99"}}},
		{Mounts: []RouteMount{{PathPrefix: "/r", Kind: MountKindStaticText}}},
		{Ingress: IngressConfig{TunnelMode: "wireguard"}},
	} {
		if bad.Validate() == nil {
			t.Fatalf("expected error for %+v", bad)
		}
	}
}
