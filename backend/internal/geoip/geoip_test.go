package geoip

import (
	"bytes"
	"encoding/binary"
	"net/netip"
	"sync"
	"testing"
)

func buildTestXDBv4(t *testing.T, startIP, endIP, region string) []byte {
	t.Helper()
	reg := []byte(region)
	regOff := uint32(xdbMinFileBytes)
	segOff := regOff + uint32(len(reg))
	buf := make([]byte, segOff+xdbIPv4SegSize)

	binary.LittleEndian.PutUint16(buf[0:2], xdbStructure20)
	binary.LittleEndian.PutUint16(buf[2:4], xdbVectorIndexPol)
	binary.LittleEndian.PutUint32(buf[4:8], 1_700_000_000)
	binary.LittleEndian.PutUint32(buf[8:12], segOff)
	binary.LittleEndian.PutUint32(buf[12:16], segOff)

	s4 := netip.MustParseAddr(startIP).As4()
	e4 := netip.MustParseAddr(endIP).As4()
	viOff := xdbHeaderLen + ((int(s4[0])<<8 | int(s4[1])) << 3)
	binary.LittleEndian.PutUint32(buf[viOff:viOff+4], segOff)
	binary.LittleEndian.PutUint32(buf[viOff+4:viOff+8], segOff)

	copy(buf[regOff:], reg)
	binary.LittleEndian.PutUint32(buf[segOff:segOff+4], binary.BigEndian.Uint32(s4[:]))
	binary.LittleEndian.PutUint32(buf[segOff+4:segOff+8], binary.BigEndian.Uint32(e4[:]))
	binary.LittleEndian.PutUint16(buf[segOff+8:segOff+10], uint16(len(reg)))
	binary.LittleEndian.PutUint32(buf[segOff+10:segOff+14], regOff)
	return buf
}

func buildTestXDBv6(t *testing.T, startIP, endIP, region string) []byte {
	t.Helper()
	reg := []byte(region)
	regOff := uint32(xdbMinFileBytes)
	segOff := regOff + uint32(len(reg))
	buf := make([]byte, segOff+xdbIPv6SegSize)

	binary.LittleEndian.PutUint16(buf[0:2], xdbStructure30)
	binary.LittleEndian.PutUint16(buf[2:4], xdbVectorIndexPol)
	binary.LittleEndian.PutUint32(buf[4:8], 1_700_000_000)
	binary.LittleEndian.PutUint32(buf[8:12], segOff)
	binary.LittleEndian.PutUint32(buf[12:16], segOff)
	binary.LittleEndian.PutUint16(buf[16:18], xdbIPv6Version)

	s16 := netip.MustParseAddr(startIP).As16()
	e16 := netip.MustParseAddr(endIP).As16()
	viOff := xdbHeaderLen + ((int(s16[0])<<8 | int(s16[1])) << 3)
	binary.LittleEndian.PutUint32(buf[viOff:viOff+4], segOff)
	binary.LittleEndian.PutUint32(buf[viOff+4:viOff+8], segOff)

	copy(buf[regOff:], reg)
	copy(buf[segOff:segOff+16], s16[:])
	copy(buf[segOff+16:segOff+32], e16[:])
	binary.LittleEndian.PutUint16(buf[segOff+32:segOff+34], uint16(len(reg)))
	binary.LittleEndian.PutUint32(buf[segOff+34:segOff+38], regOff)
	return buf
}

