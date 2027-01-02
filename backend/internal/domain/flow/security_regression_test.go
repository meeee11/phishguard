package flow

import "testing"

func TestFlowSessionGetPublicVariablesMasksSensitiveFields(t *testing.T) {
	var sess FlowSession
	sess.SetVariable("email", "alice@corp.test")
	sess.SetVariable("username", "alice")
	sess.SetVariable("password", "PlainSecretPass!")
	sess.SetVariable("otp_code", "654321")
	sess.SetVariable("__internal", "hidden")
	sess.SetVariable("_page_load_chain", "internal")

	pub := sess.GetPublicVariables()
	if pub["email"] != "alice@corp.test" || pub["username"] != "alice" {
		t.Fatalf("non-sensitive public fields altered: %+v", pub)
	}
	if _, ok := pub["__internal"]; ok {
		t.Fatal("internal __ key leaked in GetPublicVariables")
	}
	if _, ok := pub["_page_load_chain"]; ok {
		t.Fatal("_page_load_chain leaked in GetPublicVariables")
	}
	if pub["password"] == "PlainSecretPass!" || pub["password"] == "" {
		t.Fatalf("password not masked in GetPublicVariables: %q", pub["password"])
	}
	if pub["otp_code"] == "654321" || pub["otp_code"] == "" {
		t.Fatalf("otp_code not masked in GetPublicVariables: %q", pub["otp_code"])
	}
}
