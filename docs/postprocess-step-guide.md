# 后处理步骤编写指南

EXE 后处理模块位于 `backend/internal/service/exebuild/`。它把「模板编译之后对产物做的一切加工」抽象为**步骤**（step）：代码注入（anti_vm、payload_encrypt、pdf_bundle）、PE 二进制变换（icon、resources、manifest、sign）、重命名（rlo）、打包（zip）。

本文说明如何新增一个步骤。约 15 分钟可完成一个「参数化 + 前端自动表单」的标准步骤。

## 1. 核心概念

- **StepDefinition（定义/原型）**：注册一次，描述步骤的名称、标签、说明、JSON Schema 参数模型。
- **Step（实例）**：每次构建由 `New(params)` 创建一个实例，携带本次构建的参数。
- **StepRegistry**：Service 持有的注册表（无全局状态）。步骤通过 `RegisterInto(svc)` 在 `backend/internal/api/server_wiring.go` 启动装配时注册。
- **StepContext**：本次构建的依赖注入容器（附件解析、PE 处理器、工作目录、日志），步骤内**不得**访问全局状态。

### 接口速览（backend/internal/service/exebuild/step.go）

| 接口 | 断言对象 | 作用 |
|---|---|---|
| `StepDefinition` | 定义 | Name / Label / Description / Schema / New |
| `Step` | 实例 | Stage / Priority / Required / Validate / TemplateVars / Inject / Transform |
| `RequiresProvider`（可选） | **实例** | 声明需要的注入点标记，如 `{{STEP_INIT}}` |
| `TemplateVarsProvider`（可选） | **定义** | 声明可提供的模板变量，如 `{{OBFUSCATE_KEY}}` |
| `TemplateContractProvider`（可选） | **实例** | 声明依赖的模板标识符（如全局变量 `g_abort`） |
| `OutputNamer`（可选） | 实例 | 改变产物文件名（如 zip: `invoice.exe` → `invoice.zip`） |
| `PhaseProvider`（可选） | **实例** | 声明构建相位：`PhaseBase`（每活动一次，补丁前）/ `PhaseTarget`（每目标一次，补丁后；**缺省**） |

> ⚠️ 断言对象是有意区分的：`RequiresProvider` 在 **实例** 上断言（允许动态降级，如 pdf_bundle 未配置时无要求）；`TemplateVarsProvider` 在 **定义** 上断言（元数据与注册表查询用）。早期版本曾在错误对象上断言导致兼容性检查空转——新增能力时务必对照上表。

### 执行阶段（backend/internal/service/exebuild/stage.go）

```
prepare → render → inject → compile → transform → package → verify
```

步骤声明 `Stage()` 决定在哪一阶段执行，`Priority()` 决定阶段内先后（小者在前）。`Required()` 决定失败是硬错误（默认 true）还是警告跳过（zip 为 false）。

### 构建相位（backend/internal/service/exebuild/phase.go，活动发送专用）

活动批量发送采用两阶段构建：`{{PAYLOAD_ID}}` / `{{TARGET_LABEL}}` 渲染为定长身份槽，
基座只编译一次，逐目标打补丁（详见 `docs/custom-cpp-template.md` §2.1）。步骤通过
实现 `Phase()` 声明自己运行在补丁前还是补丁后：

- **`PhaseTarget`（缺省，不实现接口即是）**：每个目标运行一次，看到的是已打补丁的
  最终字节——包装 / 消费类步骤（zip、sign、pdf_bundle、rlo）都属此类。会重定位 PE
  内容的步骤放这里也是安全的（补丁值随节区移动，运行期按虚拟地址读取）。
- **`PhaseBase`**：每份配置只运行一次，产出对所有目标完全相同。只有**输出可证明与
  目标无关**的布局重建类步骤才应声明（icon / resources / strip_manifest）。
  注意：注入阶段（`StageInject`）的步骤天然塑造基座源码，无需也不应实现 `Phase()`。

## 2. 最小实现：一个「字符串参数 + 改名」步骤

