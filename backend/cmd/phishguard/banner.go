package main

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"phishguard/internal/util"
	"phishguard/internal/version"
)

type bannerOptions struct {
	Scheme        string
	BindAddr      string
	AdminPath     string
	AdminUser     string
	AdminPassword string
	DataDir       string
	VersionLabel  string
	OwnsConsole   bool
	Color         bool
	AccessURLs    [][2]string
	HiddenLAN     int
}

type netIfaceInfo struct {
	Name  string
	Flags net.Flags
	IPs   []net.IP
}

var (
	// RFC 2544 benchmark range (198.18.0.0/15), widely used by Clash/Mihomo/sing-box TUN fake-IP.
	_, fakeIPRange, _ = net.ParseCIDR("198.18.0.0/15")
	// RFC 6598 CGNAT range (100.64.0.0/10), commonly used by Tailscale/ZeroTier/carrier overlays.
	_, cgnatRange, _ = net.ParseCIDR("100.64.0.0/10")

	virtualIfaceTokens = []string{
		"vmnet", "vmware", "virtualbox", "vbox", "vethernet", "hyper-v", "wsl",
		"docker", "br-", "veth", "virbr", "tailscale", "utun", "tun", "tap",
		"wg", "wireguard", "mihomo", "clash", "sing-box", "zerotier", "hamachi",
		"npcap", "teredo", "isatap", "loopback", "flannel", "cni", "podman",
		"meta", "wintun", "openvpn", "nordlynx",
	}
)

func isVirtualInterfaceName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return false
	}
	for _, tok := range virtualIfaceTokens {
		if strings.Contains(lower, tok) {
			return true
		}
	}
	return false
}

func isIPv6ULA(ip net.IP) bool {
	if ip == nil || ip.To4() != nil {
		return false
	}
	ip16 := ip.To16()
	return ip16 != nil && (ip16[0]&0xfe) == 0xfc
}

func detectPrimaryOutboundIPv4() net.IP {
	// UDP dial does not transmit packets; it asks the OS routing table for the default outbound IP.
	conn, err := net.Dial("udp4", "1.1.1.1:80")
	if err != nil {
		return nil
	}
	defer conn.Close()
	if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok && addr.IP != nil {
		if v4 := addr.IP.To4(); v4 != nil && !v4.IsLoopback() && !fakeIPRange.Contains(v4) {
			return v4
		}
	}
	return nil
}

func collectLocalIfaces() []netIfaceInfo {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	out := make([]netIfaceInfo, 0, len(ifaces))
	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		var ips []net.IP
		for _, a := range addrs {
			if ip, _, err := net.ParseCIDR(a.String()); err == nil && ip != nil {
				ips = append(ips, ip)
			}
		}
		out = append(out, netIfaceInfo{Name: iface.Name, Flags: iface.Flags, IPs: ips})
	}
	return out
}

func selectLANIPs(ifaces []netIfaceInfo, primaryIP net.IP, maxShow int) ([]net.IP, int) {
	if maxShow <= 0 {
		maxShow = 3
	}
	var primaryV4 []net.IP
	var privateV4 []net.IP
	var otherV4 []net.IP
	var globalV6 []net.IP
	seen := make(map[string]struct{})

	primaryKey := ""
	if primaryIP != nil {
		if v4 := primaryIP.To4(); v4 != nil && !v4.IsLoopback() && !fakeIPRange.Contains(v4) {
			primaryKey = v4.String()
		}
	}

	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagPointToPoint != 0 {
			continue
		}
		if isVirtualInterfaceName(iface.Name) {
			continue
		}
		for _, raw := range iface.IPs {
			if raw == nil || !raw.IsGlobalUnicast() || raw.IsLoopback() || raw.IsLinkLocalUnicast() {
				continue
			}
			if v4 := raw.To4(); v4 != nil {
				if fakeIPRange.Contains(v4) || cgnatRange.Contains(v4) {
					continue
				}
				key := v4.String()
				if _, dup := seen[key]; dup {
					continue
				}
				seen[key] = struct{}{}
				switch {
				case key == primaryKey:
					primaryV4 = append(primaryV4, v4)
				case v4.IsPrivate():
					privateV4 = append(privateV4, v4)
				default:
					otherV4 = append(otherV4, v4)
				}
				continue
			}
			if isIPv6ULA(raw) {
				continue
			}
			key := raw.String()
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			globalV6 = append(globalV6, raw)
		}
	}

	candidates := make([]net.IP, 0, len(primaryV4)+len(privateV4)+len(otherV4))
	candidates = append(candidates, primaryV4...)
	candidates = append(candidates, privateV4...)
	candidates = append(candidates, otherV4...)
	if len(candidates) == 0 && len(globalV6) > 0 {
		candidates = append(candidates, globalV6[0])
	}
	if len(candidates) <= maxShow {
		return candidates, 0
	}
	return candidates[:maxShow], len(candidates) - maxShow
}

