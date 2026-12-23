package util

// LastIndexASCIIFold returns the last byte offset of lowerNeedle (lowercase
// ASCII) inside s without allocating a lowercased copy of s.
func LastIndexASCIIFold(s, lowerNeedle string) int {
	n := len(lowerNeedle)
	if n == 0 {
		return len(s)
	}
	if n > len(s) {
		return -1
	}
	firstLo := lowerNeedle[0]
	firstHi := firstLo
	if firstLo >= 'a' && firstLo <= 'z' {
		firstHi = firstLo - ('a' - 'A')
	}
	for i := len(s) - n; i >= 0; i-- {
		c := s[i]
		if c != firstLo && c != firstHi {
			continue
		}
		match := true
		for j := 1; j < n; j++ {
			b := s[i+j]
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if b != lowerNeedle[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

// InsertBeforeHTMLBodyEnd injects snippet before the last </body> (or </html>),
// or appends it if neither closing tag is present.
func InsertBeforeHTMLBodyEnd(doc, snippet string) string {
	if snippet == "" {
		return doc
	}
	idx := LastIndexASCIIFold(doc, "</body>")
	if idx == -1 {
		idx = LastIndexASCIIFold(doc, "</html>")
	}
	if idx == -1 {
		return doc + snippet
	}
	return doc[:idx] + snippet + doc[idx:]
}
