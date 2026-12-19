package sitehost

import (
	"net/http"
	"strings"
)

// scannerUAPatterns contains User-Agent substrings that match known security
// scanners, link previewers, and email protection services. Matching is
// case-insensitive and substring-based.
var scannerUAPatterns = []string{
	// Security scanners / vulnerability scanners
	"burpsuite", "nessus", "openvas", "nmap", "nikto",
	"acunetix", "appscan", "netsparker", "webinspect",
	"qualys", "rapid7", "metasploit",
	// Bot / crawler frameworks
	"zgrab", "masscan", "gobuster", "dirbuster",
	"wfuzz", "ffuf", "sqlmap", "hydra",
	// Email protection / link rewriting services
	"mimecast", "proofpoint", "barracuda", "symantec",
	"trend micro", "forcepoint", "fireeye", "microsoft defender",
	"o365 security", "exchange online protection",
	// URL scanning / sandbox services
	"urlscan", "virustotal", "any.run", "joesandbox",
	"cuckoo", "sandbox", "falcon-sandbox",
	// Link preview bots (Slack, Teams, Discord, etc.)
	"slackbot", "slack-imag", "discordbot", "telegrambot",
	"whatsapp", "facebookexternalhit", "twitterbot",
	"linkedinbot", "applebot", "googlebot",
	"bingbot", "duckduckbot", "yandexbot",
	// Email privacy proxies
	"pixelblock", "tracking", "email-privacy",
}

var (
	acAlphabet   [256]uint8
	acAlphaSize  int
	acNext       []uint16
	acMatchState []bool
)

func init() {
	var charToCls [256]uint8
	nextCls := uint8(1)
	for _, raw := range scannerUAPatterns {
		for _, b := range []byte(strings.ToLower(raw)) {
			if charToCls[b] == 0 {
				charToCls[b], nextCls = nextCls, nextCls+1
			}
		}
	}
	for c := range 256 {
		b := byte(c)
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		acAlphabet[c] = charToCls[b]
	}
	alpha := int(nextCls)
	acAlphaSize = alpha
	nextTbl, matchTbl, numStates := make([]uint16, alpha, 256*alpha), make([]bool, 1, 256), 1
	for _, raw := range scannerUAPatterns {
		cur := 0
		for _, b := range []byte(strings.ToLower(raw)) {
			idx := cur*alpha + int(acAlphabet[b])
			if nextTbl[idx] == 0 {
				nextTbl[idx], numStates = uint16(numStates), numStates+1
				nextTbl = append(nextTbl, make([]uint16, alpha)...)
				matchTbl = append(matchTbl, false)
			}
			cur = int(nextTbl[idx])
		}
		if cur != 0 {
			matchTbl[cur] = true
		}
	}
	fail, queue := make([]int, numStates), make([]int, 0, numStates)
	for cls := 1; cls < alpha; cls++ {
		if nxt := int(nextTbl[cls]); nxt != 0 {
			queue = append(queue, nxt)
		}
	}
	for head := 0; head < len(queue); head++ {
		u, f := queue[head], fail[queue[head]]
		matchTbl[u] = matchTbl[u] || matchTbl[f]
		for cls := range alpha {
			if v := int(nextTbl[u*alpha+cls]); v != 0 {
				fail[v] = int(nextTbl[f*alpha+cls])
				queue = append(queue, v)
			} else {
				nextTbl[u*alpha+cls] = nextTbl[f*alpha+cls]
			}
		}
	}
	acNext, acMatchState = nextTbl, matchTbl
}

type DetectScanResult struct {
	ScannerSuspected, InvalidTokenSuspected int
}

func detectSuspiciousActivity(r *http.Request) (res DetectScanResult) {
	ua := r.UserAgent()
	if ua != "" {
		next, match, alpha, state := acNext, acMatchState, acAlphaSize, 0
		for i := 0; i < len(ua); i++ {
			state = int(next[state*alpha+int(acAlphabet[ua[i]])])
			if match[state] {
				res.ScannerSuspected = 1
				break
			}
		}
	}
	if len(ua) < 10 || ((ua[0] <= ' ' || ua[len(ua)-1] <= ' ') && len(strings.TrimSpace(ua)) < 10) {
		res.InvalidTokenSuspected = 1
	}
	return res
}
