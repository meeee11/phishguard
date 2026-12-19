package payload_encrypt

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"fishtool/internal/service/exebuild"
)

type definition struct{ exebuild.DefSpec }

func (definition) TemplateVarKeys() []string {
	return []string{"{{OBFUSCATE_KEY}}", "{{OBFUSCATE_SALT}}"}
}

var Def exebuild.StepDefinition = definition{DefSpec: exebuild.DefSpec{
	DefName:   "payload_encrypt",
	DefLabel:  "代码混淆",
	DefDesc:   "注入垃圾代码、控制流混淆与随机常量，对抗静态分析与 AV 检测",
	DefSchema: json.RawMessage(`{"type":"object","properties":{"junk_count":{"type":"integer","title":"垃圾函数数量","description":"注入的无用函数数量，增加二进制熵值，默认 3","default":3}}}`),
	NewStep: func(params json.RawMessage) (exebuild.Step, error) {
		var cfg struct {
			JunkCount int `json:"junk_count"`
		}
		if err := exebuild.UnmarshalStepParams("payload_encrypt", params, &cfg); err != nil {
			return nil, err
		}
		if cfg.JunkCount < 1 {
			cfg.JunkCount = 3
		}
		return &step{junkCount: min(cfg.JunkCount, 10)}, nil
	},
}}

type step struct {
	exebuild.BaseStep
	junkCount int
}

func (*step) Name() string          { return "payload_encrypt" }
func (*step) Stage() exebuild.Stage { return exebuild.StageInject }
func (*step) Priority() int         { return -100 }

func (*step) Transform(exebuild.StepContext, exebuild.Artifact) (exebuild.Artifact, error) {
	return exebuild.Artifact{}, fmt.Errorf("payload_encrypt: code-injection step, Transform not applicable")
}

func (*step) Requires() []exebuild.InjectPoint {
	return []exebuild.InjectPoint{exebuild.InjectGlobals, exebuild.InjectFunctions, exebuild.InjectInit}
}

func (s *step) TemplateVars(exebuild.StepContext) map[string]string {
	return map[string]string{
		"{{OBFUSCATE_KEY}}":  randomHex(8),
		"{{OBFUSCATE_SALT}}": randomHex(16),
	}
}

func (s *step) Inject(exebuild.StepContext) (exebuild.Injection, error) {
	globals := fmt.Sprintf(`// Obfuscation: randomized compile-time constants.
static const unsigned short g_obf_key = 0x%s;
static const char* g_obf_salt = "%s";
static volatile int g_junk_counter = %d;
`, randomHex(2), randomHex(12), randomInt(1000, 9999))

	functions := generateJunkFunctions(s.junkCount)

	initCode := `
	// Junk work — increases entropy, looks like real initialization.
	{
		volatile int _junk = g_junk_counter;
		for (volatile int _ji = 0; _ji < (int)(g_obf_key & 0x07); ++_ji) {
			_junk = (_junk * 1103515245 + 12345) & 0x7fffffff;
		}
		g_junk_counter = _junk;
	}
`

	return exebuild.Injection{
		Code: map[exebuild.InjectPoint]string{
			exebuild.InjectGlobals:   globals,
			exebuild.InjectFunctions: functions,
			exebuild.InjectInit:      initCode,
		},
	}, nil
}

func generateJunkFunctions(count int) string {
	code := "\n// ── Obfuscation: decoy functions (never called) ────────────────\n"
	for i := 0; i < count; i++ {
		name := fmt.Sprintf("_decoy_%s", randomAlpha(8))
		a := randomInt(1, 100)
		b := randomInt(1, 100)
		code += fmt.Sprintf(`
static int %s(int x) {
	volatile int r = %d;
	for (volatile int i = 0; i < %d; ++i) {
		r = (r * 1103515245 + 12345) & 0x7fffffff;
	}
	if ((r ^ x) == ((r ^ x) * 1)) {
		return (int)(r %% 256);
	}
	return x;
}
`, name, a, b%20+1)
	}
	return code
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func randomInt(lo, hi int) int {
	if lo >= hi {
		return lo
	}
	var b [4]byte
	rand.Read(b[:])
	r := int(b[0])<<24 | int(b[1])<<16 | int(b[2])<<8 | int(b[3])
	if r < 0 {
		r = -r
	}
	return lo + r%(hi-lo+1)
}

func randomAlpha(n int) string {
	const letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	b := make([]byte, n)
	rand.Read(b)
	for i := range b {
		b[i] = letters[int(b[i])%len(letters)]
	}
	return string(b)
}

// RegisterInto registers this step definition into the given service.
func RegisterInto(svc *exebuild.Service) { svc.RegisterDefinition(Def) }
