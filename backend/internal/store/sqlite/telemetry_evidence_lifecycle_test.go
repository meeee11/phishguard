package sqlite

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"phishguard/internal/doctime"
	"phishguard/internal/payload/model"
	"phishguard/internal/store"
)

func TestEvidencePruneDedupCountsAndGlobalZeroRefGC(t *testing.T) {
	ctx := context.Background()
	db, err := OpenSQLiteAndMigrate(ctx, filepath.Join(t.TempDir(), "evidence_lifecycle.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st := New(db)
	now := doctime.Now()
	sha := strings.Repeat("b", 64)
	rel := "blobs/bb/bb/" + sha
	blob := model.EvidenceBlob{SHA256: sha, SizeBytes: 42, MimeType: "image/jpeg", RelPath: rel}
	for i := 0; i < 3; i++ {
		ts := doctime.New(time.Now().Add(time.Duration(i) * time.Second))
		if err := st.InsertEvidenceBlobAndLink(ctx, blob, model.EvidenceLink{
			ID: fmt.Sprintf("b-%d", i), PayloadID: "p1", CampaignID: "c1", Category: "screenshots",
			Name: fmt.Sprintf("%d.jpg", i), BlobSHA256: sha, ReceivedAt: ts, CreatedAt: ts,
		}); err != nil {
			t.Fatal(err)
		}
	}
	var refs int
	if err := db.QueryRow(`SELECT ref_count FROM evidence_blobs WHERE sha256=?`, sha).Scan(&refs); err != nil || refs != 3 {
		t.Fatalf("initial ref_count = %d err=%v", refs, err)
	}
	// Drop two links pointing at the same deduplicated blob in one prune pass.
	removed, orphans, err := st.PruneEvidenceLinks(ctx, "p1", "screenshots", 1, 1, "", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 0 || len(orphans) != 0 {
		t.Fatalf("blob still referenced after prune unexpectedly orphaned: removed=%v orphans=%+v", removed, orphans)
	}
	if err := db.QueryRow(`SELECT ref_count FROM evidence_blobs WHERE sha256=?`, sha).Scan(&refs); err != nil || refs != 1 {
		t.Fatalf("dedup prune must decrement by deleted link count: ref_count=%d want=1 err=%v", refs, err)
	}
	if len(removed) != 0 {
		t.Fatalf("unexpected removed paths: %v", removed)
	}

	// Simulate a campaign deletion that dropped links and set ref_count to 0 but
	// left the blob row behind; global GC must reclaim it plus any other zero-ref row.
	if _, err := db.Exec(`DELETE FROM evidence_links WHERE payload_id='p1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE evidence_blobs SET ref_count=0 WHERE sha256=?`, sha); err != nil {
		t.Fatal(err)
	}
	sha2 := strings.Repeat("d", 64)
	rel2 := "blobs/dd/dd/" + sha2
	if _, err := db.Exec(`INSERT INTO evidence_blobs (sha256, size_bytes, mime_type, rel_path, ref_count, created_at) VALUES (?, 7, 'text/plain', ?, 0, ?)`, sha2, rel2, now); err != nil {
		t.Fatal(err)
	}
	removed, orphans, err = st.GCExpiredEvidence(ctx, now, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(orphans) != 2 || len(removed) != 2 {
		t.Fatalf("global GC must reclaim all zero-ref blobs: removed=%v orphans=%+v", removed, orphans)
	}
	var remaining int
	if err := db.QueryRow(`SELECT COUNT(*) FROM evidence_blobs`).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("zero-ref blobs remain after GC: %d err=%v", remaining, err)
	}
}

func TestPinnedEvidenceQuotaAndDeleteHostReturnsDiskPaths(t *testing.T) {
	ctx := context.Background()
	db, err := OpenSQLiteAndMigrate(ctx, filepath.Join(t.TempDir(), "evidence_pin.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st := New(db)
	host, err := st.CreateHost(ctx, model.Host{Fingerprint: "pin-host|AA:BB", Hostname: "pin-host"})
	if err != nil {
		t.Fatal(err)
	}
	sha := strings.Repeat("e", 64)
	rel := "blobs/ee/ee/" + sha
	blob := model.EvidenceBlob{SHA256: sha, SizeBytes: 100, MimeType: "image/jpeg", RelPath: rel}
	now := doctime.Now()
	for i := 0; i < maxPinnedPerCampaignFiles+1; i++ {
		if err := st.InsertEvidenceBlobAndLink(ctx, blob, model.EvidenceLink{
			ID: fmt.Sprintf("pin-%d", i), PayloadID: "p-pin", HostID: host.ID, CampaignID: "c-pin",
			Category: "screenshots", Name: fmt.Sprintf("f%d.jpg", i), BlobSHA256: sha, ReceivedAt: now, CreatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < maxPinnedPerCampaignFiles; i++ {
		if err := st.SetEvidencePinned(ctx, fmt.Sprintf("pin-%d", i), true); err != nil {
			t.Fatalf("pin %d: %v", i, err)
		}
	}
	if err := st.SetEvidencePinned(ctx, fmt.Sprintf("pin-%d", maxPinnedPerCampaignFiles), true); !errors.Is(err, store.ErrEvidencePinnedLimit) {
		t.Fatalf("51st pin error = %v, want ErrEvidencePinnedLimit", err)
	}
	// Unpinning frees quota for the last link.
	if err := st.SetEvidencePinned(ctx, "pin-0", false); err != nil {
		t.Fatal(err)
	}
	if err := st.SetEvidencePinned(ctx, fmt.Sprintf("pin-%d", maxPinnedPerCampaignFiles), true); err != nil {
		t.Fatalf("pin after unpin: %v", err)
	}
	if err := st.SetEvidencePinned(ctx, "missing-link", true); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing evidence pin error = %v, want ErrNotFound", err)
	}

	// Deleting the host removes all its links, returns the now-orphan CAS rel
	// paths for disk cleanup, and drops the zero-ref blob row.
	rels, err := st.DeleteHost(ctx, host.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rels) != 1 || rels[0] != rel {
		t.Fatalf("DeleteHost rel paths = %v, want [%s]", rels, rel)
	}
	var remaining int
	if err := db.QueryRow(`SELECT COUNT(*) FROM evidence_blobs WHERE sha256=?`, sha).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("orphan blob row remains after DeleteHost: %d err=%v", remaining, err)
	}
}