func buildAccessURLs(scheme, addr, adminPath string) ([][2]string, int) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return [][2]string{{"地址 Address", fmt.Sprintf("%s://%s%s/", scheme, addr, adminPath)}}, 0
	}
	if host == "0.0.0.0" || host == "::" || host == "" {
		urls := [][2]string{
			{"本机 Local", fmt.Sprintf("%s://%s%s/", scheme, net.JoinHostPort("127.0.0.1", port), adminPath)},
		}
		lanIPs, hidden := selectLANIPs(collectLocalIfaces(), detectPrimaryOutboundIPv4(), 2)
		for _, ip := range lanIPs {
			urls = append(urls, [2]string{"局域网 LAN", fmt.Sprintf("%s://%s%s/", scheme, net.JoinHostPort(ip.String(), port), adminPath)})
		}
		return urls, hidden
	}
	return [][2]string{
		{"地址 Address", fmt.Sprintf("%s://%s%s/", scheme, net.JoinHostPort(strings.Trim(host, "[]"), port), adminPath)},
	}, 0
}

// displayWidth computes monospace terminal cell width (CJK/fullwidth = 2, ANSI escapes = 0).
func displayWidth(s string) int {
	w := 0
	inEsc := false
	for _, r := range s {
		if inEsc {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
				inEsc = false
			}
			continue
		}
		if r == '\033' {
			inEsc = true
			continue
		}
		if isWideRune(r) {
			w += 2
		} else {
			w++
		}
	}
	return w
}

func isWideRune(r rune) bool {
	if r < 0x1100 {
		return false
	}
	return unicode.Is(unicode.Han, r) ||
		unicode.Is(unicode.Hangul, r) ||
		unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) ||
		(r >= 0x3000 && r <= 0x303F) ||
		(r >= 0xFF01 && r <= 0xFF60) ||
		(r >= 0xFFE0 && r <= 0xFFE6)
}

func padRightDisplay(s string, width int) string {
	pad := width - displayWidth(s)
	if pad <= 0 {
		return s
	}
	return s + strings.Repeat(" ", pad)
}