```go
package demo

import (
	"encoding/json"
	"fmt"
	"strings"

	"fishtool/internal/service/exebuild"
)

// Def 是步骤定义原型，供 RegisterInto 使用。
var Def exebuild.StepDefinition = &definition{}

type definition struct{}

func (definition) Name() string        { return "demo" }
func (definition) Label() string       { return "演示步骤" }
func (definition) Description() string { return "把产物文件名加上后缀" }

// Schema 是 JSON Schema。前端据此自动渲染参数表单：
//   - format: "attachment"  → 附件选择器（必须配合 StepContext.Attachments 使用）
//   - type: array + items   → 列表编辑
//   - default               → 新步骤的预填默认值
func (definition) Schema() json.RawMessage {
	return json.RawMessage(`{
		"type": "object",
		"properties": {
			"suffix": {
				"type": "string",
				"title": "文件后缀",
				"default": "_demo"
			}
		}
	}`)
}

type demoConfig struct {
	Suffix string `json:"suffix"`
}

func (definition) New(params json.RawMessage) (exebuild.Step, error) {
	var cfg demoConfig
	if err := json.Unmarshal(params, &cfg); err != nil {
		return nil, fmt.Errorf("demo: parse params: %w", err)
	}
	return &step{cfg: cfg}, nil
}

type step struct{ cfg demoConfig }

func (s *step) Name() string          { return "demo" }
func (s *step) Stage() exebuild.Stage { return exebuild.StagePackage }
func (s *step) Priority() int         { return 500 }
func (s *step) Required() bool        { return false } // 失败只警告，不阻断构建

func (s *step) Validate(ctx exebuild.StepContext) error {
	if strings.Contains(s.cfg.Suffix, "/") {
		return fmt.Errorf("suffix must not contain '/'")
	}
	return nil
}

func (s *step) TemplateVars(exebuild.StepContext) map[string]string { return nil }
func (s *step) Inject(exebuild.StepContext) (exebuild.Injection, error) {
	return exebuild.Injection{}, nil
}

func (s *step) Transform(ctx exebuild.StepContext, input exebuild.Artifact) (exebuild.Artifact, error) {
	out := input
	out.Filename = strings.TrimSuffix(input.Filename, ".exe") + s.cfg.Suffix + ".exe"
	return out, nil
}

// OutputName 可选：若在 package 阶段改名，让流水线按新名字做格式探测
// （KindForFilename）并同步 ContentType。
func (s *step) OutputName(current string) string {
	if s.cfg.Suffix == "" {
		return ""
	}
	return strings.TrimSuffix(current, ".exe") + s.cfg.Suffix + ".exe"
}

// RegisterInto 注册本步骤定义。
func RegisterInto(svc *exebuild.Service) { svc.RegisterDefinition(Def) }
```

在 `backend/internal/api/server_wiring.go` 的装配段追加 `demo.RegisterInto(exeBuildSvc)` 即完成接入——前端 `/api/exetools/post-process-steps` 会自动列出该步骤并渲染表单，无需前端改动。

## 3. 可选能力接口

### 3.1 代码注入（StageInject）

需要往模板注入 C++ 代码的步骤（如 anti_vm）实现 `Inject`，返回按注入点分组的代码片段：

```go
func (s *step) Inject(ctx exebuild.StepContext) (exebuild.Injection, error) {
	return exebuild.Injection{Code: map[exebuild.InjectPoint]string{
		exebuild.InjectGlobals:   "bool g_demo_enabled = true;\n",
		exebuild.InjectInit:      "if (g_demo_enabled) { /* ... */ }\n",
	}}, nil
}
```

注入点常量见 `step.go`（`InjectGlobals` ~ `InjectCleanup`）。若注入的代码依赖模板中已存在的结构，用 `RequiresProvider` 声明，构建时自动校验模板源码包含对应标记：

```go
// 断言对象：实例（动态降级——实例可按本次参数返回 nil 表示无要求）
func (s *step) Requires() []exebuild.InjectPoint {
	if !s.cfg.InjectCode { // 参数说不需要注入 → 无要求
		return nil
	}
	return []exebuild.InjectPoint{exebuild.InjectGlobals, exebuild.InjectInit}
}
```

模板缺少标记时构建在 validate 阶段报错：`step "demo" requires marker {{STEP_INIT}} which is missing from template …`。

### 3.2 模板变量提供（TemplateVarKeys，定义上）

若步骤会为模板提供 `{{XXX}}` 变量（如 payload_encrypt 提供 `{{OBFUSCATE_KEY}}`），在**定义**上声明：

```go
func (definition) TemplateVarKeys() []string {
	return []string{"{{OBFUSCATE_KEY}}", "{{OBFUSCATE_SALT}}"}
}
```

