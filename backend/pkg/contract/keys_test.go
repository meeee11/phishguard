package contract

import (
	"testing"

	"fishtool/pkg/i18n"
	"fishtool/pkg/msg"
)

var allKeys = []msg.Key{
	BulkDeleteLimit, CampaignEnrollLimit, CampaignReportTooMany, CampaignExportTooManyTargets,
	RosterVersionFull, ScenarioInUseSites, SMTPInUseCampaigns, TemplateInUseCampaigns,
	CampaignAttachmentBuildFailed, DropUnknownKind, ErrorImportRow, ErrorQueryFailedFor,
	TemplateNotFoundNamed, ExeToolsInvalidPostProcess, ExeToolsMissingField, ExeToolsProfileInvalidConfig,
	CompilerPathInvalid, SettingsInvalidTrustedProxies, SettingsMCPUnknownGroup, PersonResolveLimit,
	FlowActionPathRequired, FlowActionCompletePathRequired, FlowFieldJSONInvalid, FlowPagePathReserved,
	FlowTransitionTargetMissing, PrecheckErrorSummary, PrecheckAttachmentMissing, PrecheckAttachmentInvalidPath,
	PrecheckAttachmentUnreadable, PrecheckAttachmentIsDir, PrecheckAttachmentsPassed, PrecheckExeFailed,
	PrecheckSMTPDirectMX, PrecheckSMTPTLSRequired, PrecheckTargetsPassed, PrecheckSitePassed,
	PrecheckSitePrivateHost, PrecheckQRPrivateHost, PrecheckQRPayloadTooLong, PrecheckDirectMXSharedProvider,
	ValidatorMinLength, ValidatorMaxLength, ValidatorRange, ValidatorMaxValue, ValidatorOneOf, ValidatorPatternInvalid,
}

func TestContractKeysMatchCatalog(t *testing.T) {
	if err := i18n.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	seen := map[msg.Key]bool{}
	for _, key := range allKeys {
		if seen[key] {
			t.Errorf("duplicate key %q", key)
		}
		seen[key] = true
		if i18n.IsServerOnly(string(key)) {
			t.Errorf("%q must not be server-only", key)
		}
		var names [2][]string
		for idx, lang := range []i18n.Language{i18n.ZH, i18n.EN} {
			tmpl := i18n.Template(lang, string(key))
			if tmpl == string(key) {
				t.Errorf("%s: %q missing from catalog", lang, key)
				continue
			}
			parsed, err := msg.ParseTemplate(tmpl)
			if err != nil {
				t.Errorf("%s: %q: %v", lang, key, err)
				continue
			}
			if len(parsed.Names) == 0 {
				t.Errorf("%s: %q has no parameters", lang, key)
			}
			names[idx] = parsed.Names
		}
		if len(names[0]) > 0 && len(names[1]) > 0 && !sameSet(names[0], names[1]) {
			t.Errorf("%q param mismatch: zh=%v en=%v", key, names[0], names[1])
		}
	}
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	m := make(map[string]bool, len(a))
	for _, s := range a {
		m[s] = true
	}
	for _, s := range b {
		if !m[s] {
			return false
		}
	}
	return true
}
