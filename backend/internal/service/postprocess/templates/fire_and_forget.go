package templates

import (
	_ "embed"

	"fishtool/internal/service/postprocess"
)

//go:embed template_src/beacon_fire_and_forget.cpp
var fireAndForgetSource string

//go:embed template_src/beacon_crypto.h
var BeaconCryptoHeader string

func init() {
	postprocess.FireAndForgetTemplate = func() postprocess.Template {
		return postprocess.Template{
			Name:            postprocess.TemplateFireAndForget,
			Label:           "回连上报型",
			Description:     "采集系统信息 → 截图上传 → TCP 发送 JSON 载荷 → 退出",
			InjectionPoints: []string{"STEP_GLOBALS", "STEP_FUNCTIONS", "STEP_INIT", "STEP_COLLECT", "STEP_JSON_FIELDS", "STEP_AFTER_REPORT", "STEP_CLEANUP"},
			Source:          fireAndForgetSource,
		}
	}
}