作用有二：
1. `/api/exetools/post-process-steps` 元数据带 `template_vars`，前端可展示；
2. **残留占位符检查**：模板引用了该变量但本构建未启用该步骤时，构建在 render 阶段**硬失败**（而不是编译出悬空字面量）。

### 3.3 模板契约标识符（TemplateContract，实例上）

注入代码引用模板的全局变量（如 anti_vm 引用 `g_abort`）属隐式契约，用 `TemplateContract()` 显式化（纯源码包含检查，不解析 C++）：

```go
func (s *step) TemplateContract() []string { return []string{"g_abort"} }
```

### 3.4 附件引用

参数引用附件（签名、图标、捆绑文件等）时，Schema 中标注 `"format": "attachment"`：

- 前端自动渲染为附件选择器；
- 后端 `AttachmentIDsFromConfigs` 按 Schema 递归提取字段（含嵌套对象与 array 元素）做附件存在性预检，并写入构建审计 `attachment_ids`。

**Schema 是唯一权威**：一个字段是不是附件引用，完全由它是否声明
`"format": "attachment"` 决定（历史上的键名启发式已删除）。未在 Schema 中标注的
字段不会进入附件预检与审计——新步骤引用附件却忘标 format，附件失效时不会在
预检层报错，请务必标注。

步骤内通过 `ctx.ResolveAttachment(id)` / `ctx.ResolveAttachmentInfo(id)` 取字节与原始文件名。

### 3.5 临时文件与 PE 操作

不要自己 `MkdirTemp`。构建已为每个步骤准备好 `ctx.WorkDir`（步骤间共享、构建结束自动清理）：

```go
// 写临时文件（WorkDir 未配置时返回错误——校验类路径的契约）
path, err := ctx.WriteWorkFile("input.exe", artifact.Data)

// 标准 PE 变换：写产物 → 调 fn(path) → 返回输出字节
out, err := ctx.PEApply(artifact, "beacon.exe", func(path string) ([]byte, error) {
	return ctx.PE.ReplaceIcon(path, icoPath)
})
```

`PEApply` 已处理 `ctx.PE == nil` 的判空。参考现有实现：`steps/icon`、`steps/resources`、`steps/manifest`、`steps/sign`。

## 4. 测试写法

后端测试以**框架层 + 步骤层**分层：

- 框架行为（兼容性校验、残留占位符、附件收集、WorkDir helper）在 `backend/internal/service/exebuild/*_test.go`，用 fake 定义/实例驱动，不依赖真实编译；
- 步骤自身逻辑在各 `steps/<name>/` 包内测试；
- 步骤被框架调用时按**可选接口断言**——新步骤不实现任何能力接口即可通过现有 `pipeline_test.go` 的 fake，无需改动框架测试（这是「可选接口」设计的回归锁）。

建议为每个步骤至少覆盖：`Validate` 各分支、`Transform` 输入输出、`New` 参数解析失败。

## 5. 前端自动渲染约定

`StepChainEditor`（`frontend/src/modules/exetools/StepChainEditor.tsx`）按 Schema 渲染参数表单：

| Schema 形态 | 渲染控件 |
|---|---|
| `format: "attachment"`（string） | 附件搜索选择器 |
| `type: array` + `items.format: "attachment"` | 附件列表（可增删） |
| `type: integer` / `number` | 数字输入（JSON 中保持 number） |
| 其他 string | 文本输入 |
| `default` | 新步骤预填值 |

`requires`（`{{STEP_*}}` 标记）会显示为步骤卡片上的「缺标记」警告角标（仅当编辑页提供了模板源码时）。

## 6. 校验规则汇总（构建时）

| 检查 | 时机 | 失败处理 |
|---|---|---|
| `RequiresProvider` 标记缺失 | validate | 硬错误（含步骤名 + 缺失标记 + 模板名） |
| `TemplateContractProvider` 标识符缺失 | validate | 硬错误 |
| `step.Validate()` 失败（Required 步骤） | validate | 硬错误 |
| `step.Validate()` 失败（Optional 步骤） | validate | 警告，继续 |
| 模板变量残留且提供者未启用 | render 后 | 硬错误 |
| 模板变量残留且提供者未知 | render 后 | 警告 |
| Transform 失败（Required 步骤） | transform | 硬错误 |
| Transform 失败（Optional 步骤） | transform | 警告，跳过该步骤 |
