package rlo

import (
	"encoding/json"
	"fmt"
	"strings"

	"fishtool/internal/service/exebuild"
)

var Def exebuild.StepDefinition = exebuild.DefSpec{
	DefName:   "rlo",
	DefLabel:  "RLO 隐藏",
	DefDesc:   "利用 Unicode RLO 控制字符伪装文件扩展名，例如 .exe 显示为 .pdf",
	DefSchema: json.RawMessage(`{"type":"object","properties":{"display_ext":{"type":"string","title":"伪装扩展名","description":"用户看到的假扩展名（不含点号），例如 pdf、docx、jpg","default":"pdf"}}}`),
	NewStep: func(params json.RawMessage) (exebuild.Step, error) {
		var cfg struct {
			DisplayExt string `json:"display_ext"`
		}
		if err := exebuild.UnmarshalStepParams("rlo", params, &cfg); err != nil {
			return nil, err
		}
		ext := strings.TrimSpace(cfg.DisplayExt)
		if ext == "" {
			ext = "pdf"
		}
		if ext = strings.TrimLeft(ext, "."); ext == "" {
			return nil, fmt.Errorf("rlo: display_ext is empty after sanitize")
		}
		return &step{displayExt: ext}, nil
	},
}

type step struct {
	exebuild.BaseStep
	displayExt string
}

func (*step) Name() string          { return "rlo" }
func (*step) Stage() exebuild.Stage { return exebuild.StageTransform }
func (*step) Priority() int         { return 850 }

func (s *step) OutputName(current string) string {
	base := current
	if idx := strings.LastIndexByte(base, '.'); idx > 0 {
		base = base[:idx]
	}
	runes := []rune(s.displayExt)
	for i, j := 0, len(runes)-1; i < j; i, j = i+1, j-1 {
		runes[i], runes[j] = runes[j], runes[i]
	}
	return base + "\u202e" + string(runes) + ".exe"
}

func RegisterInto(svc *exebuild.Service) { svc.RegisterDefinition(Def) }
