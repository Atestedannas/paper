package aiclassifier

import "testing"

func TestSmartClassifierDoesNotCreateLegacyDeepSeekClient(t *testing.T) {
	classifier := NewSmartClassifier(nil, "configured-cookie", "configured-bearer", true, 1, 1)
	if classifier.aiArbitrator.IsEnabled() || classifier.GetDeepSeekClient() != nil {
		t.Fatal("legacy classifier must not expose a document-text DeepSeek client")
	}
}
