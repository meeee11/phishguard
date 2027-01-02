package sitehost

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"testing"
	"time"

	"phishguard/internal/store"
)

func genTestCertPEM(t *testing.T, hostname string, notAfter time.Time) (string, string) {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: hostname},
		DNSNames: []string{hostname}, NotBefore: time.Now().Add(-time.Hour), NotAfter: notAfter,
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(priv)}))
}

func dialPeerCN(t *testing.T, port int, serverName string) string {
	t.Helper()
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 3 * time.Second}, "tcp", fmt.Sprintf("127.0.0.1:%d", port),
		&tls.Config{ServerName: serverName, InsecureSkipVerify: true})
	if err != nil {
		t.Fatalf("tls dial :%d (%s): %v", port, serverName, err)
	}
	defer conn.Close()
	return conn.ConnectionState().PeerCertificates[0].Subject.CommonName
}

func TestPortAndVhostListenerLifecycle(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	hp, tp := freePort(t), freePort(t)
	env.runner.SetVhostPorts(hp, tp)

	portNum := freePort(t)
	ps, _ := env.st.CreateSiteService(ctx, store.SiteService{Name: "port-http", ServingMode: "port", BindAddr: "127.0.0.1", Port: portNum, Scheme: "http"})
	if err := env.runner.Start(ps.ID); err != nil {
		t.Fatal(err)
	}
	if !env.runner.IsRunning(ps.ID) || env.runner.RunningCount() != 1 || len(env.runner.RunningSince()) != 1 {
		t.Fatalf("runner running state mismatch: running=%v count=%d", env.runner.IsRunning(ps.ID), env.runner.RunningCount())
	}
	if _, ok := env.runner.RunningSince()[ps.ID]; !ok {
		t.Fatal("RunningSince missing started site")
	}
	resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/healthz", portNum))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("port http /healthz err=%v resp=%v", err, resp)
	}
	_ = resp.Body.Close()

	ds, _ := env.st.CreateSiteService(ctx, store.SiteService{Name: "dom-https", ServingMode: "domain", Scheme: "https", Hostnames: []string{"drill.test"}})
	if err := env.runner.Start(ds.ID); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/healthz", hp), nil)
	req.Host = "DRILL.TEST.:80"
	r301, err := client.Do(req)
	if err != nil || r301.StatusCode != 301 || r301.Header.Get("Location") != "https://drill.test/healthz" {
		t.Fatalf("vhost http->https redirect err=%v resp=%v", err, r301)
	}
	_ = r301.Body.Close()

	req404, _ := http.NewRequest(http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/healthz", hp), nil)
	req404.Host = "unknown.test"
	r404, _ := client.Do(req404)
	if r404 == nil || r404.StatusCode != 404 {
		t.Fatalf("unknown vhost got %v, want 404", r404)
	}
	_ = r404.Body.Close()

	if err := env.runner.Stop(ps.ID); err != nil || env.runner.IsRunning(ps.ID) {
		t.Fatalf("stop port site failed: err=%v", err)
	}
	if n, err := env.runner.NormalizePersistedStatuses(ctx); err != nil || n < 1 {
		t.Fatalf("NormalizePersistedStatuses = %d, %v", n, err)
	}
}

func TestCertificatesAndApplyVhostPorts(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	hp, tp := freePort(t), freePort(t)
	env.runner.SetVhostPorts(hp, tp)

	ds, _ := env.st.CreateSiteService(ctx, store.SiteService{Name: "tls-dom", ServingMode: "domain", Scheme: "https", Hostnames: []string{"cert.test"}})
	if err := env.runner.Start(ds.ID); err != nil {
		t.Fatal(err)
	}
	certPEM, keyPEM := genTestCertPEM(t, "cert.test", time.Now().Add(48*time.Hour))
	expPEM, expKey := genTestCertPEM(t, "cert.test", time.Now().Add(-time.Hour))
	if err := env.runner.SetCertificate(ds, "cert.test", expPEM, expKey); err == nil {
		t.Fatal("expired cert should fail")
	}
	if err := env.runner.SetCertificate(ds, "other.test", certPEM, keyPEM); err == nil {
		t.Fatal("unowned hostname should fail")
	}
	if err := env.runner.SetCertificate(ds, "cert.test", certPEM, keyPEM); err != nil || dialPeerCN(t, tp, "cert.test") != "cert.test" {
		t.Fatalf("domain uploaded cert failed: %v", err)
	}
	if sts := env.runner.CertificateStatus(ds); len(sts) != 1 || sts[0].Source != "uploaded" {
		t.Fatalf("CertificateStatus = %+v", sts)
	}
	if all, minDays, ok := env.runner.CertSummary(); !ok || len(all) != 1 || minDays < 0 {
		t.Fatalf("CertSummary = %+v %d %v", all, minDays, ok)
	}
	if err := env.runner.ClearCertificate(ds, "../evil"); err == nil {
		t.Fatal("path traversal clear should fail")
	}
	if err := env.runner.ClearCertificate(ds, "cert.test"); err != nil || dialPeerCN(t, tp, "cert.test") == "cert.test" {
		t.Fatalf("ClearCertificate domain failed: %v", err)
	}
	portTLS := freePort(t)
	ps, _ := env.st.CreateSiteService(ctx, store.SiteService{Name: "port-tls", ServingMode: "port", BindAddr: "127.0.0.1", Port: portTLS, Scheme: "https"})
	if err := env.runner.Start(ps.ID); err != nil {
		t.Fatal(err)
	}
	pCert, pKey := genTestCertPEM(t, "port-live.test", time.Now().Add(48*time.Hour))
	if err := env.runner.SetCertificate(ps, "port", pCert, pKey); err != nil || dialPeerCN(t, portTLS, "port-live.test") != "port-live.test" {
		t.Fatalf("port HTTPS live cert failed: %v", err)
	}
	if env.runner.ApplyVhostPorts(0, tp) == nil || env.runner.ApplyVhostPorts(hp, hp) == nil {
		t.Fatal("invalid ApplyVhostPorts should fail")
	}
	nhp, ntp := freePort(t), freePort(t)
	if err := env.runner.ApplyVhostPorts(nhp, ntp); err != nil {
		t.Fatalf("ApplyVhostPorts rebind: %v", err)
	}
	if gotH, gotT := env.runner.VhostPorts(); gotH != nhp || gotT != ntp {
		t.Fatalf("VhostPorts = %d/%d, want %d/%d", gotH, gotT, nhp, ntp)
	}
	if err := env.runner.ApplyVhostPorts(ntp, nhp); err != nil || dialPeerCN(t, nhp, "cert.test") == "" {
		t.Fatalf("ApplyVhostPorts cross-swap failed: %v", err)
	}
}
