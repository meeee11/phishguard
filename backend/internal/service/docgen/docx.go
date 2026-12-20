package docgen

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"

	domainatt "fishtool/internal/domain/attachment"
	"fishtool/internal/service/mailer"
	"fishtool/pkg/qrcode"
)

const ContentTypeDocx = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"

type docxEntry struct {
	name     string
	method   uint16
	data     []byte
	isXML    bool
	isRels   bool
	isQRSlot bool
}

type compiledDocx struct {
	entries []docxEntry
	spec    domainatt.DocxTemplateSpec
}

var (
	reParagraph       = regexp.MustCompile(`(?s)<w:p\b[^>]*>.*?</w:p>`)
	reTextNode        = regexp.MustCompile(`(?s)(<w:t\b[^>]*>)(.*?)(</w:t>)`)
	reVarToken        = regexp.MustCompile(`\{\{\.([A-Za-z0-9_]+)\}\}`)
	reEncodedVarToken = regexp.MustCompile(`(?i)(?:https?://)?%7b%7b\.([A-Za-z0-9_]+)%7d%7d`)
	reRawPrefixedURL  = regexp.MustCompile(`(?i)https?://\{\{\.(ClickURL|QRCodeURL|TrackingBaseURL)\}\}`)
	reDrawingBlock    = regexp.MustCompile(`(?s)<w:drawing\b.*?</w:drawing>`)
	reDocPrQR         = regexp.MustCompile(`(?i)<wp:docPr\b[^>]*(?:descr|title|name)="[^"]*(?:\{\{\.QRCode\}\}|qrcode|qr_placeholder)[^"]*"`)
	reBlipEmbed       = regexp.MustCompile(`r:embed="([^"]+)"`)
	reRelTag          = regexp.MustCompile(`<Relationship\b[^>]+>`)
	reRelID           = regexp.MustCompile(`\bId="([^"]+)"`)
	reRelTarget       = regexp.MustCompile(`\bTarget="([^"]+)"`)
)

// InspectDocx validates an uploaded .docx file and reports detected placeholders and QR image slots.
func InspectDocx(data []byte) (domainatt.DocxTemplateSpec, error) {
	cd, err := compileDocx(data)
	if err != nil {
		return domainatt.DocxTemplateSpec{}, err
	}
	return cd.spec, nil
}

