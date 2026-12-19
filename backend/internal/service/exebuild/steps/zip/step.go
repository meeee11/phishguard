package zip

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/alexmullins/zip"

	"fishtool/internal/service/exebuild"
)

const maxZipPasswordLen = 256

var Def exebuild.StepDefinition = exebuild.DefSpec{
	DefName:   "zip",
	DefLabel:  "ZIP 打包",
	DefDesc:   "将 EXE 打包为 ZIP 归档，可捆绑其他文件",
	DefSchema: json.RawMessage(`{"type":"object","properties":{"output_name":{"type":"string","title":"压缩包文件名","description":"外层 ZIP 文件名；未填时根据当前 EXE 文件名生成"},"exe_name":{"type":"string","title":"包内 EXE 文件名","description":"ZIP 内 EXE 条目名；未填时使用当前 EXE 文件名"},"password":{"type":"string","title":"ZIP 密码","description":"以 WinZip AES-256 加密压缩包（7-Zip / WinRAR 均可解压）；留空则不加密"},"bundle_files":{"type":"array","title":"捆绑文件","description":"与 EXE 一起打包的附加文件（如诱饵 PDF、文档等）","items":{"type":"string","format":"attachment"}}}}`),
	NewStep: func(params json.RawMessage) (exebuild.Step, error) {
		var cfg zipConfig
		if err := exebuild.UnmarshalStepParams("zip", params, &cfg); err != nil {
			return nil, err
		}
		return &step{cfg: cfg}, nil
	},
}

type zipConfig struct {
	OutputName  string   `json:"output_name"`
	EXEName     string   `json:"exe_name"`
	Password    string   `json:"password"`
	BundleFiles []string `json:"bundle_files"`
}

type step struct {
	exebuild.BaseStep
	cfg zipConfig
}

func (*step) Name() string          { return "zip" }
func (*step) Stage() exebuild.Stage { return exebuild.StagePackage }
func (*step) Priority() int         { return 900 }

func (s *step) Validate(ctx exebuild.StepContext) error {
	if len(s.cfg.BundleFiles) > 0 && ctx.Attachments == nil {
		return fmt.Errorf("bundle files configured but attachment resolver not available")
	}
	if len(s.cfg.Password) > maxZipPasswordLen {
		return fmt.Errorf("zip password too long (max %d characters)", maxZipPasswordLen)
	}
	return nil
}

func (s *step) Transform(ctx exebuild.StepContext, input exebuild.Artifact) (exebuild.Artifact, error) {
	exeName := EXEFileName(firstNonEmpty(s.cfg.EXEName, input.Filename, "beacon.exe"))
	var buf bytes.Buffer
	buf.Grow(len(input.Data)/2 + 4096)
	w := zip.NewWriter(&buf)

	addEntry := func(name string, data []byte) error {
		fh := &zip.FileHeader{Name: name, Method: zip.Deflate}
		if utf8.ValidString(name) {
			fh.Flags |= 0x800
		}
		if s.cfg.Password != "" {
			fh.SetPassword(s.cfg.Password)
		}
		f, err := w.CreateHeader(fh)
		if err != nil {
			return fmt.Errorf("create zip entry %q: %w", name, err)
		}
		if _, err := io.Copy(f, bytes.NewReader(data)); err != nil {
			return fmt.Errorf("write zip entry %q: %w", name, err)
		}
		return nil
	}

	if err := addEntry(exeName, input.Data); err != nil {
		w.Close()
		return input, err
	}
	for _, attID := range s.cfg.BundleFiles {
		if attID == "" {
			continue
		}
		if ctx.Attachments == nil {
			w.Close()
			return input, fmt.Errorf("bundle attachment resolver not configured")
		}
		data, name, err := ctx.Attachments(attID)
		if err != nil {
			w.Close()
			return input, fmt.Errorf("resolve bundle attachment %q: %w", attID, err)
		}
		if len(data) == 0 {
			continue
		}
		entryName, err := safeArchiveEntry(name, "attachment.bin")
		if err != nil {
			w.Close()
			return input, fmt.Errorf("bundle attachment %q filename: %w", attID, err)
		}
		if err := addEntry(entryName, data); err != nil {
			w.Close()
			return input, err
		}
	}
	if err := w.Close(); err != nil {
		return input, fmt.Errorf("close zip: %w", err)
	}
	out := input
	out.Data = buf.Bytes()
	return out, nil
}

func (s *step) OutputName(current string) string {
	return ZipFileName(firstNonEmpty(s.cfg.OutputName, current, "beacon.exe"))
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func RegisterInto(svc *exebuild.Service) { svc.RegisterDefinition(Def) }

func ZipFileName(name string) string {
	name, _ = safeArchiveEntry(name, "beacon.exe")
	if idx := strings.LastIndexByte(name, '.'); idx > 0 {
		return name[:idx] + ".zip"
	}
	return name + ".zip"
}

func EXEFileName(name string) string {
	name, _ = safeArchiveEntry(name, "beacon.exe")
	ext := filepath.Ext(name)
	if ext == "" {
		return name + ".exe"
	}
	if strings.EqualFold(ext, ".exe") {
		return name
	}
	return strings.TrimSuffix(name, ext) + ".exe"
}

func safeArchiveEntry(name, fallback string) (string, error) {
	name = strings.TrimRight(strings.TrimSpace(path.Base(strings.ReplaceAll(name, `\`, "/"))), ". ")
	name = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		if strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, name)
	name = strings.TrimSpace(strings.TrimRight(name, ". "))
	if name == "" || name == "." || name == ".." {
		name = strings.TrimSpace(strings.TrimRight(fallback, ". "))
	}
	if name == "" || name == "." || name == ".." {
		return "", fmt.Errorf("invalid archive entry name")
	}
	if runes := []rune(name); len(runes) > 255 {
		return string(runes[:255]), nil
	}
	return name, nil
}