func TestVectorIndexReadAtLookupHotSwapAndRemove(t *testing.T) {
	svc := New(t.TempDir())
	defer svc.Close()

	// Install IPv4 + IPv6 databases and verify ReadAt lookups concurrently.
	v4 := buildTestXDBv4(t, "223.5.0.0", "223.5.255.255", "中国|浙江省|杭州市|阿里DNS")
	if info, err := svc.InstallUpload(bytes.NewReader(v4)); err != nil || !info.Installed || info.IPVersion != 4 {
		t.Fatalf("InstallUpload v4: info=%+v err=%v", info, err)
	}
	v6 := buildTestXDBv6(t, "2400:3200::", "2400:3200::ffff", "中国|北京市|北京市|电信")
	if info, err := svc.InstallUpload(bytes.NewReader(v6)); err != nil || !info.Installed || info.IPVersion != 6 {
		t.Fatalf("InstallUpload v6: info=%+v err=%v", info, err)
	}

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 20 {
				if loc := svc.Lookup("223.5.5.5"); loc.City != "杭州市" || loc.Province != "浙江省" {
					t.Errorf("v4 lookup got %+v", loc)
				}
				if loc := svc.Lookup("2400:3200::1"); loc.Province != "北京市" {
					t.Errorf("v6 lookup got %+v", loc)
				}
			}
		}()
	}
	wg.Wait()

	// Hot-replace IPv4 file while open (verifies Windows-safe handle close before os.Rename).
	v4Updated := buildTestXDBv4(t, "223.5.0.0", "223.5.255.255", "中国|上海市|上海市|联通")
	if _, err := svc.InstallUpload(bytes.NewReader(v4Updated)); err != nil {
		t.Fatalf("hot-replace v4 failed: %v", err)
	}
	if loc := svc.Lookup("223.5.5.5"); loc.City != "上海市" {
		t.Fatalf("post-replace lookup = %+v, want 上海市", loc)
	}

	// Remove active DB files (verifies Windows-safe handle close before os.Remove).
	if err := svc.Remove("all"); err != nil {
		t.Fatalf("Remove(all): %v", err)
	}
	if st := svc.Status(); st.Installed || st.V4.Installed || st.V6.Installed {
		t.Fatalf("expected uninstalled status, got %+v", st)
	}
	if loc := svc.Lookup("223.5.5.5"); loc.Display != "" {
		t.Fatalf("post-remove lookup = %+v, want empty", loc)
	}
}

func TestIntranetZonesLongestPrefixMatchAndValidation(t *testing.T) {
	svc := New(t.TempDir())
	defer svc.Close()

	zones, err := svc.SetIntranetZones([]IntranetZone{
		{CIDR: "10.20.0.0/16", Label: "北京总部园区"},
		{CIDR: "10.20.14.5/24", Label: "北京总部 · 研发办公网"},
		{CIDR: "10.20.14.99", Label: "研发核心跳板机"},
		{CIDR: "fd00:10:20::/48", Label: "上海研发 IPv6 专网"},
		{CIDR: "203.0.113.0/24", Label: "集团公网出口"},
	})
	if err != nil {
		t.Fatalf("SetIntranetZones: %v", err)
	}
	if len(zones) != 5 || zones[1].CIDR != "10.20.14.0/24" || zones[2].CIDR != "10.20.14.99/32" {
		t.Fatalf("normalized zones = %+v", zones)
	}
	if len(svc.Status().IntranetZones) != 5 {
		t.Fatalf("len(Status().IntranetZones) = %d, want 5", len(svc.Status().IntranetZones))
	}

	// Longest-prefix match: /32 > /24 > /16 > generic LAN
	if loc := svc.Lookup("10.20.14.99"); loc.Zone != "研发核心跳板机" || !loc.Private {
		t.Fatalf("/32 lookup = %+v", loc)
	}
	if loc := svc.Lookup("10.20.14.22"); loc.Zone != "北京总部 · 研发办公网" || loc.Display != "北京总部 · 研发办公网" || !loc.Private {
		t.Fatalf("/24 lookup = %+v", loc)
	}
	if loc := svc.Lookup("10.20.99.1"); loc.Zone != "北京总部园区" || !loc.Private {
		t.Fatalf("/16 lookup = %+v", loc)
	}
	if loc := svc.Lookup("10.99.1.1"); loc.Zone != "" || loc.Display != "内网" || !loc.Private {
		t.Fatalf("unmatched private lookup = %+v", loc)
	}
	if loc := svc.Lookup("fd00:10:20::42"); loc.Zone != "上海研发 IPv6 专网" || !loc.Private {
		t.Fatalf("v6 zone lookup = %+v", loc)
	}
	if loc := svc.Lookup("203.0.113.10"); loc.Zone != "集团公网出口" || loc.Private {
		t.Fatalf("public egress zone lookup = %+v", loc)
	}

	// Validation errors: duplicate canonical CIDR & invalid CIDR
	if _, err := svc.SetIntranetZones([]IntranetZone{{CIDR: "10.20.14.1/24", Label: "A"}, {CIDR: "10.20.14.2/24", Label: "B"}}); err == nil {
		t.Fatal("expected duplicate canonical CIDR error")
	}
	if _, err := svc.SetIntranetZones([]IntranetZone{{CIDR: "not-a-cidr", Label: "Bad"}}); err == nil {
		t.Fatal("expected invalid CIDR error")
	}
}
