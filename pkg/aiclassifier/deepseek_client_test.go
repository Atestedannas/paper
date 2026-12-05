package aiclassifier

import (
	"errors"
	"strings"
	"testing"
)

func TestParseSSEResponseRejectsEmptyCompletion(t *testing.T) {
	client := &DeepSeekWebClient{}
	content, err := client.parseSSEResponse(strings.NewReader("data: {\"p\":\"response/status\",\"o\":\"REPLACE\",\"v\":\"DONE\"}\n\ndata: [DONE]\n"), "")
	if !errors.Is(err, errDeepSeekEmptySSE) || content != "" || !strings.Contains(err.Error(), "without response content") {
		t.Fatalf("parseSSEResponse() = %q, %v; want empty-completion error", content, err)
	}
}
