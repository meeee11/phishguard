package postprocess

type Template struct {
	Name, Label, Description, Source string
	InjectionPoints                  []string
}

const TemplateFireAndForget = "beacon_fire_and_forget"

var FireAndForgetTemplate func() Template