func compileDocx(data []byte) (*compiledDocx, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("无效的 DOCX 压缩包: %w", err)
	}
	const (
		maxDocxEntries    = 512
		maxDocxEntryBytes = 16 << 20
		maxDocxTotalBytes = 64 << 20
	)
	if len(zr.File) > maxDocxEntries {
		return nil, fmt.Errorf("DOCX 条目过多（%d > %d）", len(zr.File), maxDocxEntries)
	}
	hasDocXML := false
	rawEntries := make([]docxEntry, 0, len(zr.File))
	relsTargets := map[string]map[string]string{} // rels path -> rId -> Target
	var totalUncompressed int64

	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("读取 DOCX 条目 %s 失败: %w", f.Name, err)
		}
		b, err := io.ReadAll(io.LimitReader(rc, maxDocxEntryBytes+1))
		_ = rc.Close()
		if err != nil {
			return nil, fmt.Errorf("解压 DOCX 条目 %s 失败: %w", f.Name, err)
		}
		if len(b) > maxDocxEntryBytes {
			return nil, fmt.Errorf("DOCX 条目 %s 解压后超过 %d MiB 限制", f.Name, maxDocxEntryBytes>>20)
		}
		totalUncompressed += int64(len(b))
		if totalUncompressed > maxDocxTotalBytes {
			return nil, fmt.Errorf("DOCX 总解压体积超过 %d MiB 限制", maxDocxTotalBytes>>20)
		}
		lower := strings.ToLower(f.Name)
		if lower == "word/document.xml" {
			hasDocXML = true
		}
		isWordXML := strings.HasPrefix(lower, "word/") && strings.HasSuffix(lower, ".xml") && !strings.Contains(lower, "_rels/")
		isRels := strings.HasPrefix(lower, "word/") && strings.Contains(lower, "/_rels/") && strings.HasSuffix(lower, ".rels")
		if isWordXML {
			b = coalesceDocxPlaceholders(b)
		} else if isRels {
			b = normalizeRelsPlaceholders(b)
			relsTargets[lower] = parseRelsMap(b)
		}
		rawEntries = append(rawEntries, docxEntry{
			name: f.Name, method: f.Method, data: b, isXML: isWordXML, isRels: isRels,
		})
	}
	if !hasDocXML {
		return nil, errors.New("文件缺少 word/document.xml，不是有效的 DOCX 文档")
	}

	// Identify QR image replacement slots from:
	// 1. Drawing alt-text/title containing {{.QRCode}} / qrcode / qr_placeholder
	// 2. Any word/media/* filename containing "qr" (e.g. qr_placeholder.png)
	qrMediaSet := map[string]bool{}
	for _, ent := range rawEntries {
		lower := strings.ToLower(ent.name)
		if strings.HasPrefix(lower, "word/media/") && strings.HasSuffix(lower, ".png") && strings.Contains(strings.ToLower(path.Base(ent.name)), "qr") {
			qrMediaSet[lower] = true
		}
		if !ent.isXML {
			continue
		}
		partDir := path.Dir(lower)
		relsPath := partDir + "/_rels/" + path.Base(lower) + ".rels"
		relMap := relsTargets[relsPath]
		if len(relMap) == 0 {
			continue
		}
		for _, drawing := range reDrawingBlock.FindAll(ent.data, -1) {
			if !reDocPrQR.Match(drawing) {
				continue
			}
			for _, m := range reBlipEmbed.FindAllSubmatch(drawing, -1) {
				if tgt, ok := relMap[string(m[1])]; ok {
					var resolved string
					if strings.HasPrefix(tgt, "/") {
						resolved = strings.ToLower(path.Clean(strings.TrimPrefix(tgt, "/")))
					} else {
						resolved = strings.ToLower(path.Clean(partDir + "/" + tgt))
					}
					qrMediaSet[resolved] = true
				}
			}
		}
	}

	varSet := map[string]bool{}
	hasClick, hasQRVar := false, false
	var qrPaths []string
	for i := range rawEntries {
		ent := &rawEntries[i]
		lower := strings.ToLower(ent.name)
		if qrMediaSet[lower] {
			ent.isQRSlot = true
			qrPaths = append(qrPaths, ent.name)
		}
		if ent.isXML || ent.isRels {
			for _, m := range reVarToken.FindAllSubmatch(ent.data, -1) {
				name := string(m[1])
				varSet[name] = true
				if name == "ClickURL" || name == "ClickToken" || strings.HasPrefix(name, "Click") {
					hasClick = true
				}
				if name == "QRCodeURL" || name == "QRURL" || strings.HasPrefix(name, "QRCode") {
					hasQRVar = true
				}
			}
		}
	}
	vars := make([]string, 0, len(varSet))
	for k := range varSet {
		vars = append(vars, k)
	}
	slices.Sort(vars)
	slices.Sort(qrPaths)

	return &compiledDocx{
		entries: rawEntries,
		spec: domainatt.DocxTemplateSpec{
			DetectedVars: vars,
			HasClickLink: hasClick,
			HasQRSlot:    len(qrPaths) > 0 || hasQRVar,
			QRMediaPaths: qrPaths,
		},
	}, nil
}

// coalesceDocxPlaceholders repairs Word's tendency to split "{{.ClickURL}}" across adjacent <w:t> runs.
func coalesceDocxPlaceholders(xmlBytes []byte) []byte {
	if !bytes.ContainsRune(xmlBytes, '{') {
		return xmlBytes
	}
	return reParagraph.ReplaceAllFunc(xmlBytes, func(para []byte) []byte {
		if !bytes.ContainsRune(para, '{') {
			return para
		}
		locs := reTextNode.FindAllSubmatchIndex(para, -1)
		if len(locs) < 2 {
			return para
		}
		texts := make([]string, len(locs))
		var full strings.Builder
		for i, loc := range locs {
			texts[i] = string(para[loc[4]:loc[5]])
			full.WriteString(texts[i])
		}
		fullStr := full.String()
		if !strings.Contains(fullStr, "{{.") {
			return para
		}
		// If Word split '{' and '{' (or '}' and '}') across runs, collapse the paragraph text
		// into the first non-empty <w:t> node when any split placeholder spans multiple runs.
		changed := false
		for i := 0; i < len(texts); i++ {
			for {
				openIdx := strings.LastIndex(texts[i], "{{")
				if (openIdx < 0 || strings.Contains(texts[i][openIdx:], "}}")) &&
					strings.HasSuffix(texts[i], "{") && i+1 < len(texts) && strings.HasPrefix(texts[i+1], "{") {
					texts[i] += "{"
					texts[i+1] = texts[i+1][1:]
					openIdx = len(texts[i]) - 2
					changed = true
				}
				if openIdx < 0 || strings.Contains(texts[i][openIdx:], "}}") {
					break
				}
				j := i + 1
				var merged strings.Builder
				merged.WriteString(texts[i])
				closed := false
				for j < len(texts) {
					prevEndsBrace := strings.HasSuffix(merged.String(), "}")
					if prevEndsBrace && strings.HasPrefix(texts[j], "}") {
						merged.WriteByte('}')
						texts[j] = texts[j][1:]
						closed = true
						break
					}
					if endIdx := strings.Index(texts[j], "}}"); endIdx >= 0 {
						merged.WriteString(texts[j][:endIdx+2])
						texts[j] = texts[j][endIdx+2:]
						closed = true
						break
					}
					merged.WriteString(texts[j])
					texts[j] = ""
					j++
				}
				if !closed {
					break
				}
				texts[i] = merged.String()
				changed = true
			}
		}
		if !changed {
			return para
		}
		var out bytes.Buffer
		out.Grow(len(para))
		cursor := 0
		for i, loc := range locs {
			out.Write(para[cursor:loc[4]])
			out.WriteString(texts[i])
			cursor = loc[5]
		}
		out.Write(para[cursor:])
		return out.Bytes()
	})
}

