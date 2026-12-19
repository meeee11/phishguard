package icon

import (
	"encoding/json"
	"fmt"

	"fishtool/internal/service/exebuild"
)

var Def exebuild.StepDefinition = exebuild.DefSpec{
	DefName:   "icon",
	DefLabel:  "替换图标",
	DefDesc:   "替换 EXE 的图标资源，伪装文件类型",
	DefSchema: json.RawMessage(`{"type":"object","properties":{"icon_attachment_id":{"type":"string","title":"图标文件","format":"attachment","description":"选择已上传的 ICO 图标文件"}}}`),
	NewStep: func(params json.RawMessage) (exebuild.Step, error) {
		var cfg struct {
			ID string `json:"icon_attachment_id"`
		}
		if err := exebuild.UnmarshalStepParams("icon", params, &cfg); err != nil {
			return nil, err
		}
		return &step{iconID: cfg.ID}, nil
	},
}

type step struct {
	exebuild.BaseStep
	iconID string
}

func (*step) Name() string               { return "icon" }
func (*step) Stage() exebuild.Stage      { return exebuild.StageTransform }
func (*step) Priority() int              { return 310 }
func (*step) Phase() exebuild.BuildPhase { return exebuild.PhaseBase }

func (s *step) Validate(ctx exebuild.StepContext) error {
	if s.iconID == "" {
		return fmt.Errorf("icon_attachment_id is required")
	}
	if ctx.Attachments == nil {
		return fmt.Errorf("attachment resolver not configured")
	}
	return nil
}

func (s *step) Transform(ctx exebuild.StepContext, input exebuild.Artifact) (exebuild.Artifact, error) {
	return ctx.PETransformWithAttachment("icon", s.iconID, "icon.ico", input, func(exePath, icoPath string, _ []byte) ([]byte, error) {
		return ctx.PE.ReplaceIcon(exePath, icoPath)
	})
}

func RegisterInto(svc *exebuild.Service) { svc.RegisterDefinition(Def) }
