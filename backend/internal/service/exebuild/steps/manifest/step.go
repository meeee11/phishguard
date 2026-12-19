package manifest

import (
	"encoding/json"

	"fishtool/internal/service/exebuild"
)

var Def exebuild.StepDefinition = exebuild.DefSpec{
	DefName:   "strip_manifest",
	DefLabel:  "删除 Manifest",
	DefDesc:   "移除 RT_MANIFEST 资源，去掉 UAC 盾牌图标覆盖",
	DefSchema: json.RawMessage(`{"type": "object", "properties": {}}`),
	NewStep:   func(json.RawMessage) (exebuild.Step, error) { return &step{}, nil },
}

type step struct{ exebuild.BaseStep }

func (*step) Name() string               { return "strip_manifest" }
func (*step) Stage() exebuild.Stage      { return exebuild.StageTransform }
func (*step) Priority() int              { return 320 }
func (*step) Phase() exebuild.BuildPhase { return exebuild.PhaseBase }

func (*step) Transform(ctx exebuild.StepContext, input exebuild.Artifact) (exebuild.Artifact, error) {
	return ctx.PETransformWithAttachment("manifest", "", "", input, func(exePath, _ string, _ []byte) ([]byte, error) {
		return ctx.PE.StripManifest(exePath)
	})
}

func RegisterInto(svc *exebuild.Service) { svc.RegisterDefinition(Def) }
