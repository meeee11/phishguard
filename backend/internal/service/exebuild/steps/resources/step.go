package resources

import (
	"encoding/json"
	"fmt"

	"fishtool/internal/service/exebuild"
)

var Def exebuild.StepDefinition = exebuild.DefSpec{
	DefName:   "resources",
	DefLabel:  "资源复制",
	DefDesc:   "从源 EXE 复制资源表（版本信息、清单等）",
	DefSchema: json.RawMessage(`{"type":"object","properties":{"source_exe_attachment_id":{"type":"string","title":"源 EXE 文件","format":"attachment","description":"选择已上传的源 EXE（复制其资源表）"}}}`),
	NewStep: func(params json.RawMessage) (exebuild.Step, error) {
		var cfg struct {
			ID string `json:"source_exe_attachment_id"`
		}
		if err := exebuild.UnmarshalStepParams("resources", params, &cfg); err != nil {
			return nil, err
		}
		return &step{sourceEXEID: cfg.ID}, nil
	},
}

type step struct {
	exebuild.BaseStep
	sourceEXEID string
}

func (*step) Name() string               { return "resources" }
func (*step) Stage() exebuild.Stage      { return exebuild.StageTransform }
func (*step) Priority() int              { return 300 }
func (*step) Phase() exebuild.BuildPhase { return exebuild.PhaseBase }

func (s *step) Validate(ctx exebuild.StepContext) error {
	if s.sourceEXEID == "" {
		return fmt.Errorf("source_exe_attachment_id is required")
	}
	if ctx.Attachments == nil {
		return fmt.Errorf("attachment resolver not configured")
	}
	return nil
}

func (s *step) Transform(ctx exebuild.StepContext, input exebuild.Artifact) (exebuild.Artifact, error) {
	return ctx.PETransformWithAttachment("resources", s.sourceEXEID, "source.exe", input, func(exePath, srcPath string, _ []byte) ([]byte, error) {
		return ctx.PE.CopyAllResources(srcPath, exePath)
	})
}

func RegisterInto(svc *exebuild.Service) { svc.RegisterDefinition(Def) }
