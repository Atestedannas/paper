package service

import "testing"

func TestWorkflowStrictTemplateTransplantEnabled(t *testing.T) {
	t.Setenv("PAPER_TEMPLATE_TRANSPLANT_ONLY", "1")
	if !workflowStrictTemplateTransplantEnabled() {
		t.Fatal("strict template transplant mode should enable for 1")
	}
	t.Setenv("PAPER_TEMPLATE_TRANSPLANT_ONLY", "off")
	if workflowStrictTemplateTransplantEnabled() {
		t.Fatal("strict template transplant mode should disable for off")
	}
}
