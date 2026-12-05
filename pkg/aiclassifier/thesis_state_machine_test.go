package aiclassifier

import "testing"

func TestThesisStateMachineCanRecoverFromFalseReferencesZone(t *testing.T) {
	state := NewThesisStateMachine()
	state.Reclassify(TypeHeading1, "1 绪论")
	state.Reclassify(TypeReferencesTitle, "参考文献")
	if got := state.Reclassify(TypeBody, "[1] 作者. 文献[J]."); got != TypeReferences {
		t.Fatalf("reference entry = %q, want references", got)
	}
	if got := state.Reclassify(TypeHeading2, "2.1 研究方法"); got != TypeHeading2 {
		t.Fatalf("heading after false references zone = %q, want heading_2", got)
	}
	if got := state.Reclassify(TypeBody, "研究方法正文。"); got != TypeBody {
		t.Fatalf("body after recovery = %q, want body", got)
	}
}

func TestThesisStateMachineRecognizesAppendixBoundary(t *testing.T) {
	state := NewThesisStateMachine()
	state.Reclassify(TypeHeading1, "1 绪论")
	state.Reclassify(TypeHeading1, "附录 A 调查问卷")
	if got := state.Reclassify(TypeBody, "问卷内容"); got != "appendix_content" {
		t.Fatalf("appendix body = %q, want appendix_content", got)
	}
}