func renderStartupBanner(opts bannerOptions) string {
	var (
		cBrand  = ""
		cBorder = ""
		cDim    = ""
		cBold   = ""
		cGreen  = ""
		cYellow = ""
		cURL    = ""
		cReset  = ""
	)
	if opts.Color {
		cBrand = "\033[1;36m"
		cBorder = "\033[36m"
		cDim = "\033[2m"
		cBold = "\033[1m"
		cGreen = "\033[1;32m"
		cYellow = "\033[1;33m"
		cURL = "\033[36m"
		cReset = "\033[0m"
	}

	const labelWidth = 16
	titleLeft := fmt.Sprintf("%sPHISHGUARD%s  %s%s%s", cBrand, cReset, cDim, opts.VersionLabel, cReset)
	titleRight := fmt.Sprintf("%s● RUNNING%s", cGreen, cReset)
	subtitle := fmt.Sprintf("%s企业钓鱼演练与安全意识培训平台 · Enterprise Phishing Drill Platform%s", cDim, cReset)

	innerWidth := 74
	if need := displayWidth(titleLeft) + 4 + displayWidth(titleRight) + 4; need > innerWidth {
		innerWidth = need
	}
	if need := displayWidth(subtitle) + 4; need > innerWidth {
		innerWidth = need
	}

	topBorder := "  " + cBorder + "╭" + strings.Repeat("─", innerWidth) + "╮" + cReset
	botBorder := "  " + cBorder + "╰" + strings.Repeat("─", innerWidth) + "╯" + cReset
	rowSplit := func(left, right string) string {
		gap := innerWidth - 4 - displayWidth(left) - displayWidth(right)
		if gap < 1 {
			gap = 1
		}
		return "  " + cBorder + "│" + cReset + "  " + left + strings.Repeat(" ", gap) + right + "  " + cBorder + "│" + cReset
	}
	rowLeft := func(text string) string {
		gap := innerWidth - 4 - displayWidth(text)
		if gap < 0 {
			gap = 0
		}
		return "  " + cBorder + "│" + cReset + "  " + text + strings.Repeat(" ", gap) + "  " + cBorder + "│" + cReset
	}
	kv := func(label, val string) string {
		return "    " + cDim + padRightDisplay(label, labelWidth) + cReset + val
	}

	var b strings.Builder
	b.WriteByte('\n')
	b.WriteString(topBorder + "\n")
	b.WriteString(rowSplit(titleLeft, titleRight) + "\n")
	b.WriteString(rowLeft(subtitle) + "\n")
	b.WriteString(botBorder + "\n\n")

	b.WriteString("  " + cBold + "管理控制台" + cReset + " " + cDim + "Console" + cReset + "\n")
	for _, u := range opts.AccessURLs {
		b.WriteString(kv(u[0], cURL+u[1]+cReset) + "\n")
	}
	if opts.HiddenLAN > 0 {
		b.WriteString(kv("", cDim+fmt.Sprintf("+%d 个其他网卡地址已折叠", opts.HiddenLAN)+cReset) + "\n")
	}

	if opts.AdminPassword != "" {
		b.WriteByte('\n')
		b.WriteString("  " + cBold + "首次运行凭据" + cReset + " " + cDim + "Credentials" + cReset + "  " + cYellow + "仅显示一次，请立即保存" + cReset + "\n")
		b.WriteString(kv("用户名 User", cGreen+opts.AdminUser+cReset) + "\n")
		b.WriteString(kv("密码 Password", cGreen+opts.AdminPassword+cReset) + "\n")
	} else {
		b.WriteByte('\n')
		b.WriteString("  " + cBold + "管理员账号" + cReset + " " + cDim + "Account" + cReset + "\n")
		b.WriteString(kv("当前用户 User", cGreen+opts.AdminUser+cReset) + "\n")
	}

	b.WriteByte('\n')
	b.WriteString("  " + cBold + "运行环境" + cReset + " " + cDim + "Runtime" + cReset + "\n")
	b.WriteString(kv("数据目录 Data", filepath.Clean(opts.DataDir)) + "\n")
	b.WriteString(kv("监听地址 Bind", fmt.Sprintf("%s %s(%s)%s", opts.BindAddr, cDim, strings.ToUpper(opts.Scheme), cReset)) + "\n")

	b.WriteByte('\n')
	b.WriteString("  " + cYellow + "!" + cReset + " " + cDim + "仅限合法授权的企业安全培训与钓鱼演练，严禁用于未授权用途。" + cReset + "\n")
	b.WriteString("    " + cDim + "For AUTHORIZED enterprise security training & drills ONLY." + cReset + "\n\n")

	b.WriteString("  " + cDim + strings.Repeat("─", innerWidth+2) + cReset + "\n")
	if opts.OwnsConsole {
		b.WriteString("  " + cDim + "Ctrl+C 退出  ·  Enter 隐藏至后台  ·  关闭窗口不影响后台运行" + cReset + "\n\n")
	} else {
		b.WriteString("  " + cDim + "按 Ctrl+C 停止服务 · Press Ctrl+C to stop" + cReset + "\n\n")
	}
	return b.String()
}

func printStartupBanner(scheme, addr, adminPath, adminUser, adminPassword, dataDir string) {
	verLabel := version.Get().BannerLabel()
	util.SetConsoleTitle(fmt.Sprintf("PHISHGUARD %s — Admin Console", verLabel))
	urls, hidden := buildAccessURLs(scheme, addr, adminPath)
	out := renderStartupBanner(bannerOptions{
		Scheme:        scheme,
		BindAddr:      addr,
		AdminPath:     adminPath,
		AdminUser:     adminUser,
		AdminPassword: adminPassword,
		DataDir:       dataDir,
		VersionLabel:  verLabel,
		OwnsConsole:   util.OwnsConsole(),
		Color:         util.SupportsANSI(os.Stderr),
		AccessURLs:    urls,
		HiddenLAN:     hidden,
	})
	fmt.Fprint(os.Stderr, out)
	logger.Infof("PHISHGUARD %s started (admin user=%s, data_dir=%s; credentials and admin path printed to stderr only)",
		verLabel, adminUser, filepath.Clean(dataDir))
}