func normalizeRelsPlaceholders(b []byte) []byte {
	// Word encodes "{{.ClickURL}}" as "%7B%7B.ClickURL%7D%7D" and may prepend "http://" and append "/".
	s := reEncodedVarToken.ReplaceAllString(string(b), "{{.$1}}")
	s = reRawPrefixedURL.ReplaceAllString(s, "{{.$1}}")
	s = strings.ReplaceAll(s, "{{.ClickURL}}/\"", "{{.ClickURL}}\"")
	s = strings.ReplaceAll(s, "{{.QRCodeURL}}/\"", "{{.QRCodeURL}}\"")
	s = strings.ReplaceAll(s, "{{.QRURL}}/\"", "{{.QRURL}}\"")
	return []byte(s)
}

func parseRelsMap(b []byte) map[string]string {
	out := map[string]string{}
	for _, tag := range reRelTag.FindAll(b, -1) {
		idM := reRelID.FindSubmatch(tag)
		tgtM := reRelTarget.FindSubmatch(tag)
		if len(idM) == 2 && len(tgtM) == 2 {
			out[string(idM[1])] = string(tgtM[1])
		}
	}
	return out
}

func xmlEscape(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		// Strip illegal XML 1.0 control characters.
		if (r < 0x20 && r != '\t' && r != '\n' && r != '\r') || r == 0x7f || r == 0xFFFE || r == 0xFFFF {
			continue
		}
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		case '\'':
			b.WriteString("&apos;")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func renderDocx(filename string, cd *compiledDocx, vars RenderVars) (RenderResult, error) {
	if cd == nil {
		return RenderResult{}, errors.New("docx template not compiled")
	}
	rawVars := vars.mapValues()
	xmlVars := make(map[string]string, len(rawVars))
	for k, v := range rawVars {
		xmlVars[k] = xmlEscape(v)
	}
	var qrPNG []byte
	if cd.spec.HasQRSlot && strings.TrimSpace(vars.QRURL) != "" {
		png, err := qrcode.EncodePNG(strings.TrimSpace(vars.QRURL), qrcode.LevelM, 8)
		if err != nil {
			return RenderResult{}, fmt.Errorf("生成 DOCX 二维码失败: %w", err)
		}
		qrPNG = png
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, ent := range cd.entries {
		hdr := &zip.FileHeader{Name: ent.name, Method: ent.method}
		if hdr.Method == 0 {
			hdr.Method = zip.Deflate
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return RenderResult{}, fmt.Errorf("写入 DOCX 条目 %s 失败: %w", ent.name, err)
		}
		payload := ent.data
		switch {
		case ent.isQRSlot && len(qrPNG) > 0:
			payload = qrPNG
		case ent.isXML || ent.isRels:
			if bytes.Contains(payload, []byte("{{.")) {
				payload = []byte(mailer.ReplaceVars(string(payload), xmlVars))
			}
		}
		if _, err := w.Write(payload); err != nil {
			return RenderResult{}, fmt.Errorf("写出 DOCX 数据 %s 失败: %w", ent.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		return RenderResult{}, fmt.Errorf("封包 DOCX 失败: %w", err)
	}
	return RenderResult{
		Filename:    ensureFilenameExt(filename, ".docx"),
		ContentType: ContentTypeDocx,
		Data:        buf.Bytes(),
	}, nil
}
