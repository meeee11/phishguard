package sign

import (
	"encoding/json"
	"fmt"

	"fishtool/internal/service/exebuild"
)

var Def exebuild.StepDefinition = exebuild.DefSpec{
	DefName:   "sign",
	DefLabel:  "数字签名",
	DefDesc:   "追加 Authenticode 数字签名，增加文件可信度",
	DefSchema: json.RawMessage(`{"type":"object","properties":{"sig_attachment_id":{"type":"string","title":"签名文件","format":"attachment","description":"选择已上传的签名文件（.der/.pem）"}}}`),
	NewStep: func(params json.RawMessage) (exebuild.Step, error) {
		var cfg struct {
			ID string `json:"sig_attachment_id"`
		}
		if err := exebuild.UnmarshalStepParams("sign", params, &cfg); err != nil {
			return nil, err
		}
		return &step{sigID: cfg.ID}, nil
	},
}

type step struct {
	exebuild.BaseStep
	sigID string
}

func (*step) Name() string          { return "sign" }
func (*step) Stage() exebuild.Stage { return exebuild.StageTransform }
func (*step) Priority() int         { return 800 }

func (s *step) Validate(ctx exebuild.StepContext) error {
	if s.sigID == "" {
		return fmt.Errorf("sig_attachment_id is required")
	}
	if ctx.Attachments == nil {
		return fmt.Errorf("attachment resolver not configured")
	}
	return nil
}

func (s *step) Transform(ctx exebuild.StepContext, input exebuild.Artifact) (exebuild.Artifact, error) {
	return ctx.PETransformWithAttachment("sign", s.sigID, "", input, func(exePath, _ string, sigData []byte) ([]byte, error) {
		return ctx.PE.AddSignature(exePath, sigData)
	})
}

func RegisterInto(svc *exebuild.Service) { svc.RegisterDefinition(Def) }
