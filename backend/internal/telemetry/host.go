package telemetry

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"fishtool/internal/doctime"
	"fishtool/internal/payload/model"
)

type hostSignals struct {
	Hostname      string
	Username      string
	Domain        string
	OSVersion     string
	MACs          string
	InternalIPs   string
	MachineID     string
	MachineIDHash string
	PublicIP      string
}

const resolverVersion = "v4.1"

func randomHexID(bytes int) string {
	b := make([]byte, bytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func isLowerHex(s string) bool {
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return len(s) > 0
}

func computeIdentityHashes(sig hostSignals) (machineHash, compositeHash string) {
	if pre := strings.ToLower(strings.TrimSpace(sig.MachineIDHash)); len(pre) == 64 && isLowerHex(pre) {
		machineHash = pre
	} else if mid := strings.TrimSpace(sig.MachineID); mid != "" {
		clean := strings.ToLower(mid)
		allZero := true
		for _, r := range clean {
			if r != '0' && r != '-' && r != '{' && r != '}' {
				allZero = false
				break
			}
		}
		if !allZero {
			machineHash = sha256Hex(clean)
		}
	}
	host := strings.ToLower(strings.TrimSpace(sig.Hostname))
	macs := normalizeMACList(sig.MACs)
	if host != "" || macs != "" {
		composite := host + "|" + strings.ToLower(strings.TrimSpace(sig.Username)) + "|" + strings.ToLower(strings.TrimSpace(sig.Domain)) + "|" + macs
		compositeHash = sha256Hex(composite)
	}
	return machineHash, compositeHash
}

func fingerprintFor(payloadID, machineHash, compositeHash string) string {
	if machineHash != "" {
		return "machine:" + machineHash
	}
	if compositeHash != "" {
		return "composite:" + compositeHash
	}
	return "unknown|" + payloadID
}

func (s *Service) resolveHostTx(ctx context.Context, sig hostSignals, issued model.IssuedPayload) (model.Host, bool, error) {
	now := doctime.Now()
	machineHash, compositeHash := computeIdentityHashes(sig)

	var hostMachine, hostComposite *model.Host
	if machineHash != "" {
		h, ok, err := s.store.GetHostByIdentity(ctx, "machine_guid_hash", machineHash)
		if err != nil {
			return model.Host{}, false, err
		}
		if ok {
			hostMachine = &h
		}
	}
	if compositeHash != "" {
		h, ok, err := s.store.GetHostByIdentity(ctx, "composite", compositeHash)
		if err != nil {
			return model.Host{}, false, err
		}
		if ok {
			hostComposite = &h
		}
	}
	// Detect cloned machine ids: a different host name / user with the same
	// machine GUID is a clone, whereas the same identity with a changed MAC is
	// normal network churn and must stay on the same host.
	machineCloneConflict := false
	if hostMachine != nil && hostComposite == nil && compositeHash != "" {
		identityChanged := (sig.Hostname != "" && hostMachine.Hostname != "" && !strings.EqualFold(strings.TrimSpace(sig.Hostname), strings.TrimSpace(hostMachine.Hostname))) ||
			(sig.Username != "" && hostMachine.Username != "" && !strings.EqualFold(strings.TrimSpace(sig.Username), strings.TrimSpace(hostMachine.Username)))
		if identityChanged {
			existingComposites, lerr := s.store.ListHostIdentityHashes(ctx, hostMachine.ID, "composite")
			if lerr != nil {
				return model.Host{}, false, lerr
			}
			for _, h := range existingComposites {
				if h != compositeHash {
					machineCloneConflict = true
					_ = s.store.RecordHostMergeConflict(ctx, model.HostMergeConflict{
						ID: randomHexID(12), Kind: "machine_guid_hash", ValueHash: machineHash,
						HostID: hostMachine.ID, OtherHost: "", Resolver: resolverVersion,
						DetailJSON: fmt.Sprintf(`{"reason":"cloned_machine_guid_new_composite","existing_composite":"%s","new_composite":"%s"}`, h, compositeHash),
						CreatedAt:  now,
					})
					break
				}
			}
		}
	}
	var chosen *model.Host
	switch {
	case machineCloneConflict:
		chosen = nil
	case hostMachine != nil && hostComposite != nil && hostMachine.ID == hostComposite.ID:
		chosen = hostMachine
	case hostMachine != nil && hostComposite != nil:
		// Cloned image or colliding machine id: record the conflict and prefer
		// the more machine-specific composite fingerprint.
		_ = s.store.RecordHostMergeConflict(ctx, model.HostMergeConflict{
			ID: randomHexID(12), Kind: "machine_guid_hash", ValueHash: machineHash,
			HostID: hostComposite.ID, OtherHost: hostMachine.ID, Resolver: resolverVersion,
			DetailJSON: fmt.Sprintf(`{"reason":"machine_vs_composite_conflict","composite":"%s"}`, compositeHash),
			CreatedAt:  now,
		})
		chosen = hostComposite
	case hostComposite != nil:
		chosen = hostComposite
	case hostMachine != nil:
		chosen = hostMachine
	}

	displayHostname := sig.Hostname
	if displayHostname == "" && sig.InternalIPs == "" && sig.MACs == "" && sig.MachineID == "" {
		displayHostname = "Unknown"
	}
	patch := model.Host{
		Hostname: sig.Hostname, Username: sig.Username, Domain: sig.Domain,
		OSVersion: sig.OSVersion, MACAddresses: sig.MACs, InternalIPs: sig.InternalIPs,
		PublicIP: sig.PublicIP,
	}
	if displayHostname == "Unknown" {
		patch.Hostname = "Unknown"
	}
	var host model.Host
	if chosen == nil {
		fpMachine := machineHash
		if machineCloneConflict {
			fpMachine = ""
		}
		fp := fingerprintFor(issued.PayloadID, fpMachine, compositeHash)
		created, err := s.store.CreateHost(ctx, model.Host{
			Fingerprint: fp, Hostname: patch.Hostname, Username: patch.Username, Domain: patch.Domain,
			OSVersion: patch.OSVersion, MACAddresses: patch.MACAddresses, InternalIPs: patch.InternalIPs,
			PublicIP: patch.PublicIP,
		})
		if err != nil {
			return model.Host{}, false, err
		}
		host = created
	} else {
		updated, err := s.store.UpdateHostSeen(ctx, chosen.ID, patch, now)
		if err != nil {
			return model.Host{}, false, err
		}
		host = updated
	}

	bind := func(kind, valueHash string, confidence float64) error {
		if valueHash == "" {
			return nil
		}
		existing, ok, err := s.store.GetHostByIdentity(ctx, kind, valueHash)
		if err != nil {
			return err
		}
		if ok && existing.ID != host.ID {
			_ = s.store.RecordHostMergeConflict(ctx, model.HostMergeConflict{
				ID: randomHexID(12), Kind: kind, ValueHash: valueHash,
				HostID: host.ID, OtherHost: existing.ID, Resolver: resolverVersion,
				DetailJSON: fmt.Sprintf(`{"reason":"identity_bound_elsewhere","chosen_host":"%s","other_host":"%s"}`, host.ID, existing.ID),
				CreatedAt:  now,
			})
			return nil
		}
		if !ok {
			return s.store.BindHostIdentity(ctx, model.HostIdentity{
				Kind: kind, ValueHash: valueHash, HostID: host.ID, Confidence: confidence,
				FirstSeen: now, LastSeen: now,
			})
		}
		return s.store.BindHostIdentity(ctx, model.HostIdentity{
			Kind: kind, ValueHash: valueHash, HostID: host.ID, Confidence: confidence,
			FirstSeen: now, LastSeen: now,
		})
	}
	if !machineCloneConflict {
		if err := bind("machine_guid_hash", machineHash, 1.0); err != nil {
			return model.Host{}, false, err
		}
	}
	if err := bind("composite", compositeHash, 0.8); err != nil {
		return model.Host{}, false, err
	}

	first, _, err := s.store.UpsertHostLink(ctx, model.HostPayloadLink{
		HostID: host.ID, PayloadID: issued.PayloadID, CampaignID: issued.CampaignID,
		TargetID: issued.TargetID, TargetLabel: issued.TargetLabel,
		FirstSeenAt: now, LastSeenAt: now, CheckinCount: 1,
	})
	if err != nil {
		return model.Host{}, false, err
	}
	return host, first, nil
}
